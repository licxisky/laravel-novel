package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanPlan(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var version, first atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			fmt.Fprint(w, `<article><a href="/work">星海</a><em>清风</em></article><a href="/more">下一页</a>`)
		case "/more":
			fmt.Fprint(w, `<article><a href="/work">星海</a><em>清风</em></article><a href="/more">下一页</a>`)
		case "/work":
			fmt.Fprint(w, `<main><a href="/1">第1章</a>`)
			if version.Load() > 0 {
				fmt.Fprint(w, `<a href="/2">第2章</a>`)
			}
			fmt.Fprint(w, `<a href="/3">第3章</a></main>`)
		case "/1", "/2", "/3":
			if r.URL.Path == "/1" {
				first.Add(1)
			}
			fmt.Fprintf(w, "<h1>第%s章</h1><main>正文</main>", r.URL.Path[1:])
		default:
			t.Error(r.URL)
		}
	})
	b := visit(t, a)
	path := "/manage/scan/" + str(s.ID)
	b.post(path, 403, "action", "save")
	b.signup("admin@example.test")
	b.post(path, 422, "action", "save", "pattern", "https://other.test/{id}")
	b.post(path, 303, "action", "save", "channel", "0", "minutes", "30", "interval", "500", "daily", "50", "pages", "2", "download", "all")
	contains(t, b.get("/manage", 200), "自动扫描", "原创短篇")
	a.scanDue()
	job := one(a.db, "select * from collection_tasks where mode='auto'")
	if job == nil {
		t.Fatal("没有安排目录同步")
	}
	a.process(job)
	id := job.i("novel_id")
	if first.Load() != 1 || one(a.db, "select count(content) n from chapters where novel_id=?", id).i("n") != 2 {
		t.Fatal("未下载正文")
	}
	if one(a.db, "select gaps from scan_books where novel_id=?", id).i("gaps") != 1 {
		t.Fatal("未识别缺章")
	}
	a.scanDue()
	if len(all(a.db, "select id from collection_tasks")) != 1 {
		t.Fatal("重复排队")
	}
	version.Store(1)
	run(a.db, "update novels set next_check_at=null where id=?", id)
	b.post(path, 303, "action", "pause")
	a.scanDue()
	if one(a.db, "select id from collection_tasks where novel_id=? and state='queued'", id) != nil {
		t.Fatal("暂停后仍在排队")
	}
	b.post(path, 303, "action", "resume")
	a.scanDue()
	a.process(found(one(a.db, "select * from collection_tasks where state='queued'")))
	if first.Load() != 1 || one(a.db, "select count(content) n from chapters where novel_id=?", id).i("n") != 3 {
		t.Fatal("未增量补齐")
	}
	if one(a.db, "select gaps from scan_books where novel_id=?", id).i("gaps") != 0 {
		t.Fatal("补章后仍有告警")
	}
	contains(t, b.get("/manage/progress", 200), "星海", "完成", "共收录 1 本")
}
func TestThreeSources(t *testing.T) {
	a := fixture(t)
	for i := 0; i < 3; i++ {
		s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { t.Error(r.URL) })
		_, err := a.collector.catalogue(s.ID, "/work", []byte(`<h1>独一份</h1><em>清风</em><main><a href="/1">星</a><a href="/2">月</a><a href="/3">海</a></main>`))
		check(err)
	}
	if strings.Count(visit(t, a).get("/suggest?q=独一份", 200), "独一份") != 1 {
		t.Fatal("三个来源重复展示")
	}
	if n := one(a.db, "select count(distinct work_key) n,count(work_key) k from novels where title='独一份'"); n.i("n") != 1 || n.i("k") != 3 {
		t.Fatal(n)
	}
}
func TestHotDelay(t *testing.T) {
	if nextDelay("连载", "", 10) >= nextDelay("连载", "", 0) || nextDelay("完结", "", 10) != 7*24*time.Hour {
		t.Fatal("热度与完结重检计划不符")
	}
}

