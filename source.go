package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/temoto/robotstxt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

type delimiters []string

func (d delimiters) get(s string) string {
	if len(d) != 2 || d[0] == "" || d[1] == "" {
		return ""
	}
	_, rest, ok := strings.Cut(s, d[0])
	if !ok {
		return ""
	}
	v, _, ok := strings.Cut(rest, d[1])
	if !ok {
		return ""
	}
	return v
}

type rules struct {
	Search, Charset                  string
	SearchCharset                    string `json:"search_charset"`
	SearchPost                       string `json:"search_post"`
	Store                            []struct{ Name, Path string }
	BookLink                         delimiters `json:"book_link"`
	BookTitle                        delimiters `json:"book_title"`
	Author, Category, Cover, Content delimiters
	ChapterLink                      delimiters `json:"chapter_link"`
	ChapterTitle                     delimiters `json:"chapter_title"`
	ChapterScope                     delimiters `json:"chapter_scope"`
	ContentTitle                     delimiters `json:"content_title"`
	VolumeTitle                      delimiters `json:"volume_title"`
	Listing, Details                 map[string]delimiters
	ListNext                         string                         `json:"list_next"`
	DirectoryNext                    string                         `json:"directory_next"`
	NextPage                         struct{ Label, Suffix string } `json:"next_page"`
	Interval                         int                            `json:"interval_ms"`
	Preload                          *bool
}
type site struct {
	ID                int
	Name, Origin, Raw string
	Rules             rules
	Enabled           bool
}

func (s site) preload() bool { return s.Rules.Preload == nil || *s.Rules.Preload }
func (s site) resolve(base, href string) (string, error) {
	b, e := url.Parse(base)
	if e != nil {
		return "", errors.New("书源地址错误")
	}
	u, e := b.Parse(strings.TrimSpace(href))
	if e != nil || u.User != nil || u.Scheme+"://"+u.Host != s.Origin || strings.Contains(href, "\\") {
		return "", errors.New("链接超出登记书源范围")
	}
	u.Fragment = ""
	return u.String(), nil
}
func parseSite(m row) (site, error) {
	s := site{ID: m.i("id"), Name: m.s("name"), Origin: m.s("origin"), Raw: m.s("rules"), Enabled: m.i("enabled") == 1}
	bad := errors.New("书源规则不完整或格式不正确")
	if !regexp.MustCompile(`^https?://[a-zA-Z0-9.-]+(:[0-9]{1,5})?$`).MatchString(s.Origin) || s.Name == "" || json.Unmarshal([]byte(s.Raw), &s.Rules) != nil {
		return s, bad
	}
	r := s.Rules
	if r.Search == "" || (!strings.Contains(r.Search, "{q}") && r.SearchPost == "") || len(r.Store) > 20 || r.Interval < 0 || r.Interval > 10000 {
		return s, bad
	}
	for _, encoding := range []string{r.Charset, r.SearchCharset} {
		switch strings.ToUpper(encoding) {
		case "UTF-8", "GBK", "GB18030", "BIG-5":
		default:
			return s, bad
		}
	}
	for _, d := range []delimiters{r.BookLink, r.BookTitle, r.Author, r.Content, r.ChapterLink, r.ChapterTitle} {
		if len(d) != 2 || d[0] == "" || d[1] == "" {
			return s, bad
		}
	}
	if r.NextPage.Label != "" && !regexp.MustCompile(`^[-_?][a-zA-Z0-9_=&-]*\{page\}$`).MatchString(r.NextPage.Suffix) {
		return s, bad
	}
	for _, item := range r.Store {
		if !strings.HasPrefix(item.Path, "/") || strings.HasPrefix(item.Path, "//") || item.Name == "" {
			return s, bad
		}
	}
	if _, e := s.resolve(s.Origin, r.Search); e != nil {
		return s, e
	}
	return s, nil
}

type counter struct {
	until time.Time
	n     int
}
type collector struct {
	db     *sql.DB
	client *http.Client
	mu     sync.Mutex
	limits map[string]counter
	locks  [64]sync.Mutex
	pace   [32]sync.Mutex
	auto   bool
}

func newCollector(db *sql.DB) *collector {
	return &collector{db: db, client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, limits: map[string]counter{}}
}
func (c *collector) site(m row) site {
	s, e := parseSite(m)
	if e != nil {
		panic(problem{422, e.Error()})
	}
	return s
}
func (c *collector) siteFromID(id int) site {
	return c.site(found(one(c.db, "select * from book_sources where id=?", id)))
}
func (c *collector) tick(key string, d time.Duration, n int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := time.Now()
	v := c.limits[key]
	if v.until.Before(t) {
		v = counter{t.Add(d), 0}
	}
	v.n++
	c.limits[key] = v
	if len(c.limits) > 4096 {
		for k, v := range c.limits {
			if v.until.Before(t) {
				delete(c.limits, k)
			}
		}
	}
	return v.n <= n
}
func (c *collector) allow(key string, n int) bool          { return c.tick(key, time.Minute, n) }
func (c *collector) once(key string, d time.Duration) bool { return c.tick(key, d, 1) }
func (c *collector) cache(k string, v any) bool {
	m := one(c.db, "select value from go_cache where key=? and expires>?", k, time.Now().Unix())
	return m != nil && json.Unmarshal([]byte(m.s("value")), v) == nil
}
func (c *collector) put(k string, v any, ttl time.Duration) {
	buf, e := json.Marshal(v)
	check(e)
	run(c.db, "insert or replace into go_cache(key,value,expires) values(?,?,?)", k, buf, time.Now().Add(ttl).Unix())
}
func decode(buf []byte, enc string) string {
	switch strings.ToUpper(enc) {
	case "GBK", "GB18030":
		buf, _ = simplifiedchinese.GB18030.NewDecoder().Bytes(buf)
	case "BIG-5":
		buf, _ = traditionalchinese.Big5.NewDecoder().Bytes(buf)
	}
	return string(buf)
}

