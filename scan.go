package main

import (
	"errors"
	"log"
	"regexp"
	"strings"
	"time"
)

var errScanStopped = errors.New("自动扫描已暂停或今日请求已达上限")

// 在实际发送请求前占用一次额度。网站和独立进程共用同一份书源访问时间。
func (c *collector) reserve(sid int, delay time.Duration) error {
	for {
		var wait time.Duration
		var stop bool
		transaction(c.db, func(d database) {
			p := one(d, `select s.enabled,s.blocked_until,p.enabled active,p.daily,p.interval_ms,r.last_ms,r.day,r.used
                from book_sources s left join scan_plans p on p.source_id=s.id
                left join source_pacing r on r.source_id=s.id where s.id=?`, sid)
			t := time.Now()
			day := t.Format(time.DateOnly)
			used := p.i("used")
			if p.s("day") != day {
				used = 0
			}
			if p.i("enabled") == 0 || p.s("blocked_until") > stamp(t) || c.auto && (p.i("active") == 0 || used >= p.i("daily")) {
				stop = true
				return
			}
			if c.auto {
				used++
				delay = max(delay, time.Duration(p.i("interval_ms"))*time.Millisecond)
			}
			wait = time.UnixMilli(int64(p.i("last_ms"))).Add(delay).Sub(t)
			if wait > 0 {
				return
			}
			run(d, "insert or replace into source_pacing(source_id,last_ms,day,used) values(?,?,?,?)", sid, t.UnixMilli(), day, used)
		})
		if stop {
			return errScanStopped
		}
		if wait <= 0 {
			return nil
		}
		time.Sleep(wait)
	}
}

func (p *page) scanSettings() {
	sid := p.id("id")
	s := p.collector.siteFromID(sid)
	action := p.form("action")
	log.Printf("调整自动扫描, source=%d, admin=%d", sid, p.uid)
	switch action {
	case "pause":
		run(p.db, "update scan_plans set enabled=0 where source_id=?", sid)
	case "resume", "run":
		require(s.Enabled, 422, "请先启用书源")
		run(p.db, "update scan_plans set enabled=1,next_run=null where source_id=?", sid)
	case "save":
		require(s.Enabled, 422, "请先启用书源")
		bounded := func(k string, lo, hi int) int {
			v := num(p.form(k))
			require(v >= lo && v <= hi, 422, "扫描参数超出范围")
			return v
		}
		var paths []string
		for _, v := range p.r.PostForm["channel"] {
			i := num(v)
			require(str(i) == v && i >= 0 && i < len(s.Rules.Store), 422, "栏目无效")
			paths = append(paths, s.Rules.Store[i].Path)
		}
		pattern := p.form("pattern")
		start, end := 0, 0
		if pattern != "" {
			_, e := s.resolve(s.Origin, strings.ReplaceAll(pattern, "{id}", "1"))
			require(e == nil && strings.HasPrefix(pattern, "/") && !strings.HasPrefix(pattern, "//") && strings.Count(pattern, "{id}") == 1 && !strings.Contains(pattern, "#") && len(pattern) <= 300, 422, "请输入含 {id} 的站内路径")
			start = bounded("first", 1, 1000000000)
			end = bounded("last", start, start+99999)
		}
		mode := p.form("download")
		require(mode == "none" || mode == "new" || mode == "all", 422, "正文策略无效")
		require(len(paths) > 0 || pattern != "", 422, "请选择栏目或填写编号范围")
		old := one(p.db, "select download from scan_plans where source_id=?", sid)
		run(p.db, `insert into scan_plans(source_id,minutes,interval_ms,daily,channels,pages,download,pattern,first_id,last_id,cursor)
          values(?,?,?,?,?,?,?,?,?,?,?) on conflict(source_id) do update set enabled=1,minutes=excluded.minutes,
          interval_ms=excluded.interval_ms,daily=excluded.daily,channels=excluded.channels,pages=excluded.pages,
          download=excluded.download,cursor=case when pattern=excluded.pattern and first_id=excluded.first_id and last_id=excluded.last_id
          then cursor else excluded.first_id end,pattern=excluded.pattern,first_id=excluded.first_id,last_id=excluded.last_id,next_run=null`,
			sid, bounded("minutes", 5, 10080), bounded("interval", 500, 60000), bounded("daily", 5, 100000), strings.Join(paths, "\n"), bounded("pages", 1, 10), mode, pattern, start, end, start)
		if old.s("download") != mode {
			run(p.db, "update scan_books set needs_fill=1 where novel_id in (select id from novels where book_source_id=?)", sid)
		}
	default:
		require(false, 422, "操作无效")
	}
	log.Printf("自动扫描设置完成, source=%d, action=%s", sid, action)
	p.goTo("/manage", "扫描设置已更新")
}