func TestRangeBudgetAndResume(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var count atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		switch r.URL.Path {
		case "/book/1":
			http.NotFound(w, r)
		case "/book/2":
			fmt.Fprint(w, `<h1>江上</h1><main><a href="/early">第一章</a><a href="/last">第二章</a></main>`)
		case "/last":
			fmt.Fprint(w, "<h1>第二章</h1><main>末章</main>")
		case "/early":
			fmt.Fprint(w, "<h1>第一章</h1><main>前文</main>")
		default:
			t.Error(r.URL)
		}
	})
	b := visit(t, a)
	b.get("/manage/progress", 403)
	b.signup("admin@example.test")
	path := "/manage/scan/" + str(s.ID)
	fields := []string{"action", "save", "minutes", "60", "interval", "500", "daily", "5", "pages", "1", "download", "new", "first", "1", "last", "2", "pattern", "/book/{id}"}
	b.post(path, 303, fields...)
	a.scanDue()
	if n := one(a.db, "select count(*) n from novels where book_source_id=?", s.ID).i("n"); n != 1 {
		t.Fatal("空编号不应入库", n)
	}
	a.process(found(a.nextJob()))
	if count.Load() != 3 || one(a.db, "select count(*) n from chapters where content='末章'").i("n") != 1 {
		t.Fatal("仅增量模式误下载历史章节")
	}
	fields[11] = "all"
	b.post(path, 303, fields...)
	a.scanDue()
	a.process(found(a.nextJob()))
	if count.Load() != 4 {
		t.Fatal("未补齐旧章", count.Load())
	}
	b.post(path, 303, fields...)
	a.scanDue()
	if a.nextJob() != nil || one(a.db, "select cursor from scan_plans").i("cursor") != 3 {
		t.Fatal("编号进度或额度丢失")
	}
	if _, err := a.scanner.fetch(s, "/last", "UTF-8", nil); err != errScanStopped {
		t.Fatal("突破上限", err)
	}
	run(a.db, "update source_pacing set day='2000-01-01'")
	if _, err := a.scanner.fetch(s, "/last", "UTF-8", nil); err != nil {
		t.Fatal(err)
	}
	if one(a.db, "select used from source_pacing").i("used") != 1 {
		t.Fatal("未重置每日用量")
	}
}
func TestWorkerLock(t *testing.T) {
	path := t.TempDir() + "/books.sqlite"
	db := openDB(path)
	defer db.Close()
	lock, err := workerLock(path)
	check(err)
	if other, e := workerLock(path); e == nil {
		other.Close()
		t.Fatal("重复启动")
	}
	check(lock.Close())
	again, err := workerLock(path)
	check(err)
	check(again.Close())
}
func TestQuotaDuringDownload(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var count atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		fmt.Fprintf(w, "<h1>%s</h1><main>正文</main>", r.URL.Path[1:])
	})
	id, e := a.collector.catalogue(s.ID, "/work", []byte(`<main><a href="/1">1</a><a href="/2">2</a></main>`))
	check(e)
	run(a.db, "insert into scan_plans(source_id,minutes,interval_ms,daily,channels,pages,download,next_run) values(?,30,500,5,'/latest',1,'all','2099-01-01')", s.ID)
	run(a.db, "insert into scan_books(novel_id) values(?)", id)
	run(a.db, "insert into source_pacing(source_id,last_ms,day,used) values(?,0,?,3)", s.ID, now()[:10])
	a.scanDue()
	a.process(found(a.nextJob()))
	if a.nextJob() != nil || count.Load() != 1 || one(a.db, "select state from collection_tasks").s("state") != "queued" {
		t.Fatal("额度用完时任务应等待")
	}
	run(a.db, "update source_pacing set day='2000-01-01'")
	a.process(found(a.nextJob()))
	if count.Load() != 2 || one(a.db, "select done from collection_tasks where state='done'").i("done") != 2 {
		t.Fatal("未断点续传")
	}
}

func TestRangeWithExistingCatalogue(t *testing.T) {
	a := fixture(t)
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("已有目录不应重抓历史章节 %v", r.URL)
	})
	id, e := a.collector.catalogue(s.ID, "/book/1", []byte(`<main><a href="/1">1</a><a href="/2">2</a></main>`))
	check(e)
	run(a.db, `insert into scan_plans(source_id,minutes,interval_ms,daily,channels,pages,download,pattern,first_id,last_id,cursor) values(?,30,500,10,'',1,'new','/book/{id}',1,1,1)`, s.ID)
	a.scanDue()
	if one(a.db, "select baseline from scan_books where novel_id=?", id).i("baseline") == 0 {
		t.Fatal("没有保留已有目录的增量起点")
	}
	a.process(found(a.nextJob()))
	_, e = a.collector.catalogue(s.ID, "/book/1", []byte(`<main><a href="/1">1</a><a href="/2">2</a><a href="/3">3</a></main>`))
	check(e)
	a.scanDue()
	if a.nextJob() == nil {
		t.Fatal("手动同步到新章后，应安排补齐正文")
	}
}
func TestSourceRankingAndLag(t *testing.T) {
	a := fixture(t)
	var top int
	for i := 0; i < 2; i++ {
		s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { t.Error(r.URL) })
		catalog := `<main><a href="/1">一</a><a href="/2">二</a><a href="/3">三</a>`
		top, _ = a.collector.catalogue(s.ID, "/books/9", []byte("<h1>云山</h1><em>拂晓</em>"+catalog+"</main>"))
		run(a.db, "insert into scan_books(novel_id) values(?)", top)
		run(a.db, "update novels set published_at=? where id=?", stamp(time.Now().Add(-10*time.Minute)), top)
		run(a.db, "update book_sources set successes=?,failures=? where id=?", i*20, (1-i)*20, s.ID)
		_, e := a.collector.catalogue(s.ID, "/books/9", []byte(catalog+`<a href="/4">四</a></main>`))
		check(e)
		lag := one(a.db, "select lag from source_quality where id=?", s.ID).i("lag")
		if lag < 9 || lag > 11 {
			t.Fatal("更新时间错误", lag)
		}
	}
	contains(t, visit(t, a).get("/suggest?q=云山", 200), "/books/"+str(top))
}

func TestPausedPlanDoesNotBlockManualDownload(t *testing.T) {
	a := fixture(t)
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { t.Error("不应发起请求") })
	id, e := a.collector.catalogue(s.ID, "/work", []byte(`<main><a href="/1">一</a></main>`))
	check(e)
	run(a.db, "insert into scan_plans(source_id,enabled,minutes,interval_ms,daily,channels,pages,download) values(?,0,30,500,10,'/latest',1,'none')", s.ID)
	a.enqueue(id, "auto")
	if a.nextJob() != nil {
		t.Fatal("暂停未生效")
	}
	a.enqueue(id, "all")
	if a.nextJob().s("mode") != "all" {
		t.Fatal("暂停的扫描计划阻止了手动下载")
	}
}
