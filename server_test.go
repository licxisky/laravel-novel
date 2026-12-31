package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type browser struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	token  string
}

func fixture(t *testing.T) *app {
	t.Helper()
	db := openDB(filepath.Join(t.TempDir(), "library.sqlite"))
	t.Cleanup(func() { db.Close() })
	seed(db)
	a := newApp(db)
	a.admin = 1
	return a
}
func visit(t *testing.T, a *app) *browser {
	b := &browser{t: t, h: a.handler()}
	b.get("/", 200)
	return b
}
func (b *browser) request(method, path string, body io.Reader, kind string, code int) string {
	b.t.Helper()
	req := httptest.NewRequest(method, path, body)
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if b.cookie != nil {
		req.AddCookie(b.cookie)
	}
	if b.token != "" {
		req.Header.Set("X-CSRF-TOKEN", b.token)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.Name == "shuyue_go" {
			b.cookie = c
		}
	}
	s := w.Body.String()
	if w.Code != code {
		b.t.Fatalf("%s %s got %d want %d: %.200s", method, path, w.Code, code, s)
	}
	if tok := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(s); tok != nil {
		b.token = tok[1]
	}
	if code == 303 {
		return w.Header().Get("Location")
	}
	return s
}
func (b *browser) get(path string, code int) string {
	b.t.Helper()
	return b.request("GET", path, nil, "", code)
}
func (b *browser) post(path string, code int, fields ...string) string {
	b.t.Helper()
	form := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		form.Set(fields[i], fields[i+1])
	}
	return b.request("POST", path, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", code)
}
func (b *browser) upload(path, key, name string, buf []byte, code int) string {
	b.t.Helper()
	var payload bytes.Buffer
	w := multipart.NewWriter(&payload)
	f, e := w.CreateFormFile(key, name)
	check(e)
	_, e = f.Write(buf)
	check(e)
	check(w.Close())
	return b.request("POST", path, &payload, w.FormDataContentType(), code)
}
func (b *browser) signup(email string) {
	b.t.Helper()
	b.post("/register", 303, "email", email, "password", "test-pass-1")
	b.get("/shelf", 200)
}
func contains(t *testing.T, body string, expected ...string) {
	t.Helper()
	for _, s := range expected {
		if !strings.Contains(body, s) {
			t.Fatalf("没有找到 %q，响应长度 %d", s, len(body))
		}
	}
}
func TestReader(t *testing.T) {
	a := fixture(t)
	b := visit(t, a)
	seed(a.db)
	if one(a.db, "select count(*) n from chapters").i("n") != 55 {
		t.Fatal("重复章节")
	}
	for _, path := range []string{"/", "/books/1", "/history", "/history/search", "/personal", "/sources", "/lists", "/shelf", "/?sort=hot", "/?sort=latest", "/?tag=悬疑", "/?q=长安&scope=all"} {
		t.Run(path, func(t *testing.T) { b.get(path, 200) })
	}
	for _, term := range []string{"长安夜行录", "《长安夜行录》", "長安夜行錄", "长安 夜行录", "长安夜行录 砚九", "changanyexinglu", "cayxl"} {
		t.Run(term, func(t *testing.T) { contains(t, b.get("/suggest?q="+url.QueryEscape(term), 200), "长安夜行录") })
	}
	contains(t, b.get("/?q=雨中灯&scope=chapter", 200), "长安夜行录")
	contains(t, b.get("/?q=许循&scope=content", 200), "雨中灯")
	b.get("/api/user", 401)
	b.get("/manage", 403)
	b.get("/author", 403)
	b.get("/read/99999999", 404)
	page := b.get("/read/1", 200)
	if strings.Contains(page, "半双鞋") {
		t.Fatal("阅读页提前加载了整个目录")
	}
	contains(t, b.get("/books/1/directory?find=2", 200), "半双鞋")
	b.post("/books/1/shelf", 303)
	b.post("/books/1/follow", 303, "folder", "睡前", "_method", "PUT")
	contains(t, b.get("/shelf?folder=睡前", 200), "未读 2 章")
	b.post("/read/1/progress", 204, "progress", "4200")
	b.post("/pulse/1", 204)
	b.post("/pulse/1", 204)
	b.post("/marks/1", 303, "note", "<笔记>", "progress", "4500")
	b.signup("test@example.com")
	contains(t, b.get("/personal", 200), "0.5 分钟", "&lt;笔记&gt;")
	contains(t, b.get("/read/1", 200), `data-progress="4200"`)
	contains(t, b.get("/read/1?mark=1", 200), `data-progress="4500"`)
	contains(t, b.get("/shelf", 200), "睡前")
	contains(t, b.get("/download/1", 200), "雨中灯", "半双鞋")
	b.get("/download/2/1", 404)
	data := b.get("/history/export", 200)
	contains(t, data, "4500")
	b.post("/history/1", 303, "_method", "DELETE")
	b.upload("/history/import", "history", "old.json", []byte(data), 303)
	contains(t, b.get("/history", 200), "雨中灯")
	b.post("/logout", 303)
	b.get("/", 200)
	b.get("/api/user", 401)
	b.post("/login", 303, "email", "test@example.com", "password", "test-pass-1")
	b.get("/personal", 200)
	contains(t, b.get("/api/user", 200), "test@example.com")
}
func TestAccess(t *testing.T) {
	a := fixture(t)
	admin := visit(t, a)
	other := visit(t, a)
	old := admin.token
	admin.token = ""
	admin.post("/books/1/shelf", 403)
	admin.token = old
	other.upload("/import", "book", "书.txt", []byte("文本"), 403)
	admin.signup("admin@example.test")
	other.signup("other@example.test")
	admin.get("/manage", 200)
	other.get("/manage", 403)
	admin.post("/lists", 303, "name", "我的书单")
	admin.post("/lists", 303, "name", "公开书单", "public", "1")
	location := admin.upload("/import", "book", "秘密.txt", []byte("第一章 起\n私人内容\n第二章 终\n结尾"), 303)
	contains(t, admin.get(location, 200), "此书仅你可见", "第二章 终")
	id := strings.TrimPrefix(location, "/books/")
	ch := one(a.db, "select id from chapters where novel_id=?", id).s("id")
	for _, path := range []string{location, location + "/cache", location + "/directory", "/read/" + ch, "/download/" + id} {
		other.get(path, 404)
	}
	if strings.Contains(other.get("/?q=私人内容&scope=content", 200), "秘密") {
		t.Fatal("私有内容泄露")
	}
	admin.post(location+"/lists", 303, "list", "1")
	admin.post(location+"/lists", 403, "list", "2")
	admin.post("/lists/1", 422, "name", "我的书单", "public", "1")
	other.post("/books/1/lists", 404, "list", "1")
	contains(t, admin.get("/lists", 200), "秘密")
	if strings.Contains(other.get("/lists", 200), "我的书单") {
		t.Fatal("私人书单泄露")
	}
	other.post("/comments/1", 303, "body", "<脚本>", "rating", "4")
	other.post("/comments/1/1", 303, "body", "讨论")
	contains(t, admin.get("/read/1", 200), "讨论")
	contains(t, admin.get("/books/1", 200), "&lt;脚本&gt;", "4 / 5 分")
	admin.post("/feedback", 303, "type", "comment", "id", "1", "reason", "反馈内容")
	other.post("/moderate/1", 403, "hide", "1")
	contains(t, admin.get("/manage", 200), "反馈内容")
	admin.post("/moderate/1", 303, "hide", "1")
	if strings.Contains(admin.get("/books/1", 200), "&lt;脚本&gt;") {
		t.Fatal("未隐藏")
	}
}
func TestAuthor(t *testing.T) {
	a := fixture(t)
	admin := visit(t, a)
	author := visit(t, a)
	admin.signup("admin@example.com")
	author.signup("author@example.com")
	fields := []string{"title", "风起", "author", "林", "category", "小说", "heading", "开篇", "body", "山雨欲来"}
	author.post("/author", 303, fields...)
	contains(t, author.get("/author?edit=1", 200), "山雨欲来")
	admin.post("/author", 404, append(fields, "id", "1")...)
	author.post("/author", 303, append(fields, "id", "1", "submit", "1")...)
	author.post("/author/1/decision", 403, "result", "publish")
	contains(t, admin.get("/manage", 200), "风起")
	admin.post("/author/1/decision", 303, "result", "publish")
	admin.post("/author/1/decision", 404, "result", "publish")
	n := one(a.db, "select id from novels where title='风起'").s("id")
	author.post("/author", 303, "novel_id", n, "heading", "尾声", "body", "平静", "submit", "1", "complete", "1")
	admin.post("/author/2/decision", 303, "result", "publish")
	contains(t, admin.get("/books/"+n, 200), "完结", "共 2 章", "尾声")
}
func TestEpub(t *testing.T) {
	a := fixture(t)
	b := visit(t, a)
	b.signup("user@example.test")
	for _, href := range []string{"one.xhtml", "../bad"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for name, data := range map[string]string{"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OPS/book.opf"/></rootfiles></container>`, "OPS/book.opf": fmt.Sprintf(`<package><metadata><title>测试读物</title></metadata><manifest><item id="c1" href="%s"/></manifest><spine><itemref idref="c1"/></spine></package>`, href), "OPS/one.xhtml": `<html><body><h1>散文</h1><p>夏日</p><script>不要读取</script></body></html>`} {
			f, e := z.Create(name)
			check(e)
			io.WriteString(f, data)
		}
		check(z.Close())
		code := 303
		if href == "../bad" {
			code = 422
		}
		b.upload("/import", "book", "demo.epub", buf.Bytes(), code)
	}
	r := one(a.db, "select c.content from chapters c join novels n on n.id=c.novel_id where n.title='测试读物'")
	if r["content"] != "散文\n夏日" {
		t.Fatalf("%v", r)
	}
}
func TestLegacyRules(t *testing.T) {
	s := importRules(file("tests/Fixtures/reader.rule"))[0]
	if s.Origin != "https://books.test" || s.Rules.Charset != "GBK" {
		t.Fatal(s)
	}
	for _, name := range []string{"biquge", "demo"} {
		s := importRules(file("database/sources/" + name + ".json"))[0]
		if len(s.Rules.Store) == 0 {
			t.Fatal(name)
		}
	}
	var raw row
	check(json.Unmarshal(file("database/sources/biquge.json"), &raw))
}

func TestJSONProgress(t *testing.T) {
	b := visit(t, fixture(t))
	b.get("/read/1", 200)
	b.request("POST", "/read/1/progress", strings.NewReader(`{"progress":2850}`), "application/json", 204)
	contains(t, b.get("/read/1", 200), `data-progress="2850"`)
}
func TestCommandDefaults(t *testing.T) {
	a := fixture(t)
	t.Chdir(t.TempDir())
	defer func() {
		if v := recover(); v != nil {
			t.Fatalf("默认参数没有兼容旧版命令 %v", v)
		}
	}()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.URL.Path) }))
	defer site.Close()
	a.batch("novel:get", []string{site.URL + "/book/"})
	contains(t, string(file("storage/app/novel/127.0.0.1/0/1.html")), "/book/1")
}

func TestLaravelGuestCookie(t *testing.T) {
	// 用 Laravel 13 的 Encrypter 和专用测试密钥生成的固定样本。
	t.Setenv("APP_KEY", strings.Repeat("g", 32))
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "shuyue_guest", Value: "eyJpdiI6IjFUcGNrT2x6aElDdUg0MUQwa2N6b2c9PSIsInZhbHVlIjoib1djOFlTZTFtam1OUlVGQ2Y4dmlkb1F5OXVIazNpelR3T0J4VDFSbTRQeHpNcktnUjFjemplbGFBRnJNOC9GM3YrenJ4R2ZXb0M2Zkw4eUNZZlh2Z3Q2N0NIVElSUGQzSkpXWnFySGR0S2c9IiwibWFjIjoiYmI4ZWM0YjQzZDliODNmNGFhNmU1MTI1ZmMxMGVmMmRjNmE1ZjZlMjYwMDNjZjJmYjU5MjBmZTRjYWIwYmU1MyIsInRhZyI6IiJ9"})
	if legacyReader(req) != "guest:aaaa1111-2222-3333-4444-bbbbbbbbbbbb" {
		t.Fatal("旧游客丢失")
	}
	t.Setenv("APP_KEY", strings.Repeat("x", 32))
	if legacyReader(req) != "" {
		t.Fatal("错误密钥也能认证")
	}
}
func TestClassicLink(t *testing.T) {
	b := visit(t, fixture(t))
	contains(t, b.get("/books/13", 200), `href="https://`)
}
