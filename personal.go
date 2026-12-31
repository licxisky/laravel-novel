package main

import (
	"encoding/json"
	"io"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"
)

func (p *page) upload(field string, limit int64) ([]byte, string) {
	f, h, e := p.r.FormFile(field)
	require(e == nil, 422, "请选择文件")
	defer f.Close()
	require(h.Size <= limit, 422, "文件过大")
	buf, e := io.ReadAll(io.LimitReader(f, limit+1))
	require(e == nil && len(buf) > 0 && int64(len(buf)) <= limit, 422, "文件无效")
	return buf, h.Filename
}
func (p *page) history() {
	v := p.data
	q := p.params()
	path := p.r.URL.Path
	switch path {
	case "/history/export":
		r := all(p.db, `select n.url book,n.title,c.url chapter,c.position,r.progress from reading_records r join chapters c on c.id=r.chapter_id join novels n on n.id=r.novel_id where r.reader=? and r.read_at is not null and (n.owner_id is null or n.owner_id=?)`, p.reader, p.uid)
		p.w.Header().Set("Content-Disposition", "attachment; filename=shuyue-"+now()[:10]+".json")
		p.json(r)
		return
	case "/history/import":
		buf, _ := p.upload("history", 2<<20)
		var data []struct {
			Book, Chapter      string
			Progress, Position int
		}
		if json.Unmarshal(buf, &data) != nil {
			data = nil
			for _, m := range regexp.MustCompile(`TIME: .* NOVELURL: (.*?) NOVELNAME: .* NOVELAUTHOR: .* CHAPTERID: (\d+) CHAPTERNAME:`).FindAllStringSubmatch(string(buf), 1000) {
				data = append(data, struct {
					Book, Chapter      string
					Progress, Position int
				}{m[1], "", 0, num(m[2]) + 1})
			}
		}
		count := 0
		transaction(p.db, func(d database) {
			for _, it := range data[:min(len(data), 1000)] {
				c := one(d, `select c.id,c.novel_id from chapters c join novels n on n.id=c.novel_id where n.url_hash=? and (n.owner_id is null or n.owner_id=?) and (c.url=? or (?='' and c.position=?))`, hash(it.Book), p.uid, it.Chapter, it.Chapter, it.Position)
				if c != nil {
					run(d, `insert into reading_records(reader,novel_id,chapter_id,progress,read_at) values(?,?,?,?,?) on conflict(reader,novel_id) do update set chapter_id=excluded.chapter_id,progress=excluded.progress,read_at=excluded.read_at`, p.reader, c["novel_id"], c["id"], min(10000, max(0, it.Progress)), now())
					count++
				}
			}
		})
		log.Printf("历史导入结束, count=%d", count)
		p.goTo("/history", "已导入 "+str(count)+" 条记录")
		return
	case "/history/search":
		v["searches"] = all(p.db, "select h.*,s.name source from search_histories h left join book_sources s on s.id=h.book_source_id where h.reader=? order by h.searched_at desc,h.id desc", p.reader)
		p.render("searches", "搜索历史")
		return
	}
	if p.post() {
		if strings.HasPrefix(path, "/search/") {
			run(p.db, "delete from search_histories where id=? and reader=?", p.id("id"), p.reader)
		} else {
			run(p.db, "update reading_records set chapter_id=null,read_at=null,progress=0 where reader=? and novel_id=?", p.reader, p.id("id"))
		}
		p.goTo("", "已移除记录")
		return
	}
	history := path == "/history"
	v["history"] = history
	title := "我的书架"
	filter := "r.shelved_at is not null"
	order := "r.shelved_at"
	args := []any{p.reader, p.uid}
	if history {
		filter = "r.read_at is not null"
		order = "r.read_at"
		title = "阅读历史"
	} else {
		v["folders"] = all(p.db, "select distinct folder from reading_records where reader=? and shelved_at is not null and folder is not null", p.reader)
		if q.s("folder") != "" {
			filter += " and r.folder=?"
			args = append(args, q["folder"])
		}
		if q.i("following") == 1 {
			filter += " and r.following=1"
		}
		if q.s("sort") == "read" {
			order = "r.read_at"
		} else if q.s("sort") == "latest" {
			order = "n.published_at"
		}
	}
	base := ` from reading_records r join novels n on n.id=r.novel_id left join chapters c on c.id=r.chapter_id where r.reader=? and (n.owner_id is null or n.owner_id=?) and ` + filter
	off := p.paginate(one(p.db, "select count(*) n"+base, args...).i("n"), 24)
	v["records"] = all(p.db, `select n.*,r.folder,r.following,r.read_at,r.chapter_id,c.title chapter,c.position,(select count(*) from chapters where novel_id=n.id and position>coalesce(c.position,0)) unread `+base+" order by "+order+" desc,r.id desc limit 24 offset ?", append(args, off)...)
	p.render("shelf", title)
}
func (p *page) personal() {
	if p.r.URL.Path == "/import" {
		p.member()
		buf, name := p.upload("book", 10<<20)
		log.Printf("开始私人导入, user=%d, bytes=%d", p.uid, len(buf))
		id := p.importBook(buf, name)
		log.Printf("私人导入完成, user=%d, book=%d", p.uid, id)
		p.goTo("/books/"+str(id), "已导入私人藏书")
		return
	}
	if p.post() {
		run(p.db, "delete from bookmarks where id=? and reader=?", p.id("id"), p.reader)
		p.goTo("/personal", "已移除书签")
		return
	}
	v := p.data
	off := p.paginate(one(p.db, "select count(*) n from bookmarks where reader=?", p.reader).i("n"), 12)
	v["marks"] = all(p.db, `select m.*,c.title,n.title book,round(m.progress/100.0) percent from bookmarks m join chapters c on c.id=m.chapter_id join novels n on n.id=c.novel_id where reader=? and (owner_id is null or owner_id=?) order by m.id desc limit 12 offset ?`, p.reader, p.uid, off)
	v["count"] = one(p.db, "select count(*) n from reading_records where reader=? and read_at is not null", p.reader)["n"]
	days := rows{}
	total, active := 0, 0
	for i := 29; i >= 0; i-- {
		day := stamp(time.Now().AddDate(0, 0, -i))[:10]
		s := one(p.db, "select seconds from reading_days where reader=? and day=?", p.reader, day).i("seconds")
		if s > 0 {
			active++
			total += s
		}
		days = append(days, row{"date": day, "seconds": s})
	}
	v["days"] = days
	v["active"] = active
	v["minutes"] = float64(total) / 60
	recent := all(p.db, "select n.author,n.category,n.tags,n.work_key from novels n join reading_records r on r.novel_id=n.id where r.reader=? and r.read_at is not null order by read_at desc limit 20", p.reader)
	books := all(p.db, bookFields+" and s.enabled=1 and r.read_at is null order by n.id desc limit 300", p.reader, p.uid)
	seen := map[string]bool{}
	for _, b := range recent {
		seen[b.s("work_key")] = true
	}
	var result rows
	for _, b := range books {
		if key := b.s("work_key"); key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		score := 0
		for _, r := range recent {
			if r["author"] == b["author"] && b["author"] != "佚名" {
				score += 4
			}
			if r["category"] == b["category"] {
				score++
			}
			for _, tag := range strings.FieldsFunc(b.s("tags"), func(r rune) bool { return strings.ContainsRune("，、, ", r) }) {
				if strings.Contains(r.s("tags"), tag) {
					score += 2
				}
			}
		}
		b["score"] = score
		result = append(result, b)
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].i("score") > result[j].i("score") })
	v["books"] = result[:min(len(result), 6)]
	p.render("personal", "我的阅读")
}
