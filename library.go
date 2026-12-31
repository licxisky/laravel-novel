package main

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const bookFields = `select n.*,s.name source,s.enabled,s.rules,r.shelved_at,r.chapter_id,r.progress,
 (select count(*) from chapters where novel_id=n.id) chapters,
 (select count(*) from chapters where novel_id=n.id and content is null) missing,
 coalesce(r.chapter_id,(select id from chapters where novel_id=n.id order by position limit 1)) start
 from novels n join book_sources s on s.id=n.book_source_id
 left join reading_records r on r.reader=? and r.novel_id=n.id
 where (n.owner_id is null or n.owner_id=?) `

func (p *page) book(id int) row {
	return found(one(p.db, bookFields+" and n.id=?", p.reader, p.uid, id))
}
func (p *page) params() row {
	q := row{}
	for _, k := range strings.Fields("q source category channel status days words tag sort scope folder following remote find reverse") {
		if v := p.form(k); v != "" {
			require(utf8.RuneCountInString(v) <= 80, 422, "查询过长")
			q[k] = v
		}
	}
	p.data["q"] = q
	return q
}
func (p *page) home() {
	v := p.data
	q := p.params()
	term := q.s("q")
	suggest := p.r.URL.Path == "/suggest"
	v["sources"] = all(p.db, "select id,name,rules from book_sources where enabled=1 and (origin!='private' or ?!=0)", p.uid)
	sid := q.i("source")
	if q.s("scope") == "all" {
		sid = 0
		delete(q, "source")
	}
	source := one(p.db, "select * from book_sources where enabled=1 and id=?", sid)
	v["source"] = source
	keyword := term
	if sid == 0 && q.s("scope") == "" || sid == 0 && q.s("scope") == "local" {
		keyword = interpret(term, q)
	}
	where := " and s.enabled=1"
	args := []any{p.reader, p.uid}
	if sid > 0 {
		where += " and n.book_source_id=?"
		args = append(args, sid)
	}
	if term != "" && !suggest {
		run(p.db, `insert into search_histories(reader,term,book_source_id,searched_at) select ?,?,?,? where not exists(select 1 from search_histories where reader=? and term=? and book_source_id is ?)`, p.reader, term, null(source.i("id")), now(), p.reader, term, null(source.i("id")))
		run(p.db, "update search_histories set searched_at=? where reader=? and term=? and book_source_id is ?", now(), p.reader, term, null(source.i("id")))
	}
	v["categories"] = all(p.db, "select distinct category from novels where (owner_id is null or owner_id=?) and book_source_id in (select id from book_sources where enabled=1) order by id", p.uid)
	for _, k := range []string{"category", "status", "words", "days", "tag"} {
		if q[k] == nil {
			continue
		}
		switch k {
		case "words":
			where += " and n.words>=?"
			args = append(args, q.i(k))
		case "days":
			where += " and n.published_at>=?"
			args = append(args, stamp(time.Now().AddDate(0, 0, -min(365, max(1, q.i(k))))))
		case "tag":
			where += " and instr(n.tags,?)>0"
			args = append(args, q.s(k))
		default:
			where += " and n." + k + "=?"
			args = append(args, q.s(k))
		}
	}
	if term != "" && (q.s("scope") == "chapter" || q.s("scope") == "content") && !suggest {
		field := "title"
		if q.s("scope") == "content" {
			field = "content"
		}
		base := " from chapters c join novels n on n.id=c.novel_id join book_sources s on n.book_source_id=s.id where (? is not null) and (n.owner_id is null or n.owner_id=?) " + where + " and instr(c." + field + ",?)>0"
		args = append(args, term)
		off := p.paginate(one(p.db, "select count(*) n"+base, args...).i("n"), 20)
		v["chapterSearch"] = true
		v["hits"] = all(p.db, "select c.id,c.title,n.title book"+base+" order by n.id,c.position limit 20 offset ?", append(args, off)...)
		p.render("home", "章节搜索")
		return
	}
	var online []int
	listing := false
	if !suggest && source.s("rules") != "" {
		src := p.collector.site(source)
		v["channels"] = src.Rules.Store
		if term != "" || len(src.Rules.Store) > 0 {
			remote := max(1, q.i("remote"))
			v["remote"] = remote
			require(remote <= 100, 422, "页码过大")
			if term == "" {
				require(q.i("channel") >= 0 && q.i("channel") < len(src.Rules.Store), 404, "栏目不存在")
			}
			var e error
			var more bool
			online, more, e = p.collector.browse(src, term, q.i("channel"), remote)
			if e != nil {
				v["warning"] = e.Error() + "。以下为已收录书籍，顺序不代表当前榜单。"
			} else {
				listing = term == "" || remote > 1
				if term != "" && len(online) == 0 {
					v["warning"] = "原站没有匹配结果，以下为本地匹配。"
				}
				if more {
					v["nextBatch"] = remote + 1
				}
				if remote > 1 {
					v["prevBatch"] = remote - 1
				}
			}
		}
	}
	normalized := normalize(keyword)
	tokens := strings.Fields(keyword)
	if listing || keyword != "" {
		var parts []string
		if len(online) > 0 {
			var ids []string
			for _, id := range online {
				ids = append(ids, str(id))
			}
			parts = append(parts, "n.id in ("+strings.Join(ids, ",")+")")
		}
		if !listing && normalized != "" {
			parts = append(parts, "instr(n.search_terms,?)>0", "instr(n.intro,?)>0")
			args = append(args, normalized, normalized)
			if len(tokens) > 1 {
				var words []string
				for _, token := range tokens {
					if x := normalize(token); x != "" {
						words = append(words, "instr(n.search_terms,?)>0")
						args = append(args, x)
					}
				}
				if len(words) > 0 {
					parts = append(parts, "("+strings.Join(words, " and ")+")")
				}
			}
		}
		where += " and (0 or " + strings.Join(append(parts, "0"), " or ") + ")"
	}
	// 先在数据库按作品去重，只查询当前页需要的书目，不读取正文或规则。
	tables := " from novels n join book_sources s on s.id=n.book_source_id "
	scope := " where (n.owner_id is null or n.owner_id=?)" + where
	args = args[1:]
	chosen := "select n.id" + tables + scope
	if sid == 0 {
		chosen = "select id from (select n.id,row_number() over (partition by coalesce(n.work_key,n.id) order by q.score desc,n.id) as choice" + tables + "join source_quality q on q.id=s.id" + scope + ") where choice=1"
	}
	base := " from novels n join book_sources s on n.book_source_id=s.id where n.id in (" + chosen + ")"
	total := 0
	if !suggest {
		total = one(p.db, "select count(*) n"+base, args...).i("n")
	}
	order := map[string]string{"hot": "(select count(*) from reading_records rr where rr.novel_id=n.id and shelved_at is not null) desc,", "words": "n.words desc,", "latest": "n.published_at desc,", "new": "n.id desc,"}[q.s("sort")]
	if order == "" && normalized != "" {
		order = "case when n.search_title=? then 0 when n.aliases=? then 1 when instr(n.search_title,?)=1 then 2 when instr(n.search_title,?)>0 then 3 else 4 end,"
		args = append(args, normalized, keyword, normalized, normalized)
	}
	if listing && order == "" && len(online) > 0 {
		order = "case n.id "
		for i, id := range online {
			order += fmt.Sprintf("when %d then %d ", id, i)
		}
		order += "end,"
	}
	limit, off := 6, 0
	if !suggest {
		limit = 12
		off = p.paginate(total, limit)
	}
	books := all(p.db, "select n.id,n.title,n.author,n.cover,n.cover_url,n.category,n.status,n.words,n.published_at,n.work_key,s.name source"+base+" order by "+order+"n.id limit ? offset ?", append(args, limit, off)...)
	if suggest {
		items := rows{}
		for _, b := range books[:min(len(books), 6)] {
			items = append(items, row{"name": b.s("title") + " · " + b.s("author"), "url": "/books/" + b.s("id")})
		}
		p.json(items)
		return
	}
	if len(q) == 0 {
		v["features"] = all(p.db, bookFields+" and n.cover in (0,1,5) order by case n.cover when 5 then 0 else n.cover+1 end", p.reader, p.uid)
	}
	if total == 0 && term != "" && sid == 0 && utf8.RuneCountInString(term) <= 20 {
		run(p.db, "insert into search_misses(term,hits) values(?,1) on conflict(term) do update set hits=hits+1", term)
	}
	v["books"] = books
	p.render("home", "书城")
}
func (p *page) detail() {
	v := p.data
	q := p.params()
	id := p.id("id")
	b := p.book(id)
	partial := strings.HasSuffix(p.r.URL.Path, "/directory")
	if !partial && b.i("chapters") == 0 && b.s("rules") != "" {
		if _, e := p.collector.catalogue(b.i("book_source_id"), b.s("url"), nil); e != nil {
			v["warning"] = e.Error()
		}
		b = p.book(id)
	}
	v["b"] = b
	args := []any{id}
	where := " where novel_id=?"
	if term := q.s("find"); term != "" {
		if num(term) > 0 {
			where += " and position=?"
			args = append(args, num(term))
		} else {
			where += " and instr(title,?)>0"
			args = append(args, term)
		}
	}
	direction := "asc"
	if q.i("reverse") == 1 {
		direction = "desc"
	}
	off := p.paginate(one(p.db, "select count(*) n from chapters"+where, args...).i("n"), 72)
	v["chapters"] = all(p.db, "select id,title,position,volume from chapters"+where+" order by position "+direction+" limit 72 offset ?", append(args, off)...)
	if partial {
		p.render("directory", "目录")
		return
	}
	v["bad"] = all(p.db, "select id,title,fetch_error from chapters where novel_id=? and fetch_error is not null limit 15", id)
	v["pending"] = pending(p.db, id)
	v["related"] = all(p.db, "select id,title,author from novels where (owner_id is null or owner_id=?) and id<>? and (author=? or category=?) and book_source_id in (select id from book_sources where enabled=1) order by author=? desc limit 5", p.uid, id, b["author"], b["category"], b["author"])
	v["lists"] = all(p.db, "select * from book_lists where user_id=? and (public=0 or ? is null)", p.uid, b["owner_id"])
	p.extras(b, 0)
	p.render("book", b.s("title"))
}
func (p *page) extras(b row, chapter int) {
	if b["owner_id"] != nil {
		return
	}
	if b.s("work_key") != "" {
		p.data["others"] = all(p.db, bookFields+" and n.work_key=? and n.id<>? and s.enabled=1 and n.owner_id is null", p.reader, p.uid, b["work_key"], b["id"])
	}
	where := " from comments where hidden=0 and novel_id=? and chapter_id is ?"
	stats := one(p.db, "select count(*) n,round(avg(rating),1) avg"+where, b["id"], null(chapter))
	p.data["stats"] = stats
	pg := max(1, min(100000, num(p.form("comments"))))
	p.data["comments"] = all(p.db, "select *"+where+" order by id desc limit 10 offset ?", b["id"], null(chapter), (pg-1)*10)
	if pg > 1 {
		p.data["before"] = pg - 1
	}
	if stats.i("n") > pg*10 {
		p.data["after"] = pg + 1
	}
}
func (p *page) bookAction() {
	id := p.id("id")
	b := p.book(id)
	path := p.r.URL.Path
	switch {
	case strings.HasPrefix(path, "/private/"):
		p.member()
		require(b.i("owner_id") == p.uid, 403, "无权删除")
		run(p.db, "delete from novels where id=? and owner_id=?", id, p.uid)
		p.goTo("/personal", "已删除私人藏书")
		return
	case strings.HasSuffix(path, "/shelf"):
		run(p.db, `insert into reading_records(reader,novel_id,shelved_at,seen_at) values(?,?,?,?) on conflict(reader,novel_id) do update set shelved_at=case when shelved_at is null then excluded.shelved_at end,seen_at=excluded.seen_at`, p.reader, id, now(), now())
		if p.r.Header.Get("X-Requested-With") != "" || strings.Contains(p.r.Header.Get("Accept"), "json") {
			p.json(row{"saved": p.book(id)["shelved_at"] != nil})
			return
		}
	case strings.HasSuffix(path, "/follow"):
		run(p.db, "update reading_records set following=?,folder=? where reader=? and novel_id=? and shelved_at is not null", p.form("following") == "1", null(p.form("folder")), p.reader, id)
		p.goTo("/shelf", "书架设置已保存")
		return
	case strings.HasSuffix(path, "/metadata"):
		require(b["owner_id"] == nil, 403, "仅限公开作品")
		transaction(p.db, func(d database) {
			key := b["work_key"]
			if p.form("split") == "1" {
				key = hash(now() + str(id))
			} else if pair := num(p.form("pair")); pair > 0 {
				other := found(one(d, "select * from novels where id=? and id<>? and owner_id is null", pair, id))
				key = other["work_key"]
				if key == nil {
					key = hash(fmt.Sprint(pair, "-", id, "-", now()))
					run(d, "update novels set work_key=? where id=?", key, pair)
				}
			}
			run(d, "update novels set aliases=?,tags=?,edition=?,work_key=? where id=?", null(p.form("aliases")), null(p.form("tags")), null(p.form("edition")), key, id)
			reindex(d, id)
		})
	case strings.HasSuffix(path, "/refresh"):
		require(b.s("rules") != "", 404, "无外部书源")
		if _, e := p.collector.catalogue(b.i("book_source_id"), b.s("url"), nil); e != nil {
			p.goTo("", e.Error())
			return
		}
	default:
		if !p.post() {
			p.json(row{"pending": pending(p.db, id), "remaining": b["missing"]})
			return
		}
		require(b.i("enabled") == 1 && b["rules"] != nil, 404, "来源不可用")
		mode := "all"
		if p.form("failed") == "1" {
			mode = "failed"
		}
		p.enqueue(id, mode)
		p.goTo("/books/"+str(id), "已提交缓存任务")
		return
	}
	p.goTo("", "已更新")
}
func readURL(id int) string { return "/read/" + url.PathEscape(str(id)) }
