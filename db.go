package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type row map[string]any
type rows []row
type database interface {
	Query(string, ...any) (*sql.Rows, error)
	Exec(string, ...any) (sql.Result, error)
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func num(v any) int             { i, _ := strconv.Atoi(str(v)); return i }
func (m row) s(k string) string { return str(m[k]) }
func (m row) i(k string) int    { return num(m[k]) }
func now() string               { return stamp(time.Now()) }
func stamp(t time.Time) string  { return t.Format("2006-01-02 15:04:05") }
func hash(value string) string  { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
func null(v any) any {
	if v == "" || v == 0 {
		return nil
	}
	return v
}
func all(d database, q string, args ...any) rows {
	r, e := d.Query(q, args...)
	check(e)
	defer r.Close()
	names, e := r.Columns()
	check(e)
	result := rows{}
	values := make([]any, len(names))
	ptr := make([]any, len(names))
	for i := range values {
		ptr[i] = &values[i]
	}
	for r.Next() {
		check(r.Scan(ptr...))
		m := row{}
		for i, v := range values {
			switch x := v.(type) {
			case time.Time:
				v = x.Format("2006-01-02 15:04:05")
			case int64:
				v = int(x)
			case []byte:
				v = string(x)
			}
			m[names[i]] = v
		}
		result = append(result, m)
	}
	check(r.Err())
	return result
}
func one(d database, q string, args ...any) row {
	r := all(d, q, args...)
	if len(r) == 0 {
		return nil
	}
	return r[0]
}
func run(d database, q string, args ...any) sql.Result {
	r, e := d.Exec(q, args...)
	check(e)
	return r
}
func insert(d database, q string, args ...any) int {
	id, e := run(d, q, args...).LastInsertId()
	check(e)
	return int(id)
}
func transaction(db *sql.DB, fn func(database)) {
	t, e := db.Begin()
	check(e)
	defer t.Rollback()
	fn(t)
	check(t.Commit())
}
func file(name string) []byte { b, e := os.ReadFile(name); check(e); return b }
func openDB(path string) *sql.DB {
	db, e := sql.Open("sqlite3", path+"?_foreign_keys=on&_busy_timeout=10000&_txlock=immediate")
	check(e)
	db.SetMaxOpenConns(1)
	transaction(db, func(d database) {
		run(d, string(file("database/schema.sql")))
		// 旧数据库升级前先检查字段，避免误用更早版本的结构。
		all(d, "select search_terms,owner_id,work_key from novels limit 0")
		all(d, "select retry_at from collection_tasks limit 0")
		if one(d, "select key from go_cache where key='index:v1'") == nil {
			for _, b := range all(d, "select id from novels") {
				reindex(d, b.i("id"))
			}
			run(d, "insert into go_cache(key,expires) values('index:v1',9223372036854775807)")
		}
	})
	return db
}

type story struct {
	Title, Author, URL, Category, Intro string
	Cover                               int
	Chapters                            []struct {
		Title, URL string
		Paragraphs []string
	}
}
type collection struct {
	Name, Origin string
	Books        []story
}

func samples(filename string) []collection {
	var items []collection
	check(json.Unmarshal(file("database/data/"+filename+".json"), &items))
	return items
}
func sourceID(d database, name, origin string) int {
	run(d, "insert or ignore into book_sources(name,origin,created_at,updated_at) values(?,?,?,?)", name, origin, now(), now())
	return one(d, "select id from book_sources where origin=?", origin).i("id")
}
func seed(db *sql.DB) {
	transaction(db, func(d database) {
		for _, name := range []string{"stories", "classics"} {
			for _, set := range samples(name) {
				sid := sourceID(d, set.Name, set.Origin)
				for _, b := range set.Books {
					if one(d, "select id from novels where url_hash=?", hash(b.URL)) != nil {
						continue
					}
					status := "完结"
					if name == "classics" {
						status = "选读"
						b.Category = "经典"
					}
					id := insert(d, `insert into novels(book_source_id,title,author,url,url_hash,category,cover,intro,status,created_at,updated_at) values(?,?,?,?,?,?,?,?,?,?,?)`, sid, b.Title, b.Author, b.URL, hash(b.URL), b.Category, b.Cover, b.Intro, status, now(), now())
					for i, c := range b.Chapters {
						run(d, "insert into chapters(novel_id,position,title,url,content,created_at,updated_at) values(?,?,?,?,?,?,?)", id, i+1, c.Title, c.URL, strings.Join(c.Paragraphs, "\n"), now(), now())
					}
					summarize(d, id)
				}
			}
		}
	})
}
func summarize(d database, id int) {
	run(d, `update novels set words=(select sum(length(content)) from chapters where novel_id=?),latest=(select title from chapters where novel_id=? order by position desc limit 1),updated_at=? where id=?`, id, id, now(), id)
	reindex(d, id)
}
