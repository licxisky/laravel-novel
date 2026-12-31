package main

import (
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"
)

func (p *page) chapter() (row, row) {
	c := found(one(p.db, "select * from chapters where id=?", p.id("chapter")))
	return c, p.book(c.i("novel_id"))
}
func (p *page) read() {
	c, b := p.chapter()
	id := c.i("id")
	n := b.i("id")
	pos := c.i("position")
	progress := num(p.form("progress"))
	require(progress >= 0 && progress <= 10000, 422, "进度错误")
	if p.post() {
		switch {
		case strings.HasSuffix(p.r.URL.Path, "/progress"):
			run(p.db, "update reading_records set progress=? where reader=? and chapter_id=?", progress, p.reader, id)
		case strings.HasPrefix(p.r.URL.Path, "/marks/"):
			run(p.db, "insert into bookmarks(reader,chapter_id,progress,note,created_at) values(?,?,?,?,?)", p.reader, id, progress, p.form("note"), now())
			p.goTo("/personal", "已保存书签")
			return
		case strings.HasPrefix(p.r.URL.Path, "/pulse/"):
			require(b.i("chapter_id") == id, 404, "请先阅读本章")
			if p.collector.once("pulse:"+p.reader, 25*time.Second) {
				run(p.db, "insert into reading_days(reader,day,seconds) values(?,?,30) on conflict(reader,day) do update set seconds=seconds+30", p.reader, now()[:10])
			}
		case strings.HasSuffix(p.r.URL.Path, "/refresh"):
			_, e := p.collector.content(id, true)
			if e != nil {
				p.goTo("", e.Error())
			} else {
				p.goTo("", "章节已刷新")
			}
			return
		default:
			if b.s("rules") != "" && b.i("enabled") == 1 && p.collector.siteFromID(b.i("book_source_id")).preload() && !pending(p.db, n) && one(p.db, "select id from chapters where novel_id=? and position between ? and ? and content is null limit 1", n, pos+1, pos+5) != nil {
				p.enqueue(n, "pre:"+str(pos))
			}
		}
		p.w.WriteHeader(204)
		return
	}
	text, e := p.collector.content(id, false)
	if e != nil {
		p.goTo("/books/"+str(n), e.Error())
		return
	}
	if b.i("chapter_id") == id {
		progress = b.i("progress")
	} else {
		progress = 0
	}
	if mark := one(p.db, "select progress from bookmarks where id=? and chapter_id=? and reader=?", num(p.form("mark")), id, p.reader); mark != nil {
		progress = mark.i("progress")
	}
	run(p.db, `insert into reading_records(reader,novel_id,chapter_id,progress,read_at,seen_at) values(?,?,?,?,?,?) on conflict(reader,novel_id) do update set chapter_id=excluded.chapter_id,progress=excluded.progress,read_at=excluded.read_at,seen_at=excluded.seen_at`, p.reader, n, id, progress, now(), now())
	v := p.data
	b["chapter_id"] = id
	v["b"] = b
	v["c"] = c
	v["progress"] = progress
	v["startPage"] = (pos-1)/72 + 1
	v["prev"] = one(p.db, "select id from chapters where novel_id=? and position=?", n, pos-1)
	v["next"] = one(p.db, "select id from chapters where novel_id=? and position=?", n, pos+1)
	v["paras"] = regexp.MustCompile("[\r\n]+").Split(text, -1)
	if b["rules"] != nil && b.i("enabled") == 1 {
		v["preload"] = p.collector.siteFromID(b.i("book_source_id")).preload()
	}
	c["repaired_from"] = one(p.db, "select repaired_from from chapters where id=?", id)["repaired_from"]
	p.extras(b, id)
	p.render("read", b.s("title")+" · "+c.s("title"))
}
func (p *page) download() {
	b := p.book(p.id("id"))
	id := p.id("chapter")
	name := b.s("title")
	var ids rows
	if id > 0 {
		c := found(one(p.db, "select id,title from chapters where id=? and novel_id=?", id, b["id"]))
		ids = rows{c}
		name += "-" + c.s("title")
	} else {
		if b.i("missing") > 0 {
			p.goTo("/books/"+b.s("id"), "请先缓存全本")
			return
		}
		ids = all(p.db, "select id,title from chapters where novel_id=? order by position", b["id"])
	}
	require(len(ids) > 0, 404, "无章节")
	var out strings.Builder
	fmt.Fprintf(&out, "\ufeff%s\n%s\n\n", b.s("title"), b.s("author"))
	for _, c := range ids {
		t, e := p.collector.content(c.i("id"), false)
		if e != nil {
			p.goTo("", e.Error())
			return
		}
		fmt.Fprintf(&out, "%s\n\n%s\n\n", c.s("title"), t)
	}
	p.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	p.w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name)+".txt")
	fmt.Fprint(p.w, out.String())
}
func matchChapter(d database, c row, target int) int {
	var pair []row
	for _, id := range []int{c.i("novel_id"), target} {
		var match row
		for _, it := range all(d, "select id,position,title from chapters where novel_id=? and volume is ?", id, c["volume"]) {
			if normalize(it.s("title")) == normalize(c.s("title")) {
				if match != nil {
					return 0
				}
				match = it
			}
		}
		if match == nil {
			return 0
		}
		pair = append(pair, match)
	}
	ok := false
	for _, off := range []int{-1, 1} {
		a := one(d, "select title from chapters where novel_id=? and position=?", c["novel_id"], pair[0].i("position")+off)
		b := one(d, "select title from chapters where novel_id=? and position=?", target, pair[1].i("position")+off)
		if a != nil && b != nil {
			if normalize(a.s("title")) != normalize(b.s("title")) {
				return 0
			}
			ok = true
		}
	}
	if !ok {
		return 0
	}
	return pair[1].i("id")
}
func (p *page) switchSource() {
	c, b := p.chapter()
	target := p.book(p.id("target"))
	require(target.i("enabled") == 1 && target.s("work_key") != "" && b["work_key"] == target["work_key"] && target["owner_id"] == nil && b["owner_id"] == nil && target["id"] != b["id"], 404, "无对应书源")
	next := matchChapter(p.db, c, target.i("id"))
	if next == 0 {
		p.goTo("/books/"+target.s("id"), "未能可靠对应章节，请手动选择。原进度已保留")
		return
	}
	if b["chapter_id"] == c["id"] {
		run(p.db, `insert into reading_records(reader,novel_id,chapter_id,progress,read_at) values(?,?,?,?,?) on conflict(reader,novel_id) do update set chapter_id=excluded.chapter_id,progress=excluded.progress,read_at=excluded.read_at`, p.reader, target["id"], next, b["progress"], now())
	}
	log.Printf("换源续读, from=%d, to=%d", c.i("id"), next)
	p.goTo(readURL(next), "已切换书源")
}