const availablePlan = ` from scan_plans p join book_sources s on s.id=p.source_id
 left join source_pacing r on r.source_id=s.id
 where p.enabled=1 and s.enabled=1 and s.rules is not null and coalesce(s.blocked_until,'')<=?
 and (coalesce(r.day,'')<>? or r.used<p.daily)`

func (a *app) scanDue() {
	for _, p := range all(a.db, "select p.*"+availablePlan, now(), now()[:10]) {
		sid := p.i("source_id")
		if p.s("next_run") <= now() || p.s("started") != "" && p.s("finished") == "" {
			a.discover(p)
		}
		// 下架的书不再出现在栏目首页，仍按独立的更新时间检查。
		run(a.db, `insert or ignore into scan_books(novel_id,listed,baseline)
            select n.id,0,(select max(id) from chapters where novel_id=n.id) from novels n
            where n.owner_id is null and n.book_source_id=? and exists
            (select 1 from reading_records rr where rr.novel_id=n.id and rr.following=1 and rr.shelved_at is not null)`, sid)
		run(a.db, `insert into collection_tasks(novel_id,mode,state,created_at,updated_at)
            select n.id,'auto','queued',?,? from novels n join scan_books b on b.novel_id=n.id
            join scan_plans p on p.source_id=n.book_source_id where p.enabled=1 and p.source_id=? and b.cancelled=0
            and n.owner_id is null and (coalesce(n.next_check_at,'')<=? or b.needs_fill=1)
            and (b.listed=1 or exists(select 1 from reading_records rr where rr.novel_id=n.id and rr.following=1 and rr.shelved_at is not null))
            and not exists(select 1 from collection_tasks t where t.novel_id=n.id and
            (t.state in ('queued','paused','running') or (t.state='failed' and t.retry_at is not null)))
            order by coalesce(n.next_check_at,''),n.id limit 100`, now(), now(), sid, now())
	}
}

