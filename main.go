package main

import (
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/joho/godotenv"
)

func main() {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("执行失败, error=%v", v)
			os.Exit(1)
		}
	}()
	time.Local = time.FixedZone("Asia/Shanghai", 8*3600)
	_ = godotenv.Load()
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"serve"}
	}
	cmd := args[0]
	args = args[1:]
	if cmd == "demo" {
		demo()
		return
	}
	path := os.Getenv("SHUYUE_DB")
	if path == "" {
		path = "database/database.sqlite"
		if os.Getenv("DB_CONNECTION") == "sqlite" && os.Getenv("DB_DATABASE") != "" {
			path = os.Getenv("DB_DATABASE")
		}
	}
	db := openDB(path)
	defer db.Close()
	log.Printf("开始执行, command=%s", cmd)
	if cmd == "migrate" {
		return
	}
	if cmd == "seed" || one(db, "select id from novels limit 1") == nil && cmd == "serve" {
		seed(db)
		if cmd == "seed" {
			return
		}
	}
	a := newApp(db)
	if cmd == "novel:worker" || cmd == "novel:scan" || cmd == "serve" && os.Getenv("SHUYUE_WORKER") != "off" {
		lock, err := workerLock(path)
		if err != nil {
			if err != syscall.EWOULDBLOCK {
				check(err)
			}
			if cmd != "serve" {
				panic("已有采集进程，请在采集管理中操作，或关闭内置采集后再启动独立服务")
			}
			log.Print("已有采集进程，网站不再重复启动")
		} else {
			defer lock.Close()
			run(db, "update collection_tasks set state='queued' where state='running'")
			if cmd == "novel:scan" {
				a.scanDue()
				for {
					job := a.nextJob()
					if job == nil {
						break
					}
					a.process(job)
				}
				log.Print("单轮扫描结束")
				return
			}
			if os.Getenv("SHUYUE_SCHEDULER") != "off" {
				go a.schedule()
			}
			if cmd == "novel:worker" {
				a.worker()
				return
			}
			go a.worker()
		}
	}
	switch cmd {
	case "serve":
		addr := os.Getenv("SHUYUE_ADDR")
		if addr == "" {
			addr = "127.0.0.1:8000"
		}
		srv := http.Server{Addr: addr, Handler: a.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
		log.Println("舒悦阅读 http://" + addr)
		check(srv.ListenAndServe())
	case "novel:source":
		require(len(args) == 1, 422, "请传入规则文件")
		items := importRules(file(args[0]))
		transaction(db, func(d database) {
			for _, s := range items {
				saveSource(d, s)
			}
		})
	case "novel:sync":
		id := 0
		for _, v := range args {
			if strings.HasPrefix(v, "--") {
				continue
			}
			id = num(v)
			require(id > 0, 422, "编号无效")
		}
		check(a.syncBooks(id, slices.Contains(args, "--due"), slices.Contains(args, "--download"), false))
	case "novel:retry":
		a.retry()
		for {
			j := a.nextJob()
			if j == nil {
				break
			}
			a.process(j)
		}
	case "novel:get", "novel:analyse":
		a.batch(cmd, args)
	default:
		panic("支持 serve、migrate、seed、demo、novel:source、novel:sync、novel:retry、novel:scan、novel:worker、novel:get 和 novel:analyse")
	}
	log.Printf("执行完成, command=%s", cmd)
}
func (a *app) batch(cmd string, args []string) {
	defaults := []string{"https://www.qu.la/book/", "1", "1", "1"}
	require(len(args) <= 4, 422, "参数过多")
	copy(defaults, args)
	args = defaults
	u, e := url.Parse(strings.TrimRight(args[0], "/") + "/")
	check(e)
	start, end, step := num(args[1]), num(args[2]), num(args[3])
	require(u.Hostname() != "" && u.Hostname() != ".." && (u.Scheme == "http" || u.Scheme == "https") && step > 0 && start > 0 && end >= start, 422, "地址或编号无效")
	for i := start; i <= end; i += step {
		path := filepath.Join("storage/app/novel", u.Hostname(), str(i/1000), str(i)+".html")
		address := u.String() + str(i)
		log.Printf("处理网页, id=%d, host=%s", i, u.Host)
		if cmd == "novel:get" {
			res, e := a.collector.client.Get(address)
			check(e)
			b, e := io.ReadAll(io.LimitReader(res.Body, (8<<20)+1))
			res.Body.Close()
			check(e)
			require(res.StatusCode == 200 && len(b) <= 8<<20, 422, "网页下载失败")
			check(os.MkdirAll(filepath.Dir(path), 0755))
			check(os.WriteFile(path, b, 0600))
		} else {
			source := found(one(a.db, "select id from book_sources where origin=? and enabled=1", u.Scheme+"://"+u.Host))
			_, e := a.collector.catalogue(source.i("id"), address, file(path))
			check(e)
		}
		log.Printf("网页处理完成, id=%d", i)
		if end-i < step {
			break
		}
	}
}
func demo() {
	books := samples("stories")[0].Books
	mux := http.NewServeMux()
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "User-agent: *\nAllow: /") })
	list := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<main>")
		for i, b := range books {
			if strings.Contains(b.Title+b.Author+b.Category, r.URL.Query().Get("q")) {
				fmt.Fprintf(w, `<article><a href="/story/%d">%s</a><em>%s</em><small>%s</small><p>%s</p><s>完结</s></article>`, i, b.Title, b.Author, b.Category, b.Intro)
			}
		}
		fmt.Fprint(w, "</main>")
	}
	mux.HandleFunc("GET /latest", list)
	mux.HandleFunc("GET /search", list)
	mux.HandleFunc("GET /story/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		seg := strings.Split(r.PathValue("rest"), "/")
		id := num(seg[0])
		if id < 0 || id >= len(books) || str(id) != seg[0] {
			http.NotFound(w, r)
			return
		}
		b := books[id]
		if len(seg) > 1 {
			i := num(seg[1]) - 101
			if i < 0 || i >= len(b.Chapters) {
				http.NotFound(w, r)
				return
			}
			ch := b.Chapters[i]
			fmt.Fprintf(w, "<h1>%s</h1><main>%s</main>", ch.Title, html.EscapeString(strings.Join(ch.Paragraphs, "\n")))
			return
		}
		words := 0
		for _, ch := range b.Chapters {
			words += len([]rune(strings.Join(ch.Paragraphs, "\n")))
		}
		fmt.Fprintf(w, "<h1>%s</h1><em>%s</em><small>%s</small><p>%s</p><s>完结</s><w>%d</w>", b.Title, b.Author, b.Category, b.Intro, words)
		for i, c := range b.Chapters {
			fmt.Fprintf(w, `<a href="/story/%d/%d">%s</a>`, id, i+101, c.Title)
		}
	})
	check(http.ListenAndServe("127.0.0.1:8011", mux))
}

// 锁随进程退出自动释放，避免网站和独立服务重复接管未完成的任务。
func workerLock(path string) (*os.File, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(real+".worker.lock", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
