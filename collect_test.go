package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testSite(t *testing.T, a *app, fn http.HandlerFunc) site {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *\nDisallow: /blocked")
			return
		}
		fn(w, r)
	}))
	t.Cleanup(srv.Close)
	var item struct{ Rules map[string]any }
	check(json.Unmarshal(file("database/sources/demo.json"), &item))
	item.Rules["interval_ms"] = 500
	item.Rules["list_next"] = "下一页"
	item.Rules["chapter_scope"] = []string{"<main>", "</main>"}
	item.Rules["volume_title"] = []string{"<h2>", "</h2>"}
	item.Rules["directory_next"] = "继续"
	item.Rules["next_page"] = row{"label": "下页", "suffix": "-{page}"}
	buf, e := json.Marshal(item.Rules)
	check(e)
	s := a.collector.site(row{"origin": srv.URL, "name": "测试站", "enabled": 1, "rules": string(buf)})
	saveSource(a.db, s)
	s.ID = one(a.db, "select id from book_sources where origin=?", s.Origin).i("id")
	return s
}
func TestCatalogue(t *testing.T) {
	a := fixture(t)
	c := a.collector
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected %s", r.URL) })
	sync := func(raw string) (int, error) {
		return c.catalogue(s.ID, "/work", []byte("<h1>星海</h1><main>"+raw+"</main>"))
	}
	id, e := sync(`<h2>上</h2><a href="/1">一</a><a href="/3">三</a>`)
	check(e)
	last := one(a.db, "select id from chapters where novel_id=? and position=2", id).i("id")
	run(a.db, "update chapters set content='旧缓存' where id=?", last)
	b := visit(t, a)
	b.get("/read/"+str(last), 200)
	_, e = sync(`<h2>上</h2><a href="/1">一</a><a href="/2">二</a><h2>下</h2><a href="/3">终</a>`)
	check(e)
	_, e = sync(`<h2>上</h2><a href="/1">一</a><a href="/2">二</a><h2>下</h2><a href="/33">终</a>`)
	check(e)
	for _, bad := range []string{`<a href="/1">一</a>`, `<a href="/33">终</a><a href="/2">二</a><a href="/1">一</a>`, `<a href="https://invalid.example/">站外</a>`} {
		if _, e = sync(bad); e == nil {
			t.Fatal("错误目录被接纳")
		}
	}
	v := one(a.db, "select c.* from chapters c join reading_records r on c.id=r.chapter_id where c.id=?", last)
	if v.i("position") != 3 || v.s("title") != "终" || v.s("volume") != "下" || v.s("content") != "旧缓存" {
		t.Fatal(v)
	}
}
func TestOnline(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var requests atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		const first = `<article><a href="/work">星海</a><em>清风</em><small>科幻</small><s>完结</s></article>`
		switch r.URL.Path {
		case "/latest", "/search":
			fmt.Fprint(w, first+`<a href="/more">下一页</a>`)
		case "/more":
			fmt.Fprint(w, first+`<article><a href="/other">雨</a><em>小七</em></article>`)
		case "/work":
			fmt.Fprint(w, `<h1>星海</h1><w>120万字</w><main><a href="/a">星</a></main><a href="/d">继续</a>`)
		case "/d":
			fmt.Fprint(w, `<main><a href="/a">星</a><a href="/b">海</a></main>`)
		case "/a":
			fmt.Fprint(w, `<h1>星</h1><main>第一段</main><a href="/a-2">下页</a>`)
		case "/a-2":
			fmt.Fprint(w, `<h1>星</h1><main>第二段</main>`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	b := visit(t, a)
	path := "/?source=" + str(s.ID)
	contains(t, b.get(path, 200), "星海", "下一批")
	b.get(path, 200)
	if requests.Load() != 1 {
		t.Fatal("未缓存")
	}
	second := b.get(path+"&remote=2", 200)
	contains(t, second, "小七")
	if strings.Contains(second, "星海") {
		t.Fatal("重复书籍")
	}
	n := one(a.db, "select id from novels where title='星海'").s("id")
	contains(t, b.get("/books/"+n, 200), "1200000", "共 2 章")
	ch := one(a.db, "select id from chapters where novel_id=? order by position", n)
	contains(t, b.get("/read/"+ch.s("id"), 200), "第一段", "第二段")
	contains(t, b.get("/remote/"+str(s.ID)+"?q=星海", 200), "清风", "checked")
}
func TestCacheJob(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var bad, total atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		if r.URL.Path == "/2" && bad.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, "<h1>%s</h1><main>内容</main>", r.URL.Path[1:])
	})
	id, e := a.collector.catalogue(s.ID, "/work", []byte(`<main><a href="/1">1</a><a href="/2">2</a><a href="/3">3</a></main>`))
	check(e)
	a.enqueue(id, "all")
	a.enqueue(id, "all")
	b := visit(t, a)
	b.signup("admin@example.test")
	b.post("/manage/task/1", 303, "action", "pause")
	a.process(one(a.db, "select * from collection_tasks where id=1"))
	if total.Load() != 0 {
		t.Fatal("暂停无效")
	}
	b.post("/manage/task/1", 303, "action", "resume")
	a.process(one(a.db, "select * from collection_tasks where id=1"))
	if len(all(a.db, "select id from collection_tasks")) != 1 || one(a.db, "select position from chapters where novel_id=? and content is null", id).i("position") != 2 {
		t.Fatal("缓存未按预期跳过错误章节")
	}
	run(a.db, "update collection_tasks set retry_at=?", stamp(time.Now().Add(-time.Minute)))
	a.retry()
	a.process(one(a.db, "select * from collection_tasks where id=1"))
	if total.Load() != 4 || one(a.db, "select state from collection_tasks where id=1")["state"] != "done" {
		t.Fatal("重试出错")
	}
	contains(t, b.get("/books/"+str(id), 200), "下载 TXT")
}
func TestBoundaries(t *testing.T) {
	t.Parallel()
	a := fixture(t)
	var count atomic.Int32
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path == "/limit" {
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, `<h1>开端</h1><main>第一段</main><a href="/2">下页</a>`)
	})
	c := a.collector
	id, e := c.catalogue(s.ID, "/work", []byte(`<main><a href="/1">开端</a></main>`))
	check(e)
	run(a.db, "update chapters set content='旧正文' where novel_id=?", id)
	ch := one(a.db, "select id from chapters where novel_id=?", id)
	if _, e = c.content(ch.i("id"), true); e == nil {
		t.Fatal("跨章分页被写入")
	}
	text, e := c.content(ch.i("id"), false)
	if e != nil || text != "旧正文" {
		t.Fatal("损坏旧正文")
	}
	for _, address := range []string{"/limit", "/1", "https://invalid.example/a"} {
		if _, e = c.fetch(s, address, "UTF-8", nil); e == nil {
			t.Fatal(address)
		}
	}
	if count.Load() != 2 {
		t.Fatal(count.Load())
	}
}
func TestVersions(t *testing.T) {
	a := fixture(t)
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { t.Error(r.URL) })
	html := `<h1>长安夜行录</h1><em>砚九</em><main><a href="/1">雨中灯</a><a href="/2">半双鞋</a><a href="/3">天明以前</a></main>`
	id, e := a.collector.catalogue(s.ID, "/story", []byte(html))
	check(e)
	b := visit(t, a)
	contains(t, b.get("/read/1", 200), "换源续读")
	b.post("/read/1/progress", 204, "progress", "721")
	b.post("/switch/1/"+str(id), 303)
	if one(a.db, "select progress from reading_records where novel_id=?", id).i("progress") != 721 {
		t.Fatal("换源后进度不正确")
	}
	run(a.db, "update chapters set title='雨中灯' where novel_id=? and position=2", id)
	if path := b.post("/switch/1/"+str(id), 303); path != "/books/"+str(id) {
		t.Fatal(path)
	}
}

func TestPreloadWindow(t *testing.T) {
	a := fixture(t)
	s := testSite(t, a, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<h1>第七节</h1><main>正文</main>") })
	var links strings.Builder
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&links, `<a href="/%d">第%d节</a>`, i, i)
	}
	id, e := a.collector.catalogue(s.ID, "/b", []byte("<main>"+links.String()+"</main>"))
	check(e)
	run(a.db, "update chapters set content='已读' where position<=6 and novel_id=?", id)
	a.enqueue(id, "pre:1")
	a.process(one(a.db, "select * from collection_tasks where novel_id=?", id))
	if one(a.db, "select id from chapters where position=7 and novel_id=? and fetch_error is null and content is null", id) == nil {
		t.Fatal("预读超出接下来五章")
	}
}
