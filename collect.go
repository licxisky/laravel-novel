package main

import (
	"errors"
	"fmt"
	"html"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tags = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>|<style\b[^>]*>.*?</style>|<[^>]+>`)
var linksRE = regexp.MustCompile(`(?is)<a\b[^>]*\bhref=["']([^"']+)["'][^>]*>\s*(.*?)\s*</a>`)
var newline = regexp.MustCompile(`(?i)<(?:br\b[^>]*|/p|/div)>`)

func plain(s string) string {
	return strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(s, "")))
}
func next(s site, address, body, label string) (string, error) {
	if label != "" {
		for _, m := range linksRE.FindAllStringSubmatch(body, -1) {
			if plain(m[2]) == label {
				return s.resolve(address, html.UnescapeString(m[1]))
			}
		}
	}
	return "", nil
}

type entry struct{ URL, Title, Volume, Tail string }

func parseLinks(s site, address, body string, link, title delimiters) ([]entry, error) {
	var out []entry
	for _, part := range strings.Split(body, link[0])[1:] {
		href, _, ok := strings.Cut(part, link[1])
		if !ok || href == "" {
			continue
		}
		tail := part[len(href):]
		text := plain(delimiters{strings.ReplaceAll(title[0], "{url}", href), title[1]}.get(tail))
		if text == "" {
			continue
		}
		u, e := s.resolve(address, html.UnescapeString(href))
		if e != nil {
			return nil, e
		}
		out = append(out, entry{u, text, "", tail})
	}
	return out, nil
}
func metadata(body string, fields map[string]delimiters) row {
	m := row{}
	for k, rule := range fields {
		raw := rule.get(body)
		val := plain(strings.ReplaceAll(raw, "</p>", "\n"))
		if val == "" {
			continue
		}
		switch k {
		case "status":
			if strings.Contains(val, "完结") || strings.Contains(val, "完本") {
				val = "完结"
			} else if strings.Contains(val, "连载") {
				val = "连载"
			} else {
				continue
			}
		case "category":
			if len([]rune(val)) >= 4 {
				val = strings.TrimSuffix(val, "小说")
			}
		case "words":
			t := strings.ReplaceAll(strings.TrimSuffix(val, "字"), ",", "")
			n, e := strconv.ParseFloat(strings.TrimSuffix(t, "万"), 64)
			if e == nil && n > 0 && n < 1e10 {
				if strings.HasSuffix(t, "万") {
					n *= 10000
				}
				m[k] = int(n + 0.5)
			}
			continue
		case "latest":
			if a := linksRE.FindStringSubmatch(raw); a != nil {
				val = plain(a[2])
			}
		case "published_at":
			for _, layout := range []string{time.DateTime, "2006-01-02 15:04", time.DateOnly} {
				if t, e := time.ParseInLocation(layout, val, time.Local); e == nil {
					m[k] = stamp(t)
					break
				}
			}
			continue
		case "title", "author", "intro", "tags", "aliases", "edition":
		default:
			continue
		}
		m[k] = val
	}
	return m
}
func upsertBook(d database, s site, address string, m row) int {
	run(d, `insert into novels(book_source_id,url,url_hash,title,author,created_at,updated_at) values(?,?,?,coalesce(?,'未命名'),coalesce(?,'佚名'),?,?) on conflict(url_hash) do nothing`, s.ID, address, hash(address), m["title"], m["author"], now(), now())
	b := found(one(d, "select id from novels where url_hash=? and book_source_id=? and owner_id is null", hash(address), s.ID))
	var sets []string
	var args []any
	for _, key := range strings.Fields("title author category intro words status latest published_at cover_url tags aliases edition checked_at next_check_at sync_error") {
		if val, ok := m[key]; ok {
			sets = append(sets, key+"=?")
			args = append(args, val)
		}
	}
	id := b.i("id")
	if len(sets) > 0 {
		run(d, "update novels set "+strings.Join(sets, ",")+",updated_at=? where id=?", append(args, now(), id)...)
	}
	reindex(d, id)
	return id
}

type batch struct {
	IDs     []int
	Next    string
	Seen    map[string]bool
	Checked string
}

func (c *collector) listing(s site, term string, channel int, address string) ([]row, string, error) {
	r := s.Rules
	var post url.Values
	enc := r.Charset
	if term != "" {
		enc = r.SearchCharset
	}
	if address == "" {
		if term != "" {
			address = strings.ReplaceAll(r.Search, "{q}", url.PathEscape(term))
			if r.SearchPost != "" {
				post = url.Values{r.SearchPost: {term}}
			}
		} else if channel >= 0 && channel < len(r.Store) {
			address = r.Store[channel].Path
		} else {
			return nil, "", errors.New("书城栏目不存在")
		}
	}
	address, e := s.resolve(s.Origin, address)
	if e != nil {
		return nil, "", e
	}
	body, e := c.fetch(s, address, enc, post)
	if e != nil {
		return nil, "", e
	}
	links, e := parseLinks(s, address, body, r.BookLink, r.BookTitle)
	if e != nil {
		return nil, "", e
	}
	if len(links) == 0 && (term == "" || strings.TrimSpace(body) == "" || restricted.MatchString(body)) {
		return nil, "", errors.New("未找到书目，请检查书源规则")
	}
	var items []row
	for _, l := range links {
		m := metadata(l.Tail, r.Listing)
		m["url"] = l.URL
		m["title"] = l.Title
		if author := plain(r.Author.get(l.Tail)); author != "" {
			m["author"] = author
		}
		if category := plain(r.Category.get(l.Tail)); category != "" {
			if len([]rune(category)) >= 4 {
				category = strings.TrimSuffix(category, "小说")
			}
			m["category"] = category
		}
		if cover := r.Cover.get(l.Tail); cover != "" {
			u, e := s.resolve(address, html.UnescapeString(cover))
			if e != nil {
				return nil, "", e
			}
			m["cover_url"] = u
		}
		items = append(items, m)
	}
	following, e := next(s, address, body, r.ListNext)
	if following == address {
		following = ""
	}
	return items, following, e
}
func batchKey(s site, term string, channel, page int) string {
	return "list:" + hash(fmt.Sprintf("%d/%s/%s/%d/%d", s.ID, s.Raw, term, channel, page))
}
func (c *collector) browse(s site, term string, channel, page int) ([]int, bool, error) {
	key := batchKey(s, term, channel, page)
	var result batch
	if c.cache(key, &result) {
		return result.IDs, result.Next != "", nil
	}
	result.Seen = map[string]bool{}
	address := ""
	if page > 1 {
		var prev batch
		if !c.cache(batchKey(s, term, channel, page-1), &prev) || prev.Next == "" {
			return nil, false, errors.New("分页已过期，请从第一页加载")
		}
		address = prev.Next
		result.Seen = prev.Seen
		result.Seen[address] = true
	}
	items, following, e := c.listing(s, term, channel, address)
	if e != nil {
		return nil, false, e
	}
	transaction(c.db, func(d database) {
		for _, m := range items {
			u := m.s("url")
			if result.Seen[u] {
				continue
			}
			result.Seen[u] = true
			result.IDs = append(result.IDs, upsertBook(d, s, u, m))
		}
	})
	if !result.Seen[following] && page < 100 && len(result.IDs) > 0 {
		result.Next = following
	}
	result.Checked = now()[:16]
	ttl := 10 * time.Minute
	if term != "" {
		ttl = 5 * time.Minute
	}
	c.put(key, result, ttl)
	return result.IDs, result.Next != "", nil
}
func (c *collector) directory(s site, address string, raw []byte) (row, []entry, error) {
	r := s.Rules
	seen := map[string]bool{}
	pages := map[string]bool{}
	var entries []entry
	var info row
	volume := ""
	for address != "" {
		if pages[address] || len(pages) >= 40 || raw != nil && len(pages) > 0 {
			return nil, nil, errors.New("目录分页异常，保留原目录")
		}
		pages[address] = true
		var body string
		var e error
		if raw != nil {
			body = decode(raw, r.Charset)
		} else {
			body, e = c.fetch(s, address, r.Charset, nil)
			if e != nil {
				return nil, nil, e
			}
		}
		if info == nil {
			info = metadata(body, r.Details)
			if info["title"] == nil {
				info["fallback"] = plain(delimiters{"<title>", "</title>"}.get(body))
			}
		}
		area := body
		if len(r.ChapterScope) > 0 {
			area = r.ChapterScope.get(body)
		}
		sections := []string{area}
		if len(r.VolumeTitle) == 2 {
			sections = strings.Split(area, r.VolumeTitle[0])
		}
		before := len(entries)
		for i, part := range sections {
			if i > 0 {
				volume = plain(strings.SplitN(part, r.VolumeTitle[1], 2)[0])
			}
			matches, e := parseLinks(s, address, part, r.ChapterLink, r.ChapterTitle)
			if e != nil {
				return nil, nil, e
			}
			for _, l := range matches {
				if !seen[l.URL] {
					seen[l.URL] = true
					l.Volume = volume
					l.Tail = ""
					entries = append(entries, l)
				}
			}
		}
		if len(entries) == before {
			return nil, nil, errors.New("没有找到新章节，请检查目录规则")
		}
		address, e = next(s, address, body, r.DirectoryNext)
		if e != nil {
			return nil, nil, e
		}
	}
	return info, entries, nil
}
func (c *collector) catalogue(sid int, address string, raw []byte) (id int, err error) {
	s := c.siteFromID(sid)
	address, err = s.resolve(s.Origin, address)
	if err != nil {
		return
	}
	log.Printf("开始同步目录, source=%d", sid)
	defer func() {
		if err == errScanStopped {
			log.Printf("目录同步暂停, source=%d", sid)
			return
		}
		if err != nil {
			run(c.db, "update novels set sync_error=?,next_check_at=? where url_hash=? and book_source_id=?", err.Error(), stamp(time.Now().Add(time.Hour)), hash(address), sid)
			log.Printf("同步失败, source=%d, error=%v", sid, err)
		} else {
			log.Printf("目录已同步, source=%d, book=%d", sid, id)
		}
	}()
	info, list, e := c.directory(s, address, raw)
	if e != nil {
		return 0, e
	}
	tx, e := c.db.Begin()
	check(e)
	defer tx.Rollback()
	old := one(tx, "select * from novels where url_hash=?", hash(address))
	if old == nil && info["title"] == nil && info.s("fallback") != "" {
		info["title"] = info["fallback"]
	}
	info["checked_at"] = now()
	info["sync_error"] = nil
	info["latest"] = list[len(list)-1].Title

	status := info.s("status")
	if status == "" {
		status = old.s("status")
	}
	published := info.s("published_at")
	if published == "" {
		published = old.s("published_at")
	}
	readers := one(tx, "select count(*) n from reading_records where novel_id=? and read_at>=?", old["id"], stamp(time.Now().AddDate(0, 0, -7))).i("n")
	info["next_check_at"] = stamp(time.Now().Add(nextDelay(status, published, readers)))
	id = upsertBook(tx, s, address, info)
	before := one(tx, "select max(id) last from chapters where novel_id=?", id).i("last")
	if err = syncChapters(tx, id, list); err != nil {
		return 0, err
	}
	groupBooks(tx, id)
	if one(tx, "select novel_id from scan_books where novel_id=?", id) != nil {
		changed := one(tx, "select max(id) last from chapters where novel_id=?", id).i("last") > before
		scanStats(tx, id, old["checked_at"] != nil && changed)
		if changed && !c.auto {
			run(tx, "update scan_books set needs_fill=1 where novel_id=?", id)
		}
	}
	check(tx.Commit())
	return id, nil
}
func syncChapters(d database, id int, list []entry) error {
	old := all(d, "select id,url,title,position,volume from chapters where novel_id=? order by position", id)
	byURL := map[string]row{}
	names := map[string][]row{}
	count := map[string]int{}
	links := map[string]bool{}
	for _, item := range old {
		byURL[item.s("url")] = item
		names[item.s("title")] = append(names[item.s("title")], item)
	}
	for _, l := range list {
		count[l.Title]++
		links[l.URL] = true
	}
	matched := make([]row, len(list))
	last, total := 0, 0
	for i, l := range list {
		m := byURL[l.URL]
		if m == nil && count[l.Title] == 1 && len(names[l.Title]) == 1 && !links[names[l.Title][0].s("url")] {
			m = names[l.Title][0]
		}
		if m != nil {
			if m.i("position") <= last {
				return errors.New("目录顺序冲突，保留原目录")
			}
			last = m.i("position")
			total++
			matched[i] = m
		}
	}
	if total != len(old) {
		return errors.New("新目录缺少已有章节，保留原目录")
	}
	for i := len(list) - 1; i >= 0; i-- {
		l, m := list[i], matched[i]
		if m != nil && (m.i("position") != i+1 || m["title"] != l.Title || m["url"] != l.URL || m.s("volume") != l.Volume) {
			run(d, "update chapters set position=?,title=?,url=?,volume=?,updated_at=? where id=?", i+1, l.Title, l.URL, null(l.Volume), now(), m["id"])
		}
	}
	for i, l := range list {
		if matched[i] == nil {
			run(d, "insert into chapters(novel_id,title,position,url,volume,created_at,updated_at) values(?,?,?,?,?,?,?)", id, l.Title, i+1, l.URL, null(l.Volume), now(), now())
		}
	}
	return nil
}
func groupBooks(d database, id int) {
	b := one(d, "select * from novels where id=? and owner_id is null and work_key is null and author!='佚名'", id)
	if b == nil {
		return
	}
	sample := func(n int) string {
		m := map[string]bool{}
		var names []string
		for _, c := range all(d, "select volume,title from chapters where novel_id=? order by position limit 3", n) {
			s := normalize(c.s("volume") + c.s("title"))
			m[s] = true
			names = append(names, s)
		}
		if len(m) < 3 {
			return ""
		}
		return strings.Join(names, "|")
	}
	s := sample(id)
	if s == "" {
		return
	}
	for _, other := range all(d, "select id,work_key from novels where search_title=? and author=? and edition is ? and book_source_id<>? and owner_id is null order by work_key is null,id", b["search_title"], b["author"], b["edition"], b["book_source_id"]) {
		if sample(other.i("id")) == s {
			key := other.s("work_key")
			if key == "" {
				key = hash(fmt.Sprintf("pair:%d:%d", id, other.i("id")))
			}
			run(d, "update novels set work_key=? where id in (?,?)", key, id, other["id"])
			break
		}
	}
}

var restricted = regexp.MustCompile("访问受限|请先登录|登录后阅读|购买本章|付费阅读|人机验证|验证码")

func (c *collector) pages(s site, ch row) (string, error) {
	r := s.Rules
	address := ch.s("url")
	var parts []string
	seen := map[string]bool{}
	for i := 1; address != ""; i++ {
		body, e := c.fetch(s, address, r.Charset, nil)
		if e != nil {
			return "", e
		}
		if i == 1 && len(r.ContentTitle) > 0 && !strings.HasPrefix(normalize(plain(r.ContentTitle.get(body))), normalize(ch.s("title"))) {
			return "", errors.New("正文与目录标题不符")
		}
		text := plain(newline.ReplaceAllString(r.Content.get(body), "\n"))
		if restricted.MatchString(text) {
			return "", upstream(403)
		}
		if text == "" || seen[text] || strings.Contains(text, "��") || strings.HasPrefix(text, "404") {
			return "", errors.New("章节为空、重复或乱码，保留旧缓存")
		}
		seen[text] = true
		parts = append(parts, text)
		address, e = next(s, address, body, r.NextPage.Label)
		if e != nil {
			return "", e
		}
		if address != "" && (i >= 20 || address != ch.s("url")+strings.ReplaceAll(r.NextPage.Suffix, "{page}", str(i+1))) {
			return "", errors.New("分页跨章或不连续，保留原缓存")
		}
	}
	text := strings.TrimSpace(strings.TrimPrefix(strings.Join(parts, "\n"), ch.s("title")+"\n"))
	if text == "" {
		return "", errors.New("没有正文")
	}
	return text, nil
}
func (c *collector) content(id int, refresh bool) (string, error) {
	lock := &c.locks[id%len(c.locks)]
	lock.Lock()
	defer lock.Unlock()
	ch := found(one(c.db, "select c.*,n.book_source_id,n.work_key from chapters c join novels n on n.id=c.novel_id where c.id=?", id))
	if ch["content"] != nil && !refresh {
		return ch.s("content"), nil
	}
	m := found(one(c.db, "select * from book_sources where id=?", ch["book_source_id"]))
	if m["rules"] == nil {
		return ch.s("content"), nil
	}
	text, e := c.pages(c.site(m), ch)
	var repaired any
	if e != nil && !refresh && ch.s("work_key") != "" && (temporary(e) || e == upstream(404)) {
		for _, other := range all(c.db, `select n.id,s.name,s.id sid from novels n join book_sources s on n.book_source_id=s.id where n.owner_id is null and n.id<>? and n.work_key=? and s.enabled=1 limit 3`, ch["novel_id"], ch["work_key"]) {
			nextID := matchChapter(c.db, ch, other.i("id"))
			if nextID == 0 {
				continue
			}
			item := one(c.db, "select * from chapters where id=?", nextID)
			if item["content"] != nil {
				text = item.s("content")
				e = nil
			} else {
				if c.auto && one(c.db, "select source_id from scan_plans where source_id=? and enabled=1 and download!='none'", other["sid"]) == nil {
					continue
				}
				alternative, err := c.pages(c.siteFromID(other.i("sid")), item)
				if err == errScanStopped {
					continue
				}
				text, e = alternative, err
				if blocked(e) {
					break
				}
			}
			if e == nil {
				repaired = other["name"]
				break
			}
		}
	}
	if e == errScanStopped {
		return "", e
	}
	if e != nil {
		run(c.db, "update chapters set fetch_error=? where id=?", e.Error(), id)
		return "", e
	}
	run(c.db, "update chapters set content=?,fetch_error=null,repaired_from=?,updated_at=? where id=? and url=?", text, repaired, now(), id, ch["url"])
	return text, nil
}
