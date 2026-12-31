package main

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/longbridgeapp/opencc"
	"github.com/mozillazg/go-pinyin"
	"golang.org/x/text/width"
)

var converter = func() *opencc.OpenCC { v, e := opencc.New("t2s"); check(e); return v }()

func normalize(s string) string {
	t, e := converter.Convert(width.Fold.String(s))
	check(e)
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, t)
}
func reindex(d database, id int) {
	b := one(d, "select title,author,category,aliases,tags from novels where id=?", id)
	var terms []string
	for _, k := range []string{"title", "author", "category", "aliases", "tags"} {
		s := normalize(b.s(k))
		terms = append(terms, s)
		if k == "title" || k == "author" {
			a := pinyin.NewArgs()
			a.Heteronym = true
			// 保留默认读音和单字的其他读音，限制多音字组合数量。
			choices := pinyin.Pinyin(s, a)
			if len(choices) > 256 {
				continue
			}
			var whole, initials []string
			for _, part := range choices {
				if len(part) > 0 {
					whole = append(whole, part[0])
					initials = append(initials, part[0][:1])
				}
			}
			terms = append(terms, strings.Join(whole, ""), strings.Join(initials, ""))
			variants := 0
			for i, part := range choices {
				if variants >= 12 || len(part) <= 1 || len(whole) != len(choices) {
					continue
				}
				for _, word := range part[1:] {
					whole[i], initials[i] = word, word[:1]
					terms = append(terms, strings.Join(whole, ""), strings.Join(initials, ""))
					variants++
				}
				whole[i], initials[i] = part[0], part[0][:1]
			}
		}
	}
	run(d, "update novels set search_title=?,search_terms=? where id=?", normalize(b.s("title")), strings.Join(terms, " "), id)
}

var natural = regexp.MustCompile("^(帮我|推荐|给我|找一本|找几本|我想看|想看|来一本)")
var lengthQuery = regexp.MustCompile("([0-9]+)万字(以上)?")

func interpret(q string, params row) string {
	if !natural.MatchString(q) {
		return q
	}
	for _, a := range [][3]string{{"完结", "status", "完结"}, {"完本", "status", "完结"}, {"连载", "status", "连载"}, {"热门", "sort", "hot"}, {"最近更新", "sort", "latest"}, {"长篇", "words", "100000"}} {
		if strings.Contains(q, a[0]) && params[a[1]] == nil {
			params[a[1]] = a[2]
		}
	}
	if m := lengthQuery.FindStringSubmatch(q); m != nil {
		params["words"] = str(min(num(m[1]), 10000) * 10000)
	}
	return strings.TrimSpace(regexp.MustCompile("帮我|推荐|给我|我想看|想看|找|来|一本|几本|已经|已完结|完结|完本|连载中?|热门|最近更新|长篇|的|小说|[。！]").ReplaceAllString(lengthQuery.ReplaceAllString(q, ""), ""))
}
