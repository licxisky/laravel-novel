package main

import (
	"fmt"
	"log"
	"strings"
	"time"
)

// 书源计划可能正在等待次日额度，不能用它代表读者的手动下载状态。
func pending(d database, id int) bool {
	return one(d, "select id from collection_tasks where novel_id=? and mode!='auto' and state in ('queued','running')", id) != nil
}
func (a *app) enqueue(id int, mode string) {
	transaction(a.db, func(d database) {
		if pending(d, id) {
			return
		}
		run(d, "insert into collection_tasks(novel_id,mode,state,created_at,updated_at) values(?,?,'queued',?,?)", id, mode, now(), now())
	})
	select {
	case a.jobs <- 1:
	default:
	}
}
func (a *app) nextJob() row {
	return one(a.db, `select t.* from collection_tasks t join novels n on n.id=t.novel_id
        where t.state='queued' and (t.mode!='auto' or n.book_source_id in (select p.source_id`+availablePlan+`))
        order by t.mode='auto',t.updated_at,t.id limit 1`, now(), now()[:10])
}

func (a *app) worker() {
	log.Print("采集服务启动，恢复未完成的任务")
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		for {
			job := a.nextJob()
			if job == nil {
				break
			}
			a.process(job)
		}
		select {
		case <-a.jobs:
		case <-tick.C:
		}
	}
}
func (a *app) process(job row) {
	id, n, mode := job.i("id"), job.i("novel_id"), job.s("mode")
	count, e := run(a.db, "update collection_tasks set state='running',error=null,retry_at=null,updated_at=? where id=? and state='queued'", now(), id).RowsAffected()
	check(e)
	if count == 0 {
		return
	}
	log.Printf("开始采集, task=%d, book=%d, mode=%s", id, n, mode)
	failed, done := 0, 0
	var last error
	var requeue bool
	auto := mode == "auto"
	if auto {
		done = job.i("done")
	}
	defer func() {
		if err := recover(); err != nil {
			log.Printf("采集异常, task=%d, error=%v", id, err)
			last = fmt.Errorf("任务执行中断")
			failed++
		}
		state := "done"
		var msg, retry any
		if requeue || auto && last == errScanStopped {
			state = "queued"
		} else if last != nil {
			state = "failed"
			msg = last.Error()
			if temporary(last) && job.i("retries") < 2 {
				retry = stamp(time.Now().Add((10 + time.Duration(job.i("retries"))*20) * time.Minute))
			}
		}
		run(a.db, "update collection_tasks set state=?,done=?,failed=?,error=?,retry_at=?,updated_at=? where id=? and state='running'", state, done, failed, msg, retry, now(), id)
		log.Printf("采集结束, task=%d, state=%s, done=%d, failed=%d, error=%v", id, state, done, failed, last)
	}()
	b := found(one(a.db, "select * from novels where id=? and owner_id is null", n))
	c := a.collector
	if auto {
		c = a.scanner
		if one(a.db, "select p.source_id"+availablePlan+" and p.source_id=?", now(), now()[:10], b["book_source_id"]) == nil {
			last = errScanStopped
			return
		}
		run(a.db, "update scan_books set needs_fill=0 where novel_id=?", n)
	}
	if mode == "catalogue" || auto && (b.s("next_check_at") <= now() || b["sync_error"] != nil) {
		_, last = c.catalogue(b.i("book_source_id"), b.s("url"), nil)
		if last != nil {
			if last != errScanStopped {
				failed++
			}
			return
		}
		if !auto {
			done++
			return
		}
		log.Printf("自动目录完成, task=%d, book=%d", id, n)
	}
	condition := "content is null"
	var download string
	if auto {
		policy := one(a.db, "select p.download,b.baseline from scan_plans p join scan_books b on b.novel_id=? where p.source_id=?", n, b["book_source_id"])
		download = policy.s("download")
		switch download {
		case "all":
		case "new":
			condition += " and id>" + str(policy.i("baseline"))
		default:
			return
		}
	}
	if mode == "failed" {
		condition = "fetch_error is not null"
	}
	if strings.HasPrefix(mode, "pre:") {
		pos := num(mode[4:])
		condition += " and position between " + str(pos+1) + " and " + str(pos+5)
	}
	query := "select id from chapters where novel_id=? and " + condition + " order by position"
	if strings.HasPrefix(mode, "pre:") {
		query += " limit 5"
	}
	for index, ch := range all(a.db, query, n) {
		if auto {
			// 长篇每下载十章让其他书先处理，下一轮从未缓存的章节继续。
			if index == 10 && last == nil || one(a.db, "select source_id from scan_plans where source_id=? and download=? and enabled=1", b["book_source_id"], download) == nil {
				requeue = true
				return
			}
		}
		if one(a.db, "select id from collection_tasks where id=? and state='running'", id) == nil {
			return
		}
		_, err := c.content(ch.i("id"), mode == "failed")
		if auto && err == errScanStopped {
			last = err
			return
		}
		if err != nil {
			last = err
			failed++
			if blocked(err) || one(a.db, "select id from book_sources where id=? and (enabled=0 or blocked_until>?)", b["book_source_id"], now()) != nil {
				break
			}
		} else {
			done++
		}
		run(a.db, "update collection_tasks set done=?,failed=?,updated_at=? where id=?", done, failed, now(), id)
	}
}
func (a *app) retry() {
	log.Print("开始检查重试任务")
	count, e := run(a.db, `update collection_tasks set state='queued',retries=retries+1,retry_at=null,updated_at=? where state='failed' and retry_at<=? and retries<2 and novel_id in (select n.id from novels n join book_sources s on s.id=n.book_source_id where s.enabled=1 and coalesce(s.blocked_until,'')<=?) and not exists(select 1 from collection_tasks t where t.novel_id=collection_tasks.novel_id and t.state in ('queued','running'))`, now(), now(), now()).RowsAffected()
	check(e)
	log.Printf("重试检查完成, count=%d", count)
}
func (a *app) syncBooks(id int, due, download, scheduled bool) error {
	sqlText := `select n.* from novels n join book_sources s on n.book_source_id=s.id where s.enabled=1 and s.rules is not null and n.owner_id is null`
	if id > 0 {
		sqlText += " and n.id=" + str(id)
	} else {
		sqlText += " and exists(select 1 from reading_records r where r.novel_id=n.id and r.following=1 and r.shelved_at is not null)"
	}
	if scheduled {
		sqlText += " and not exists(select 1 from scan_plans p where p.source_id=n.book_source_id)"
	}
	if due {
		sqlText += " and coalesce(n.next_check_at,'')<='" + now() + "'"
	}
	books := all(a.db, sqlText)
	log.Printf("开始追更, count=%d, download=%t", len(books), download)
	var last error
	if id > 0 && len(books) == 0 {
		return fmt.Errorf("没有找到启用的外部作品")
	}
	for _, b := range books {
		n, err := a.collector.catalogue(b.i("book_source_id"), b.s("url"), nil)
		if err != nil {
			last = err
			continue
		}
		if download {
			for _, ch := range all(a.db, "select id from chapters where novel_id=? and content is null order by position", n) {
				if _, e := a.collector.content(ch.i("id"), false); e != nil {
					last = e
					if blocked(e) || one(a.db, "select id from book_sources where id=? and blocked_until>?", b["book_source_id"], now()) != nil {
						break
					}
				}
			}
		}
	}
	log.Printf("追更结束, count=%d, error=%v", len(books), last)
	return last
}
func (a *app) schedule() {
	var last int64 = -1
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for t := time.Now(); ; t = <-tick.C {
		slot := t.Unix() / 600

		func() {
			defer func() {
				if e := recover(); e != nil {
					log.Printf("调度异常, error=%v", e)
				}
			}()
			a.scanDue()
			select {
			case a.jobs <- 1:
			default:
			}
			if slot == last {
				return
			}
			last = slot
			run(a.db, "delete from go_cache where expires<?", time.Now().Unix())
			a.retry()
			if slot%3 == 0 {
				a.syncBooks(0, true, false, true)
			}
		}()
	}
}