type savedPage struct {
	ETag, Modified string
	Body           []byte
}
type upstream int

func (e upstream) Error() string { return fmt.Sprintf("书源暂时不可用（%d）", int(e)) }
func temporary(e error) bool {
	switch e {
	case upstream(408), upstream(500), upstream(502), upstream(503), upstream(504):
		return true
	}
	return false
}
func blocked(e error) bool {
	switch e {
	case upstream(401), upstream(402), upstream(403), upstream(429):
		return true
	}
	return false
}
func (c *collector) fetch(s site, address, encoding string, post url.Values) (body string, err error) {
	address, err = s.resolve(s.Origin, address)
	if err != nil {
		return "", err
	}
	i := s.ID % len(c.pace)
	c.pace[i].Lock()
	defer c.pace[i].Unlock()
	status := one(c.db, "select enabled,blocked_until,streak from book_sources where id=?", s.ID)
	if !s.Enabled || status.i("enabled") == 0 {
		return "", errors.New("书源已停用")
	}
	if status.s("blocked_until") > now() {
		return "", errors.New("书源暂停至 " + status.s("blocked_until"))
	}
	start := time.Now()
	pause := 0
	log.Printf("访问书源, source=%d", s.ID)
	defer func() {
		if err == errScanStopped {
			log.Printf("跳过书源请求, source=%d, reason=%v", s.ID, err)
			return
		}
		ms := time.Since(start).Milliseconds()
		if err == nil {
			run(c.db, "update book_sources set successes=successes+1,streak=0,last_check=?,last_error=null,latency=? where id=?", now(), ms, s.ID)
			log.Printf("书源返回, source=%d, bytes=%d, ms=%d", s.ID, len(body), ms)
		} else {
			var until any
			if status.i("streak") >= 2 || blocked(err) {
				until = stamp(time.Now().Add(time.Duration(max(pause, 600)) * time.Second))
			}
			run(c.db, "update book_sources set failures=failures+1,streak=streak+1,last_check=?,last_error=?,blocked_until=? where id=?", now(), err.Error(), until, s.ID)
			log.Printf("书源访问失败, source=%d, error=%v", s.ID, err)
		}
	}()
	const agent = "ShuyueReader"
	key := "robots:" + s.Origin
	var policy string
	if !c.cache(key, &policy) {
		if err = c.reserve(s.ID, max(500*time.Millisecond, time.Duration(s.Rules.Interval)*time.Millisecond)); err != nil {
			return "", err
		}
		req, e := http.NewRequest("GET", s.Origin+"/robots.txt", nil)
		if e != nil {
			return "", e
		}
		req.Header.Set("User-Agent", agent)
		resp, e := c.client.Do(req)
		if e != nil {
			return "", upstream(408)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			buf, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if e != nil {
				return "", e
			}
			policy = string(buf)
		} else if resp.StatusCode != 404 {
			return "", upstream(resp.StatusCode)
		}
		c.put(key, policy, 6*time.Hour)
	}
	robots, e := robotstxt.FromString(policy)
	if e != nil {
		return "", errors.New("无法解析网站访问规则")
	}
	group := robots.FindGroup(agent)
	if !group.Test(strings.TrimPrefix(address, s.Origin)) || group.CrawlDelay > 10*time.Second {
		return "", upstream(403)
	}
	interval := s.Rules.Interval
	if interval == 0 {
		interval = 1000
	}
	delay := max(group.CrawlDelay, time.Duration(max(500, interval))*time.Millisecond)
	if err = c.reserve(s.ID, delay); err != nil {
		return "", err
	}
	start = time.Now()
	method := "GET"
	var payload io.Reader
	if post != nil {
		method = "POST"
		payload = strings.NewReader(post.Encode())
	}
	req, e := http.NewRequest(method, address, payload)
	if e != nil {
		return "", e
	}
	req.Header.Set("User-Agent", agent)
	key = "conditional:" + hash(address)
	var old savedPage
	if post != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if c.cache(key, &old) {
		if old.ETag != "" {
			req.Header.Set("If-None-Match", old.ETag)
		}
		if old.Modified != "" {
			req.Header.Set("If-Modified-Since", old.Modified)
		}
	}
	res, e := c.client.Do(req)
	if e != nil {
		return "", upstream(408)
	}
	defer res.Body.Close()
	if res.StatusCode == 304 && old.Body != nil {
		return decode(old.Body, encoding), nil
	}
	if res.StatusCode/100 != 2 {
		retry := res.Header.Get("Retry-After")
		pause = num(retry)
		if at, e := http.ParseTime(retry); e == nil {
			pause = int(time.Until(at).Seconds())
		}
		pause = min(pause, 604800)
		return "", upstream(res.StatusCode)
	}
	buf, e := io.ReadAll(io.LimitReader(res.Body, 8<<20+1))
	if e != nil {
		return "", upstream(408)
	}
	if len(buf) > 8<<20 {
		return "", errors.New("页面过大")
	}
	page := savedPage{res.Header.Get("ETag"), res.Header.Get("Last-Modified"), buf}
	if post == nil && (page.ETag != "" || page.Modified != "") {
		c.put(key, page, 24*time.Hour)
	}
	return decode(buf, encoding), nil
}
