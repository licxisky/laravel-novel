package main

import (
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
)

func saveSource(d database, s site) {
	prev := one(d, "select * from book_sources where origin=?", s.Origin)
	if prev != nil && prev["rules"] != nil && (prev.s("rules") != s.Raw || prev.s("name") != s.Name) {
		run(d, "insert into rule_versions(book_source_id,name,rules,created_at) values(?,?,?,?)", prev["id"], prev["name"], prev["rules"], now())
	}
	id := sourceID(d, s.Name, s.Origin)
	run(d, "update book_sources set name=?,rules=?,enabled=?,updated_at=? where id=?", s.Name, s.Raw, s.Enabled, now(), id)
	log.Printf("已保存书源, source=%d, enabled=%v", id, s.Enabled)
}
func importRules(buf []byte) []site {
	raw := strings.TrimSpace(strings.TrimPrefix(string(buf), "\ufeff"))
	require(raw != "", 422, "书源文件为空")
	if strings.HasPrefix(raw, "{") {
		var item struct {
			Name, Origin string
			Rules        json.RawMessage
		}
		check(json.Unmarshal([]byte(raw), &item))
		s, e := parseSite(row{"name": item.Name, "origin": item.Origin, "rules": string(item.Rules), "enabled": 1})
		check(e)
		return []site{s}
	}
	pattern := regexp.MustCompile(`^HOSTNAME: | (?:HOSTURL|HOSTSEARCHURL[SE]|(?:NOVEL|NVOEL)URL[SE]|NOVELNAME[SE]|NOVELAUTHOR[SE]|CHAPTERURL[SE]|CHAPTERNAME[SE]|CHAPTERCONTENTS?[SE]?): `)
	var sources []site
	for _, line := range strings.Split(raw, "\n") {
		parts := pattern.Split(strings.TrimSpace(line), -1)
		require(len(parts) == 17, 422, "旧版书源需要 16 个字段")
		data := row{"search": parts[3] + "{q}" + parts[4], "charset": "GBK", "search_charset": "UTF-8"}
		for i, k := range []string{"book_link", "book_title", "author", "chapter_link", "chapter_title", "content"} {
			data[k] = parts[5+2*i : 7+2*i]
		}
		b, e := json.Marshal(data)
		check(e)
		s, e := parseSite(row{"name": parts[1], "origin": strings.TrimSuffix(parts[2], "/"), "rules": string(b), "enabled": 1})
		check(e)
		sources = append(sources, s)
	}
	return sources
}
func (c *collector) preview(s site, term string) (string, error) {
	items, _, e := c.listing(s, term, 0, "")
	if e != nil {
		return "", e
	}
	if len(items) == 0 {
		return "", fmt.Errorf("搜索无结果")
	}
	msg := fmt.Sprintf("搜索 %d 本", len(items))
	if len(s.Rules.Store) > 0 {
		books, _, err := c.listing(s, "", 0, "")
		if err != nil {
			return "", err
		}
		msg += fmt.Sprintf(" · 栏目 %d 本", len(books))
	}
	info, list, err := c.directory(s, items[0].s("url"), nil)
	if err != nil {
		return "", err
	}
	text, err := c.pages(s, row{"title": list[0].Title, "url": list[0].URL})
	if err != nil {
		return "", err
	}
	for k, v := range map[string]string{"intro": "简介", "words": "字数", "published_at": "更新时间", "status": "状态"} {
		if info[k] == nil && items[0][k] == nil {
			msg += " · 缺" + v
		}
	}
	return fmt.Sprintf("%s · %s 共 %d 章，从 %s 到 %s · 首章 %d 字", msg, items[0]["title"], len(list), list[0].Title, list[len(list)-1].Title, len([]rune(text))), nil
}
func (p *page) sources() {
	path := p.r.URL.Path
	id := p.id("id")
	v := p.data
	c := p.collector
	if strings.HasPrefix(path, "/remote/") {
		s := c.siteFromID(id)
		require(s.Enabled, 404, "已停用")
		term := p.field("q", 80)
		ids, _, e := c.browse(s, term, 0, 1)
		if e != nil {
			p.json(row{"error": e.Error()})
			return
		}
		var state batch
		c.cache(batchKey(s, term, 0, 1), &state)
		items := rows{}
		for _, n := range ids[:min(len(ids), 12)] {
			b := p.book(n)
			items = append(items, row{"name": b.s("title") + " · " + b.s("author") + " " + b.s("edition"), "url": "/books/" + str(n)})
		}
		p.json(row{"books": items, "checked": state.Checked})
		return
	}
	if !p.post() {
		if path == "/manage/progress" {
			p.scanProgress()
			v["csrf"] = p.csrf
			p.w.Header().Set("Content-Type", "text/html; charset=utf-8")
			check(p.tpl.ExecuteTemplate(p.w, "progress", v))
			return
		}
		v["sources"] = all(p.db, `select s.*,count(n.id) books from book_sources s left join novels n on s.id=n.book_source_id and (n.owner_id is null or n.owner_id=?) where s.origin!='private' or ?!=0 group by s.id order by s.id`, p.uid, p.uid)
		if path == "/sources" {
			p.render("sources", "书源")
			return
		}
		v["versions"] = all(p.db, "select * from rule_versions order by id desc limit 15")
		v["reviews"] = all(p.db, "select * from submissions where state='pending' order by id limit 10")
		v["reports"] = all(p.db, `select f.*,c.body,l.name from feedback f left join comments c on c.id=f.comment_id left join book_lists l on l.id=f.book_list_id where resolved=0 order by f.id desc limit 50`)
		v["misses"] = all(p.db, "select * from search_misses where hits>=3 order by hits desc limit 10")
		v["short"] = all(p.db, "select c.id,c.title from chapters c join novels n on n.id=c.novel_id join book_sources s on s.id=n.book_source_id where owner_id is null and s.rules is not null and length(c.content)<80 limit 10")
		for _, src := range v["sources"].(rows) {
			if src["rules"] == nil {
				continue
			}
			plan := one(p.db, "select * from scan_plans where source_id=?", src["id"])
			src["plan"] = plan
			site, e := parseSite(src)
			if e != nil {
				src["invalid"] = true
				continue
			}
			var channels rows
			for i, ch := range site.Rules.Store {
				checked := plan == nil && i == 0
				for _, path := range strings.Split(plan.s("channels"), "\n") {
					if path == ch.Path {
						checked = true
					}
				}
				channels = append(channels, row{"name": ch.Name, "checked": checked, "id": i})
			}
			src["channels"] = channels
		}
		p.scanProgress()
		p.render("manage", "采集管理")
		return
	}
	log.Printf("管理开始, admin=%d, path=%s", p.uid, path)
	defer log.Printf("管理结束, admin=%d, path=%s", p.uid, path)
	switch {
	case strings.HasPrefix(path, "/manage/task/"):
		switch p.form("action") {
		case "pause":
			run(p.db, "update collection_tasks set state='paused' where id=? and state in ('running','queued')", id)
		case "cancel":
			transaction(p.db, func(d database) {
				run(d, "update scan_books set cancelled=1 where novel_id in (select novel_id from collection_tasks where id=? and mode='auto' and state!='done')", id)
				run(d, "update collection_tasks set state='cancelled' where id=? and state!='done'", id)
			})
		case "track":
			run(p.db, "update scan_books set cancelled=0,needs_fill=1 where novel_id in (select novel_id from collection_tasks where id=? and mode='auto')", id)
		case "resume", "retry":
			run(p.db, "update collection_tasks set state='queued',error=null,retry_at=null where id=? and state in ('paused','failed')", id)
		}
	case path == "/manage/collect":
		s := c.siteFromID(num(p.form("source")))
		require(s.Enabled, 422, "书源已停用")
		var ids []int
		var e error
		if p.form("mode") == "urls" {
			links := strings.Fields(p.field("input", 6000))
			links = links[:min(len(links), 10)]
			transaction(p.db, func(d database) {
				for _, link := range links {
					address, err := s.resolve(s.Origin, link)
					require(err == nil, 422, "只允许登记网站内的地址")
					ids = append(ids, upsertBook(d, s, address, row{}))
				}
			})
		} else {
			term := ""
			if p.form("mode") == "search" {
				term = p.field("input", 80)
			}
			ids, _, e = c.browse(s, term, num(p.form("channel")), 1)
			if e != nil {
				p.goTo("", e.Error())
				return
			}
		}
		for _, n := range ids[:min(len(ids), 10)] {
			p.enqueue(n, "catalogue")
		}
	case strings.HasPrefix(path, "/manage/restore/"):
		old := found(one(p.db, "select * from rule_versions where id=?", id))
		m := found(one(p.db, "select * from book_sources where id=?", old["book_source_id"]))
		m["rules"] = old["rules"]
		m["name"] = old["name"]
		s := c.site(m)
		transaction(p.db, func(d database) { saveSource(d, s) })
	default:
		m := found(one(p.db, "select * from book_sources where id=? and rules is not null", id))
		m["rules"] = p.field("rules", 24000)
		if p.form("name") != "" {
			m["name"] = p.field("name", 64)
		}
		s := c.site(m)
		if strings.HasPrefix(path, "/manage/preview/") {
			msg, e := c.preview(s, p.field("sample", 60))
			if e != nil {
				msg = e.Error()
			}
			run(p.db, "update book_sources set preview=? where id=?", msg, id)
			p.goTo("/manage", "试读结束，样本未写入书库")
			return
		}
		s.Enabled = p.form("enabled") == "1"
		transaction(p.db, func(d database) { saveSource(d, s) })
	}
	p.goTo("", "操作已完成")
}

