package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/simplifiedchinese"
)

type part struct{ Title, Body string }

func textParts(buf []byte) []part {
	require(!bytes.Contains(buf, []byte{0}), 422, "请导入纯文本")
	if !utf8.Valid(buf) {
		var e error
		buf, e = simplifiedchinese.GB18030.NewDecoder().Bytes(buf)
		require(e == nil, 422, "文件编码不支持")
	}
	heading := regexp.MustCompile(`(?i)^(第[0-9零〇一二三四五六七八九十百千万两]+[章节回卷集部].{0,75}|序章|尾声|chapter\s+\d+.*)$`)
	var pages []part
	var text strings.Builder
	title := "正文"
	flush := func() {
		t := strings.TrimSpace(text.String())
		text.Reset()
		for i := 1; len(t) > 0; i++ {
			end := len(t)
			if end > 120000 {
				end = 120000
				for !utf8.RuneStart(t[end]) {
					end--
				}
			}
			name := title
			if i > 1 {
				name += " · " + str(i)
			}
			pages = append(pages, part{name, t[:end]})
			t = t[end:]
			require(len(pages) <= 5000, 422, "章节过多")
		}
	}
	for line := range strings.SplitSeq(strings.TrimPrefix(string(buf), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if heading.MatchString(line) {
			if title == "正文" {
				title = "前言"
			}
			flush()
			title = line
		} else {
			text.WriteString(line)
			text.WriteByte('\n')
		}
	}
	flush()
	return pages
}
func epub(buf []byte) (string, string, []part) {
	z, e := zip.NewReader(bytes.NewReader(buf), int64(len(buf)))
	require(e == nil && len(z.File) <= 3000, 422, "电子书格式不支持")
	limit := 16 << 20
	read := func(name string) []byte {
		require(name != "" && !strings.HasPrefix(name, "/") && !strings.Contains(name, "\\") && !strings.Contains(name, ":") && !strings.Contains("/"+name+"/", "/../"), 422, "电子书路径无效")
		f, e := z.Open(path.Clean(name))
		require(e == nil, 422, "缺少书籍文件")
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 2097153))
		limit -= len(b)
		require(e == nil && len(b) <= 2097152 && limit >= 0 && !bytes.Contains(b, []byte("<!ENTITY")), 422, "内容超出限制或文件损坏")
		return b
	}
	var root struct {
		Files []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	require(xml.Unmarshal(read("META-INF/container.xml"), &root) == nil && len(root.Files) > 0, 422, "无法解析目录")
	name := root.Files[0].Path
	var book struct {
		Title  string `xml:"metadata>title"`
		Author string `xml:"metadata>creator"`
		Items  []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Spine []struct {
			Ref string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	require(xml.Unmarshal(read(name), &book) == nil, 422, "无法解析电子书")
	items := map[string]string{}
	for _, item := range book.Items {
		items[item.ID] = item.Href
	}
	var parts []part
	for _, ref := range book.Spine {
		href, e := url.PathUnescape(strings.Split(items[ref.Ref], "#")[0])
		require(e == nil && href != "", 422, "缺少章节")
		body := read(path.Dir(name) + "/" + href)
		doc, e := html.Parse(bytes.NewReader(body))
		require(e == nil, 422, "章节格式错误")
		var title, text strings.Builder
		var walk func(*html.Node, bool)
		walk = func(n *html.Node, h bool) {
			if n.Type == html.ElementNode {
				switch n.Data {
				case "script", "style", "head", "svg":
					return
				case "h1", "h2":
					h = title.Len() == 0
				}
			}
			if n.Type == html.TextNode {
				text.WriteString(n.Data)
				if h {
					title.WriteString(n.Data)
				}
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				walk(child, h)
			}
			switch n.Data {
			case "p", "br", "div", "h1", "h2":
				text.WriteByte('\n')
			}
		}
		walk(doc, false)
		heading := strings.TrimSpace(title.String())
		if heading == "" {
			heading = "第 " + str(len(parts)+1) + " 节"
		}
		if t := strings.TrimSpace(text.String()); t != "" {
			parts = append(parts, part{heading, t})
		}
	}
	return book.Title, book.Author, parts
}
func (p *page) importBook(buf []byte, name string) int {
	var pages []part
	var title, author string
	switch strings.ToLower(path.Ext(name)) {
	case ".txt":
		pages = textParts(buf)
	case ".epub":
		title, author, pages = epub(buf)
	default:
		panic(problem{422, "请上传 TXT 或 EPUB"})
	}
	require(len(pages) > 0 && len(pages) <= 5000, 422, "未能识别有效章节")
	if title == "" {
		title = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	if author == "" {
		author = "佚名"
	}
	address := "private://" + str(p.uid) + "/" + hash(string(buf))
	id := 0
	transaction(p.db, func(d database) {
		sid := sourceID(d, "私人藏书", "private")
		id = one(d, "select id from novels where url_hash=? and owner_id=?", hash(address), p.uid).i("id")
		if id == 0 {
			id = insert(d, `insert into novels(book_source_id,title,author,category,status,owner_id,url,url_hash,created_at,updated_at) values(?,?,?,'私人藏书','完结',?,?,?,?,?)`, sid, title, author, p.uid, address, hash(address), now(), now())
			for i, c := range pages {
				run(d, "insert into chapters(novel_id,title,position,url,content,created_at,updated_at) values(?,?,?,?,?,?,?)", id, c.Title, i+1, address+"/"+str(i), c.Body, now(), now())
			}
			summarize(d, id)
		}
		run(d, `insert into reading_records(reader,novel_id,shelved_at,following) values(?,?,?,0) on conflict(reader,novel_id) do update set shelved_at=excluded.shelved_at`, p.reader, id, now())
	})
	return id
}