func (a *app) discover(p row) {
	sid := p.i("source_id")
	start := now()
	run(a.db, `update scan_plans set started=?,finished=null,error=null,scanned=0,discovered=0,next_run=? where source_id=?`,
		start, stamp(time.Now().Add(time.Duration(p.i("minutes"))*time.Minute)), sid)
	log.Printf("开始扫描书源, source=%d", sid)
	var last error
	seen := map[string]bool{}
	added := 0
	defer func() {
		if e := recover(); e != nil {
			log.Printf("扫描异常, source=%d, error=%v", sid, e)
			last = errors.New("扫描中断，请检查书源规则或数据库")
		}
		var msg any
		if last != nil {
			msg = last.Error()
		}
		run(a.db, "update scan_plans set finished=?,error=? where source_id=?", now(), msg, sid)
		log.Printf("扫描结束, source=%d, seen=%d, added=%d, error=%v", sid, len(seen), added, msg)
	}()
	c := a.scanner
	s := c.siteFromID(sid)
	progress := func(d database) {
		run(d, "update scan_plans set scanned=?,discovered=? where source_id=?", len(seen), added, sid)
	}
	for _, path := range strings.Split(p.s("channels"), "\n") {
		if path == "" {
			continue
		}
		valid := false
		for _, ch := range s.Rules.Store {
			if ch.Path == path {
				valid = true
			}
		}
		if !valid {
			last = errors.New("书城栏目已变更，请重新选择")
			continue
		}
		visited := map[string]bool{}
		address, _ := s.resolve(s.Origin, path)
		for page := 0; address != "" && !visited[address] && page < p.i("pages"); page++ {
			visited[address] = true
			items, next, err := c.listing(s, "", 0, address)
			if err != nil {
				last = err
				if blocked(err) || err == errScanStopped {
					return
				}
				break
			}
			transaction(a.db, func(d database) {
				for _, m := range items {
					link := m.s("url")
					if seen[link] {
						continue
					}
					seen[link] = true
					old := one(d, "select id,latest,published_at from novels where url_hash=?", hash(link))
					if old == nil {
						added++
					}
					if m.s("latest") != "" && m.s("latest") != old.s("latest") || m.s("published_at") > old.s("published_at") {
						m["next_check_at"] = nil
					}
					id := upsertBook(d, s, link, m)
					trackBook(d, id)
				}
				progress(d)
			})
			address = next
		}
	}
	if p.s("pattern") == "" {
		return
	}
	for i := p.i("cursor"); i <= min(p.i("last_id"), p.i("cursor")+9); i++ {
		link, e := s.resolve(s.Origin, strings.ReplaceAll(p.s("pattern"), "{id}", str(i)))
		if e != nil {
			last = e
			return
		}
		seen[link] = true
		book := one(a.db, "select id from novels where book_source_id=? and url_hash=?", sid, hash(link))
		id := book.i("id")
		if book == nil {
			id, e = c.catalogue(sid, link, nil)
			if e != nil && e != upstream(404) {
				last = e
				if blocked(e) || temporary(e) || e == errScanStopped {
					return
				}
			}
			if e == nil {
				added++
			}
		}
		transaction(a.db, func(d database) {
			if id > 0 {
				if book == nil {
					run(d, "insert or ignore into scan_books(novel_id) values(?)", id)
					scanStats(d, id, false)
				} else {
					trackBook(d, id)
				}
			}
			run(d, "update scan_plans set cursor=? where source_id=? and cursor=? and pattern=?", i+1, sid, i, p["pattern"])
			progress(d)
		})
	}
}

func trackBook(d database, id int) {
	run(d, `insert into scan_books(novel_id,baseline) select ?,max(id) from chapters where novel_id=?
        on conflict(novel_id) do update set listed=1`, id, id)
}

var chapterNumber = regexp.MustCompile(`^第\s*([0-9]+)\s*[章节回]`)

func scanStats(d database, id int, changed bool) {
	gaps, prev := 0, 0
	volume := ""
	for _, ch := range all(d, "select title,volume from chapters where novel_id=? order by position", id) {
		m := chapterNumber.FindStringSubmatch(ch.s("title"))
		if m == nil {
			continue
		}
		n := num(m[1])
		if prev > 0 && n > prev+1 && volume == ch.s("volume") {
			gaps += n - prev - 1
		}
		prev, volume = n, ch.s("volume")
	}
	run(d, `update scan_books set gaps=?,baseline=coalesce(baseline,(select max(id)-1 from chapters where novel_id=?)),
        lag_minutes=case when ? then coalesce((select max(0,cast((julianday(?)-julianday(published_at))*1440 as integer))
        from novels where id=?),lag_minutes) else lag_minutes end where novel_id=?`, gaps, id, changed, now(), id, id)
}

func nextDelay(status, published string, readers int) time.Duration {
	if status == "完结" {
		return 7 * 24 * time.Hour
	}
	delay := 6 * time.Hour
	if published > stamp(time.Now().Add(-24*time.Hour)) {
		return 30 * time.Minute
	}
	if published != "" && published < stamp(time.Now().AddDate(0, -1, 0)) {
		delay = 24 * time.Hour
	}
	if readers >= 10 {
		return 30 * time.Minute
	}
	if readers >= 3 {
		return min(delay, 2*time.Hour)
	}
	return delay
}
