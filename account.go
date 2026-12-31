package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// 只接受原站签发的游客标识。账号登录状态必须重新验证。
func legacyReader(r *http.Request) string {
	cookie, e := r.Cookie("shuyue_guest")
	if e != nil {
		return ""
	}
	key := os.Getenv("APP_KEY")
	if strings.HasPrefix(key, "base64:") {
		k, err := base64.StdEncoding.DecodeString(key[7:])
		if err != nil {
			return ""
		}
		key = string(k)
	}
	if len(key) != 32 {
		return ""
	}
	raw, _ := url.PathUnescape(cookie.Value)
	buf, e := base64.StdEncoding.DecodeString(raw)
	if e != nil {
		return ""
	}
	var payload struct{ IV, Value, Mac string }
	if json.Unmarshal(buf, &payload) != nil {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(payload.IV + payload.Value))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(payload.Mac)) {
		return ""
	}
	iv, e := base64.StdEncoding.DecodeString(payload.IV)
	if e != nil || len(iv) != 16 {
		return ""
	}
	msg, e := base64.StdEncoding.DecodeString(payload.Value)
	if e != nil || len(msg) == 0 || len(msg)%16 != 0 {
		return ""
	}
	block, e := aes.NewCipher([]byte(key))
	if e != nil {
		return ""
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(msg, msg)
	pad := int(msg[len(msg)-1])
	if pad < 1 || pad > 16 {
		return ""
	}
	name := hmac.New(sha1.New, []byte(key))
	name.Write([]byte("shuyue_guestv2"))
	prefix := hex.EncodeToString(name.Sum(nil)) + "|"
	id, ok := strings.CutPrefix(string(msg[:len(msg)-pad]), prefix)
	if !ok || !regexp.MustCompile("^[a-fA-F0-9-]{36}$").MatchString(id) {
		return ""
	}
	return "guest:" + id
}
func (p *page) member() { require(p.uid > 0, 403, "请先登录") }
func (p *page) account() {
	path := p.r.URL.Path
	if path == "/api/user" {
		p.json(found(one(p.db, "select id,name,email,created_at,updated_at from users where id=?", p.uid)))
		return
	}
	if path == "/logout" {
		p.rotate("guest:" + rand.Text())
		p.goTo("/", "已退出登录")
		return
	}
	require(p.uid == 0, 403, "你已登录")
	email := strings.ToLower(p.field("email", 190))
	addr, e := mail.ParseAddress(email)
	pwd := p.r.PostFormValue("password")
	require(e == nil && addr.Address == email && len(pwd) <= 72 && len(pwd) > 0, 422, "邮箱或密码格式错误")
	user := one(p.db, "select id,password from users where email=? collate nocase", email)
	uid := user.i("id")
	if path == "/register" {
		require(user == nil && len(pwd) >= 8, 422, "邮箱已注册或密码不足 8 位")
		pass, e := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.DefaultCost)
		check(e)
		uid = insert(p.db, "insert into users(name,email,password,created_at,updated_at) values(?,?,?,?,?)", strings.Split(email, "@")[0], email, string(pass), now(), now())
	} else {
		require(user != nil && bcrypt.CompareHashAndPassword([]byte(user.s("password")), []byte(pwd)) == nil, 422, "邮箱或密码不正确")
	}
	owner := "user:" + str(uid)
	transaction(p.db, func(d database) {
		run(d, `insert into reading_records(reader,novel_id,chapter_id,progress,shelved_at,read_at,folder,following,seen_at)
 select ?,novel_id,chapter_id,progress,shelved_at,read_at,folder,following,seen_at from reading_records where reader=?
 on conflict(reader,novel_id) do update set
 chapter_id=case when excluded.read_at>coalesce(read_at,'') then excluded.chapter_id else chapter_id end,
 progress=case when excluded.read_at>coalesce(read_at,'') then excluded.progress else progress end,
 read_at=case when excluded.read_at>coalesce(read_at,'') then excluded.read_at else read_at end,
 folder=case when shelved_at is null then excluded.folder else folder end,
 following=case when shelved_at is null then excluded.following else following end,
 seen_at=coalesce(seen_at,excluded.seen_at),shelved_at=coalesce(shelved_at,excluded.shelved_at)`, owner, p.reader)
		run(d, "delete from reading_records where reader=?", p.reader)
		run(d, "insert into reading_days select ?,day,seconds from reading_days where reader=? on conflict(reader,day) do update set seconds=seconds+excluded.seconds", owner, p.reader)
		run(d, "delete from reading_days where reader=?", p.reader)
		for _, table := range []string{"bookmarks", "search_histories"} {
			run(d, "update "+table+" set reader=? where reader=?", owner, p.reader)
		}
	})
	p.rotate(owner)
	http.SetCookie(p.w, &http.Cookie{Name: "shuyue_guest", Path: "/", MaxAge: -1})
	p.goTo("/shelf", "已登录，书架和阅读记录已同步")
}
