package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

type app struct {
	db        *sql.DB
	tpl       *template.Template
	admin     int
	collector *collector
	scanner   *collector
	jobs      chan int
}
type page struct {
	*app
	w                     http.ResponseWriter
	r                     *http.Request
	data                  row
	reader, session, csrf string
	uid                   int
}
type problem struct {
	code int
	msg  string
}

func require(ok bool, code int, msg string) {
	if !ok {
		panic(problem{code, msg})
	}
}
func found(r row) row                { require(r != nil, 404, "没有找到内容"); return r }
func (p *page) form(k string) string { return strings.TrimSpace(p.r.FormValue(k)) }
func (p *page) field(k string, n int) string {
	v := p.form(k)
	require(v != "" && utf8.RuneCountInString(v) <= n, 422, "请检查输入内容")
	return v
}
func (p *page) id(k string) int { return num(p.r.PathValue(k)) }
func (p *page) post() bool      { return p.r.Method != "GET" && p.r.Method != "HEAD" }
func (p *page) json(v any) {
	p.w.Header().Set("Content-Type", "application/json")
	check(json.NewEncoder(p.w).Encode(v))
}
func (p *page) goTo(path, msg string) {
	if path == "" {
		path = "/"
		if u, e := url.Parse(p.r.Referer()); e == nil && u.Host == p.r.Host && !strings.HasPrefix(u.Path, "//") {
			path = u.RequestURI()
		}
	}
	if msg != "" {
		run(p.db, "update go_sessions set notice=? where token=?", msg, p.session)
	}
	http.Redirect(p.w, p.r, path, http.StatusSeeOther)
}
func (p *page) render(name, title string) {
	v := p.data
	v["title"] = title
	v["path"] = p.r.URL.Path
	v["csrf"] = p.csrf
	v["uid"] = p.uid
	v["admin"] = p.uid > 0 && p.uid == p.admin
	v["year"] = time.Now().Year()
	if p.uid != 0 {
		v["user"] = one(p.db, "select id,name,email from users where id=?", p.uid)
	}
	v["recent"] = all(p.db, "select * from search_histories where reader=? order by searched_at desc,id desc limit 8", p.reader)
	v["updates"] = one(p.db, "select count(*) n from reading_records r where reader=? and shelved_at is not null and following=1 and exists(select 1 from chapters c where c.novel_id=r.novel_id and c.created_at>r.seen_at)", p.reader).i("n")
	if v.s("notice") != "" {
		run(p.db, "update go_sessions set notice=null where token=?", p.session)
	}
	var buf bytes.Buffer
	if name != "directory" {
		check(p.tpl.ExecuteTemplate(&buf, "header", v))
	}
	check(p.tpl.ExecuteTemplate(&buf, name, v))
	if name != "directory" {
		check(p.tpl.ExecuteTemplate(&buf, "footer", v))
	}
	p.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	p.w.Write(buf.Bytes())
}
func (p *page) paginate(n, size int) int {
	count := max(1, (n+size-1)/size)
	i := min(count, max(1, num(p.form("page"))))
	p.data["page"] = i
	p.data["pages"] = count
	p.data["total"] = n
	link := func(n int) string { q := p.r.URL.Query(); q.Set("page", str(n)); return "?" + q.Encode() }
	if i > 1 {
		p.data["prevPage"] = link(i - 1)
	}
	if i < count {
		p.data["nextPage"] = link(i + 1)
	}
	return (i - 1) * size
}
func newApp(db *sql.DB) *app {
	fn := template.FuncMap{
		"s": str, "inc": func(i int) int { return i + 1 }, "short": func(v any, n int) string { r := []rune(str(v)); return string(r[:min(n, len(r))]) },
		"sprite": func(v any) string {
			i := num(v)
			if i < 0 || i >= 18 {
				return ""
			}
			return []string{"spring", "autumn", "classics"}[i/6]
		},
		"col": func(v any) int { return num(v) % 3 * 50 }, "top": func(v any) int { return num(v) % 6 / 3 * 100 },
		"link": func(q row, args ...any) string {
			v := url.Values{}
			for k, a := range q {
				if k != "page" && k != "remote" && str(a) != "" {
					v.Set(k, str(a))
				}
			}
			for i := 0; i < len(args); i += 2 {
				v.Set(str(args[i]), str(args[i+1]))
			}
			return "/?" + v.Encode() + "#library"
		},
		"dict": func(args ...any) row {
			v := row{}
			for i := 0; i < len(args); i += 2 {
				v[str(args[i])] = args[i+1]
			}
			return v
		},
	}
	t := template.Must(template.New("web").Funcs(fn).ParseGlob("web/templates/*.html"))
	scanner := newCollector(db)
	scanner.auto = true
	return &app{db: db, scanner: scanner, tpl: t, admin: num(os.Getenv("READER_ADMIN_ID")), collector: newCollector(db), jobs: make(chan int, 1)}
}
func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	for _, dir := range []string{"images", "build"} {
		mux.Handle("GET /"+dir+"/", http.StripPrefix("/"+dir+"/", http.FileServer(http.Dir("public/"+dir))))
	}
	for _, name := range []string{"favicon.ico", "robots.txt"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "public/"+name) })
	}
	add := func(patterns string, fn func(*page)) {
		for _, pattern := range strings.Split(patterns, ",") {
			mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				defer func() {
					if err := recover(); err != nil {
						if v, ok := err.(problem); ok {
							http.Error(w, v.msg, v.code)
							return
						}
						log.Printf("请求失败, path=%s, error=%v", r.URL.Path, err)
						http.Error(w, "操作失败，请稍后重试", 500)
					}
				}()
				p := &page{app: a, w: w, r: r, data: row{}}
				p.identify()
				if p.post() {
					token := r.Header.Get("X-CSRF-TOKEN")
					if token == "" {
						token = r.PostFormValue("_token")
					}
					require(token == p.csrf, 403, "页面已过期，请刷新重试")
				}
				if r.URL.Path == "/api/user" {
					require(p.uid != 0, 401, "请先登录")
				}
				if strings.HasPrefix(r.URL.Path, "/manage") || strings.Contains(pattern, "/metadata") || strings.HasPrefix(pattern, "PUT /sources") || strings.HasPrefix(pattern, "POST /moderate") || strings.Contains(pattern, "/decision") {
					require(p.uid > 0 && p.uid == a.admin, 403, "需要维护者权限")
				}
				p.limit(pattern)
				fn(p)
			})
		}
	}
	add("GET /{$},GET /suggest", (*page).home)
	add("GET /books/{id},GET /books/{id}/directory", (*page).detail)
	add("GET /read/{chapter},POST /read/{chapter}/progress,POST /pulse/{chapter},POST /marks/{chapter},POST /read/{chapter}/refresh,POST /read/{chapter}/preload", (*page).read)
	add("POST /switch/{chapter}/{target}", (*page).switchSource)
	add("GET /download/{id},GET /download/{id}/{chapter}", (*page).download)
	add("GET /books/{id}/cache,POST /books/{id}/cache,POST /books/{id}/refresh,POST /books/{id}/shelf,PUT /books/{id}/follow,POST /books/{id}/metadata,DELETE /private/{id}", (*page).bookAction)
	add("GET /shelf,GET /history,GET /history/search,DELETE /history/{id},DELETE /search/{id},GET /history/export,POST /history/import", (*page).history)
	add("POST /login,POST /register,POST /logout,GET /api/user", (*page).account)
	add("GET /personal,DELETE /marks/{id},POST /import", (*page).personal)
	add("GET /lists,POST /lists,POST /lists/{id},DELETE /lists/{id},POST /books/{id}/lists,POST /comments/{id},POST /comments/{id}/{chapter},DELETE /comments/{id},POST /feedback,POST /moderate/{id}", (*page).community)
	add("GET /author,POST /author,POST /author/{id}/decision", (*page).author)
	add("POST /manage/scan/{id}", (*page).scanSettings)
	add("GET /manage/progress,GET /sources,PUT /sources/{id},GET /remote/{id},GET /manage,PUT /manage/preview/{id},POST /manage/restore/{id},POST /manage/collect,POST /manage/task/{id}", (*page).sources)
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" || r.Method == "PUT" || r.Method == "DELETE" {
			r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
			if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				var fields map[string]any
				if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
					http.Error(w, "请求无效", 400)
					return
				}
				r.PostForm = url.Values{}
				for k, v := range fields {
					r.PostForm.Set(k, str(v))
				}
				r.Form = r.URL.Query()
				for k, v := range r.PostForm {
					r.Form[k] = v
				}
			} else if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
				if e := r.ParseMultipartForm(12 << 20); e != nil {
					http.Error(w, "文件过大或格式错误", 422)
					return
				}
			} else if e := r.ParseForm(); e != nil {
				http.Error(w, "请求无效", 400)
				return
			}
			if m := strings.ToUpper(r.PostForm.Get("_method")); r.Method == "POST" && (m == "DELETE" || m == "PUT") {
				r.Method = m
			}
		}
		mux.ServeHTTP(w, r)
	}))
}
func (p *page) identify() {
	c, e := p.r.Cookie("shuyue_go")
	var s row
	if e == nil {
		s = one(p.db, "select * from go_sessions where token=? and expires>?", hash(c.Value), time.Now().Unix())
	}
	if s == nil {
		reader := legacyReader(p.r)
		if reader == "" {
			reader = "guest:" + rand.Text()
		}
		p.rotate(reader)
		return
	}
	p.reader = s.s("reader")
	p.session = s.s("token")
	p.csrf = s.s("csrf")
	p.data["notice"] = s["notice"]
	if strings.HasPrefix(p.reader, "user:") {
		p.uid = num(p.reader[5:])
	}
}
func (p *page) rotate(reader string) {
	token := rand.Text()
	until := time.Now().AddDate(1, 0, 0)
	if strings.HasPrefix(reader, "user:") {
		until = time.Now().Add(7 * 24 * time.Hour)
	}
	transaction(p.db, func(d database) {
		run(d, "delete from go_sessions where token=? or expires<=?", p.session, time.Now().Unix())
		p.session = hash(token)
		p.reader = reader
		p.csrf = rand.Text()
		run(d, "insert into go_sessions(token,reader,csrf,expires) values(?,?,?,?)", p.session, reader, p.csrf, until.Unix())
	})
	http.SetCookie(p.w, &http.Cookie{Name: "shuyue_go", Value: token, Path: "/", HttpOnly: true, Secure: p.r.TLS != nil, Expires: until, SameSite: http.SameSiteLaxMode})
}
func (p *page) limit(pattern string) {
	cap := 60
	switch {
	case pattern == "POST /login" || pattern == "POST /register":
		cap = 8
	case pattern == "GET /suggest":
		cap = 90
	case strings.HasPrefix(pattern, "GET /remote"):
		cap = 30
	case pattern == "POST /import" || pattern == "POST /books/{id}/cache":
		cap = 5
	case !p.post():
		return
	}
	require(p.collector.allow(fmt.Sprint(strings.Fields(pattern)[1], "/", p.reader), cap), 429, "操作太频繁，请稍后重试")
}