func (p *page) scanProgress() {
	v := p.data
	v["plans"] = all(p.db, `select s.name,s.id,s.enabled online,s.blocked_until,p.*,q.score,q.lag,
        s.last_check,s.last_error,s.successes,s.failures,s.latency,
        count(n.id) books,count(n.id)-count(n.intro) noIntro,count(n.id)-count(n.words) noWords,
        count(n.id)-count(n.status) noStatus,count(n.id)-count(n.published_at) noTime,
        case when r.day=? then r.used else 0 end used,
        sum(case when b.cancelled=0 and (b.listed=1 or exists(select 1 from reading_records rr where rr.novel_id=n.id and rr.following=1 and rr.shelved_at is not null)) then 1 else 0 end) tracked,
        (select count(*) from collection_tasks t join novels n on n.id=t.novel_id where n.book_source_id=s.id and t.state in ('queued','running')) pending
        from book_sources s join source_quality q on q.id=s.id left join scan_plans p on p.source_id=s.id
        left join source_pacing r on r.source_id=s.id
        left join novels n on n.book_source_id=s.id and n.owner_id is null left join scan_books b on b.novel_id=n.id
        where s.rules is not null group by s.id order by s.id`, now()[:10])
	v["gaps"] = all(p.db, "select n.id,n.title,b.gaps from novels n join scan_books b on n.id=b.novel_id where gaps>0 and n.owner_id is null order by gaps desc limit 20")
	off := p.paginate(one(p.db, "select count(*) n from collection_tasks").i("n"), 15)
	v["tasks"] = all(p.db, "select t.*,n.title,b.cancelled,s.name source from collection_tasks t join novels n on n.id=t.novel_id join book_sources s on s.id=n.book_source_id left join scan_books b on b.novel_id=n.id where n.owner_id is null order by t.state='running' desc,t.id desc limit 15 offset ?", off)
}
