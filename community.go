package main

import (
	"log"
	"strings"
)

func (p *page) community() {
	path := p.r.URL.Path
	id := p.id("id")
	v := p.data
	if !p.post() {
		off := p.paginate(one(p.db, "select count(*) n from book_lists where public=1 or user_id=?", p.uid).i("n"), 15)
		lists := all(p.db, "select * from book_lists where public=1 or user_id=? order by (user_id=?) desc,id desc limit 15 offset ?", p.uid, p.uid, off)
		for _, list := range lists {
			list["books"] = all(p.db, "select n.id,n.title,n.author,n.owner_id from list_books l join novels n on n.id=l.novel_id where book_list_id=? and (n.owner_id is null or n.owner_id=?)", list["id"], p.uid)
		}
		v["lists"] = lists
		p.render("lists", "书友书单")
		return
	}
	if path != "/feedback" {
		p.member()
	}
	switch {
	case strings.HasPrefix(path, "/lists"):
		public := p.form("public") == "1"
		transaction(p.db, func(d database) {
			if id == 0 {
				insert(d, "insert into book_lists(user_id,name,public,created_at) values(?,?,?,?)", p.uid, p.field("name", 80), public, now())
				return
			}
			found(one(d, "select id from book_lists where id=? and user_id=?", id, p.uid))
			if p.r.Method == "DELETE" {
				run(d, "delete from book_lists where id=?", id)
				return
			}
			if public {
				require(one(d, "select 1 from list_books l join novels n on n.id=l.novel_id where book_list_id=? and owner_id is not null", id) == nil, 422, "含私人藏书的书单无法公开")
			}
			run(d, "update book_lists set name=?,public=? where id=?", p.field("name", 80), public, id)
		})
	case strings.HasPrefix(path, "/books/"):
		b := p.book(id)
		list := num(p.form("list"))
		transaction(p.db, func(d database) {
			l := found(one(d, "select * from book_lists where id=? and user_id=?", list, p.uid))
			require(l.i("public") == 0 || b["owner_id"] == nil, 403, "私人藏书不可公开")
			if p.form("remove") == "1" {
				run(d, "delete from list_books where book_list_id=? and novel_id=?", list, id)
			} else {
				run(d, "insert or ignore into list_books values(?,?)", list, id)
			}
		})
	case path == "/feedback":
		k := p.form("type")
		ref := num(p.form("id"))
		query := map[string]string{"chapter": "select c.id from chapters c join novels n on c.novel_id=n.id where c.id=? and n.owner_id is null", "book_list": "select id from book_lists where public=1 and id=?", "comment": "select id from comments where hidden=0 and id=?"}[k]
		require(query != "", 422, "反馈类型无效")
		found(one(p.db, query, ref))
		run(p.db, "insert into feedback(reader,"+k+"_id,reason,created_at) values(?,?,?,?)", p.reader, ref, p.field("reason", 240), now())
	case strings.HasPrefix(path, "/moderate/"):
		transaction(p.db, func(d database) {
			report := found(one(d, "select * from feedback where id=? and resolved=0", id))
			if p.form("hide") == "1" {
				run(d, "update comments set hidden=1 where id=?", report["comment_id"])
				run(d, "update book_lists set public=0 where id=?", report["book_list_id"])
			}
			run(d, "update feedback set resolved=1 where id=?", id)
		})
		log.Printf("反馈处理完成, admin=%d, report=%d", p.uid, id)
	case p.r.Method == "DELETE":
		run(p.db, "delete from comments where user_id=? and id=?", p.uid, id)
	default:
		b := p.book(id)
		require(b["owner_id"] == nil, 403, "私人读物不可公开评论")
		rating := num(p.form("rating"))
		require(rating >= 0 && rating <= 5, 422, "评分无效")
		body := p.field("body", 1000)
		ch := p.id("chapter")
		transaction(p.db, func(d database) {
			if ch > 0 {
				found(one(d, "select id from chapters where novel_id=? and id=?", id, ch))
				rating = 0
			} else if existing := one(d, "select id from comments where user_id=? and novel_id=? and chapter_id is null", p.uid, id); existing != nil {
				run(d, "update comments set rating=?,body=?,created_at=? where id=?", null(rating), body, now(), existing["id"])
				return
			}
			run(d, "insert into comments(user_id,novel_id,chapter_id,rating,body,created_at) values(?,?,?,?,?,?)", p.uid, id, null(ch), null(rating), body, now())
		})
	}
	p.goTo("", "操作已完成")
}
func (p *page) author() {
	p.member()
	v := p.data
	if !p.post() {
		v["draft"] = one(p.db, "select * from submissions where user_id=? and id=? and state in ('draft','returned')", p.uid, num(p.form("edit")))
		v["items"] = all(p.db, "select id,novel_id,title,heading,state,reason from submissions where user_id=? order by id desc", p.uid)
		v["works"] = all(p.db, "select id,title from novels where status='连载' and id in (select novel_id from submissions where user_id=? and state='published')", p.uid)
		p.render("author", "创作中心")
		return
	}
	if strings.HasSuffix(p.r.URL.Path, "/decision") {
		p.decide()
		p.goTo("/manage", "已审核")
		return
	}
	id := num(p.form("id"))
	n := num(p.form("novel_id"))
	var b row
	if n > 0 {
		b = found(one(p.db, `select title,category,intro,author from novels where id=? and status='连载' and exists(select 1 from submissions where user_id=? and state='published' and novel_id=?)`, n, p.uid, n))
	} else {
		b = row{"title": p.field("title", 100), "category": p.field("category", 30), "author": p.field("author", 60), "intro": p.form("intro")}
	}
	state := "draft"
	if p.form("submit") == "1" {
		state = "pending"
	}
	args := []any{null(n), b["title"], b["author"], b["category"], b["intro"], p.field("heading", 100), p.field("body", 50000), p.form("complete") == "1", state, now(), p.uid}
	if id > 0 {
		count, e := run(p.db, "update submissions set novel_id=?,title=?,author=?,category=?,intro=?,heading=?,body=?,complete=?,state=?,updated_at=?,reason=null where user_id=? and id=? and state in ('draft','returned')", append(args, id)...).RowsAffected()
		check(e)
		require(count == 1, 404, "无法编辑该稿件")
	} else {
		id = insert(p.db, "insert into submissions(novel_id,title,author,category,intro,heading,body,complete,state,updated_at,user_id,created_at) values(?,?,?,?,?,?,?,?,?,?,?,?)", append(args, now())...)
	}
	log.Printf("稿件保存, user=%d, id=%d, state=%s", p.uid, id, state)
	p.goTo("/author", "稿件已保存")
}
func (p *page) decide() {
	id := p.id("id")
	log.Printf("开始审核, id=%d, admin=%d", id, p.uid)
	transaction(p.db, func(d database) {
		s := found(one(d, "select * from submissions where id=? and state='pending'", id))
		if p.form("result") == "return" {
			run(d, "update submissions set state='returned',reason=?,updated_at=? where id=?", p.field("reason", 240), now(), id)
			return
		}
		require(p.form("result") == "publish", 422, "请选择审核结果")
		n := s.i("novel_id")
		if n == 0 {
			sid := sourceID(d, "读者原创", "editorial")
			address := "editorial://" + str(id)
			n = insert(d, `insert into novels(book_source_id,title,author,category,intro,url,url_hash,created_at,updated_at) values(?,?,?,?,?,?,?,?,?)`, sid, s["title"], s["author"], s["category"], s["intro"], address, hash(address), now(), now())
		} else {
			require(one(d, "select id from novels where id=? and status='连载'", n) != nil, 409, "该书已经完结")
		}
		run(d, `insert into chapters(novel_id,position,title,url,content,created_at,updated_at) select ?,count(*)+1,?,?,?,?,? from chapters where novel_id=?`, n, s["heading"], "editorial://chapter/"+str(id), s["body"], now(), now(), n)
		status := "连载"
		if s.i("complete") == 1 {
			status = "完结"
		}
		run(d, "update novels set status=?,published_at=? where id=?", status, now(), n)
		summarize(d, n)
		run(d, "update submissions set state='published',novel_id=?,updated_at=? where id=?", n, now(), id)
	})
	log.Printf("审核完成, id=%d, result=%s", id, p.form("result"))
}
