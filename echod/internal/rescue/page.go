//go:build linux

package rescue

import (
	"crypto/rand"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The page is one page without a script, built with a string builder: html/template would be a fifth of this
// program's size. Whatever is not a constant goes through esc.
var esc = html.EscapeString

const style = `:root{--bg:#101214;--text:#f1f3f4;--dim:#a9b0b6;--line:#2c3136;--edge:#8b9196;--field:#1d2124;--accent:#8ab4f8;--ok:#8bc34a;--bad:#ff8a65;color-scheme:dark}
@media (prefers-color-scheme:light){:root{--bg:#fff;--text:#1b1d1f;--dim:#565c61;--line:#d9dde0;--edge:#767c81;--field:#f2f4f5;--accent:#1a5fb4;--ok:#3f7a1c;--bad:#b3401e;color-scheme:light}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,sans-serif;overflow-wrap:anywhere}
.wrap{max-width:60rem;margin:0 auto;padding:1.5rem 1rem 3rem}
header{display:flex;justify-content:space-between;align-items:baseline;gap:1rem}
h1{font-size:1.4rem;margin:0}h2{font-size:1.2rem;margin:0 0 .6rem}p{margin:0 0 .8rem}
.note{color:var(--dim);font-size:.9rem}
.cards{display:grid;gap:1rem;margin-top:1rem;grid-template-columns:minmax(0,1fr)}
@media (min-width:44rem){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}.wide{grid-column:1/-1}}
section{border:1px solid var(--line);border-radius:12px;padding:1rem}
section>:last-child{margin-bottom:0}
.banner{margin-top:1rem;border:1px solid var(--accent);border-left-width:4px;border-radius:12px;padding:.8rem 1rem}
.banner.bad{border-color:var(--bad)}.banner.good{border-color:var(--ok)}.banner>:last-child{margin-bottom:0}
ul{margin:0 0 .8rem;padding-left:1.2rem}label{display:block;margin:0 0 .8rem}label>span{display:block;font-size:.9rem;color:var(--dim);margin-bottom:.25rem}
input,select{font:inherit;width:100%;min-height:2.75rem;padding:.5rem .75rem;border:1px solid var(--edge);border-radius:8px;background:var(--field);color:var(--text)}
input[type=file]{padding:.6rem .75rem}
button,.btn{display:inline-block;font:inherit;font-weight:600;min-height:2.75rem;padding:.6rem 1.2rem;border:1px solid var(--accent);border-radius:999px;background:var(--accent);color:var(--bg);cursor:pointer;text-decoration:none}
button.quiet,.btn.quiet{background:var(--field);color:var(--text);border-color:var(--edge);font-weight:500}
button:disabled{opacity:.6;cursor:default}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.btns{display:flex;flex-wrap:wrap;gap:.6rem;margin-bottom:.8rem}form{margin:0 0 .8rem}.btns form{margin:0}
dl{display:grid;grid-template-columns:minmax(6.5rem,auto) minmax(0,1fr);gap:.35rem 1rem;margin:0 0 .8rem}dt{color:var(--dim)}dd{margin:0}
a{color:var(--accent)}.warn{color:var(--bad)}
`

// view is what one answer is built from.
type view struct {
	b     strings.Builder
	lang  int // the column of words
	token string
}

func (v *view) t(key string) string { return esc(say(v.lang, key)) }

func (v *view) add(s ...string) {
	for _, x := range s {
		v.b.WriteString(x)
	}
}

// form is a button, or fields and a button, that posts to a path with the session's token.
func (v *view) form(path, fields, button, class string) {
	v.add(`<form method="post" action="`, path, `"><input type="hidden" name="token" value="`, esc(v.token), `">`,
		fields, `<button class="`, class, `">`, v.t(button), `</button></form>`)
}

func hidden(name, value string) string {
	return `<input type="hidden" name="` + name + `" value="` + esc(value) + `">`
}

func (v *view) field(key, input string) string {
	return `<label><span>` + v.t(key) + `</span>` + input + `</label>`
}

func (v *view) row(key, value string) { v.add(`<dt>`, v.t(key), `</dt><dd>`, value, `</dd>`) }

// langOf is the language a browser asks for: the one picked on the page, or German where the browser puts it
// before English.
func langOf(r *http.Request) int {
	if c, err := r.Cookie(langCookie); err == nil {
		switch c.Value {
		case "de":
			return de
		case "en":
			return en
		}
	}
	for tag := range strings.SplitSeq(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(tag)), ";")
		switch main, _, _ := strings.Cut(tag, "-"); main {
		case "de":
			return de
		case "en":
			return en
		}
	}
	return en
}

// general is an error's or a system's own text without the words that name the product, paths and addresses
// for the most part. The log has them.
func general(text string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(text), func(word string) bool {
		return strings.Contains(strings.ToLower(word), "techo5")
	}), " ")
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if l := r.URL.Query().Get("lang"); l == "de" || l == "en" {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		home(w, r)
		return
	}
	s.mu.Lock()
	n := s.note
	s.mu.Unlock()
	if s.sessionOf(r) == nil {
		n = note{} // how something went is for who did it
	}
	s.say(w, r, http.StatusOK, n)
}

// refuse answers with the page and why nothing was done.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, status int, key string) {
	s.say(w, r, status, note{key: key, bad: true})
}

// say writes the page with n at its top.
func (s *Server) say(w http.ResponseWriter, r *http.Request, status int, n note) {
	v := &view{lang: langOf(r)}
	have := s.sessionOf(r)
	s.mu.Lock()
	job, percent, staged, offer := s.job, s.percent, s.staged, s.offer
	s.mu.Unlock()
	nonce := rand.Text()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+
		"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")

	lang, other, name := "en", "de", "Deutsch"
	if v.lang == de {
		lang, other, name = "de", "en", "English"
	}
	v.add(`<!DOCTYPE html><html lang="`, lang, `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`)
	if have != nil && job != "" && r.Method == http.MethodGet {
		v.add(`<meta http-equiv="refresh" content="3">`)
	}
	called := esc(s.Conn.Name)
	v.add(`<title>`, called, `</title><style nonce="`, nonce, `">`, style, `</style></head><body><div class="wrap"><header><h1>`,
		called, `</h1><a href="/?lang=`, other, `" lang="`, other, `">`, name, `</a></header>`)

	if n.key != "" {
		class := "banner good"
		if n.bad {
			class = "banner bad"
		}
		v.add(`<div class="`, class, `" role="status"><p>`, v.t(n.key))
		if n.after != "" {
			v.add(" ", esc(n.after), ".")
		}
		v.add(`</p>`)
		if have != nil && len(n.list) > 0 {
			v.add(`<ul>`)
			for _, key := range n.list {
				v.add(`<li>`, v.t(key), `</li>`)
			}
			v.add(`</ul>`)
		}
		if n.detail != "" && have != nil {
			v.add(`<p class="note">`, esc(general(n.detail)), `</p>`)
		}
		v.add(`</div>`)
	}
	if have == nil {
		s.outside(v)
	} else {
		v.token = have.token
		if job != "" && job != "restart" {
			v.add(`<div class="banner" role="status"><p>`, v.t("job_"+job))
			if percent >= 0 {
				v.add(" ", strconv.Itoa(percent), " %")
			}
			v.add(`</p><p class="note">`, v.t("plug"), `</p></div>`)
		}
		s.inside(v, job != "", staged, offer)
	}
	v.add(`</div></body></html>`)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(v.b.String()))
}

// outside is the page for somebody who has not signed in: why the device is here, and the way in.
func (s *Server) outside(v *view) {
	v.add(`<div class="cards"><section><h2>`, v.t("state"), `</h2><p>`, v.t(string(s.why())), `</p><p class="note">`, v.t("intro"), `</p></section>`,
		`<section><h2>`, v.t("sign_in"), `</h2>`)
	if s.password == "" {
		v.add(`<p>`, v.t("no_password"), `</p></section></div>`)
		return
	}
	v.add(`<form method="post" action="/login">`, v.field("password",
		`<input type="password" name="password" autocomplete="current-password" autocapitalize="none" required autofocus>`),
		`<button>`, v.t("sign_in"), `</button></form><p class="note">`, v.t("password_where"), `</p></section></div>`)
}

func (s *Server) inside(v *view, busy bool, staged *Firmware, offer *Offer) {
	p := s.Guard.p
	st, writing := s.partitions()
	net := s.Conn.Status()
	slots, storeErr := Slots(p)

	v.add(`<div class="cards">`)
	if staged != nil && !busy {
		s.waiting4install(v, *staged)
	}
	if offer != nil && !busy {
		v.add(`<section class="wide"><h2>`, v.t("offer"), `</h2><dl>`)
		v.row("ready_version", esc(offer.Version))
		v.add(`</dl><p>`, v.t("offer_text"), `</p><div class="btns">`)
		for _, kind := range offer.Kinds {
			v.form("/offer", hidden("sum", offer.Sum)+hidden("kind", kind), "offer_"+kind, "")
		}
		v.form("/discard", "", "ready_no", "quiet")
		v.add(`</div></section>`)
	}

	v.add(`<section><h2>`, v.t("state"), `</h2><p>`, v.t(string(s.why())), `</p><dl>`)
	image := v.t("image_none")
	switch {
	case writing:
		image = v.t("image_writing")
	case st.imageErr == nil:
		image = v.t("image_ok")
		if st.onTrial() {
			image = v.t("image_trial")
		}
		image += ` <span class="note">` + esc(short(st.sum)) + `</span>`
	}
	v.row("boot_image", image)
	for _, x := range slots {
		text := v.t("slot_" + strings.Fields(x.State)[0])
		if x.Active {
			text += ", " + v.t("slot_active")
		}
		release := versionIn(x.Release)
		if release == "" {
			release = general(x.Release)
		}
		if release != "" {
			text += `<br><span class="note">` + esc(release) + `</span>`
		}
		v.add(`<dt>`, v.t("slot"), " ", strings.ToUpper(x.Name), `</dt><dd>`, text, `</dd>`)
	}
	if storeErr != nil {
		v.row("slot", v.t("store_none"))
	}
	where := v.t([]string{"net_search", "net_home", "net_ap", "net_none"}[net.State])
	if net.SSID != "" {
		where += `<br><span class="note">` + esc(net.SSID) + ` ` + esc(net.Address) + `</span>`
	}
	v.row("network", where)
	v.add(`</dl></section>`)

	if busy { // nothing else can be started, and what the page shows is changing
		v.add(`</div>`)
		return
	}

	v.add(`<section><h2>`, v.t("restart"), `</h2><p>`, v.t("restart_text"), `</p>`)
	if st.imageErr != nil {
		v.add(`<p class="warn">`, v.t("restart_no_image"), `</p>`)
	} else {
		v.form("/restart", "", "restart_go", "")
	}
	v.add(`</section>`)

	v.add(`<section class="wide"><h2>`, v.t("firmware"), `</h2><p>`, v.t("firmware_text"), `</p>`)
	off := ""
	if net.State == NetAP {
		v.add(`<p class="note">`, v.t("fetch_offline"), `</p>`)
		off = " disabled"
	} else if storeErr == nil {
		v.add(`<div class="btns">`)
		v.form("/fetch", hidden("kind", KindSystem), "fetch_system", "")
		v.form("/fetch", hidden("kind", KindBoot), "fetch_boot", "quiet")
		v.add(`</div>`)
	}
	if storeErr == nil { // a download goes there
		v.add(`<form method="post" action="/link"><input type="hidden" name="token" value="`, esc(v.token), `">`,
			v.field("link", `<input type="url" name="url" placeholder="https://" maxlength="`+strconv.Itoa(maxLink)+`" autocomplete="off" required`+off+`>`),
			`<p class="note">`, v.t("link_text"), `</p><button class="quiet"`, off, `>`, v.t("link_go"), `</button></form>`)
	}
	v.add(`<form method="post" action="/upload" enctype="multipart/form-data"><input type="hidden" name="token" value="`, esc(v.token), `">`,
		v.field("upload", `<input type="file" name="files" multiple required>`),
		`<p class="note">`, v.t("upload_text"), `</p><button class="quiet">`, v.t("upload_go"), `</button></form></section>`)

	if storeErr == nil {
		v.add(`<section><h2>`, v.t("prev"), `</h2>`)
		sum := st.prevSum
		switch {
		case st.prevErr != nil:
			v.add(`<p>`, v.t("prev_none"), `</p>`)
		case sum == st.sum:
			v.add(`<p>`, v.t("prev_same"), `</p>`)
		default:
			v.add(`<p>`, v.t("prev_text"), ` <span class="note">`, esc(short(sum)), `</span></p>`)
			v.form("/restore-boot", "", "prev_go", "quiet")
		}
		v.add(`</section><section><h2>`, v.t("slots"), `</h2><p>`, v.t("slots_text"), `</p><div class="btns">`)
		for _, x := range slots {
			if x.There && !x.Active {
				v.add(`<form method="post" action="/slot">`, hidden("token", v.token), hidden("slot", x.Name),
					`<button class="quiet">`, v.t("slots_go"), " ", strings.ToUpper(x.Name), `</button></form>`)
			}
		}
		v.add(`</div></section>`)
	}

	v.add(`<section><h2>`, v.t("wifi"), `</h2>`)
	if net.Failed != "" {
		v.add(`<p class="warn">`, v.t("wifi_failed"), " ", esc(net.Failed), `</p>`)
	}
	v.add(`<p>`, v.t("wifi_text"), `</p>`)
	var fields strings.Builder
	name := "wifi_name"
	if len(net.Found) > 0 {
		name = "wifi_other"
		var list strings.Builder
		list.WriteString(`<select name="ssid"><option value="">` + v.t("wifi_pick") + `</option>`)
		for _, f := range net.Found {
			label := esc(f.SSID)
			if f.Open {
				label += " (" + v.t("wifi_open") + ")"
			}
			list.WriteString(`<option value="` + esc(f.SSID) + `">` + label + `</option>`)
		}
		list.WriteString(`</select>`)
		fields.WriteString(v.field("wifi_name", list.String()))
	}
	fields.WriteString(v.field(name, `<input name="other" maxlength="32" autocapitalize="none" autocomplete="off">`))
	fields.WriteString(v.field("wifi_key", `<input type="password" name="key" maxlength="64" autocomplete="off">`))
	v.form("/wifi", fields.String(), "wifi_go", "quiet")
	v.add(`</section>`)

	v.add(`<section><h2>`, v.t("log"), `</h2><p>`, v.t("log_text"), `</p><div class="btns"><a class="btn quiet" href="/log">`, v.t("log_go"), `</a>`)
	v.form("/logout", "", "sign_out", "quiet")
	v.add(`</div></section></div>`)
}

// waiting4install is the last question before firmware that was checked is written.
func (s *Server) waiting4install(v *view, fw Firmware) {
	v.add(`<section class="wide"><h2>`, v.t("ready"), `</h2><dl>`)
	v.row("ready_kind", v.t("kind_"+fw.Kind))
	v.row("ready_version", esc(fw.Version))
	v.row("ready_size", fmt.Sprintf("%.1f MB", float64(fw.Size)/1e6))
	v.row("ready_sum", esc(short(fw.Sum)))
	v.add(`</dl>`)
	if fw.Older {
		v.add(`<p class="warn">`, v.t("ready_older"), `</p>`)
	}
	if fw.Expired {
		v.add(`<p class="warn">`, v.t("ready_expired"), `</p>`)
	}
	if fw.Unsure {
		v.add(`<p class="note">`, v.t("ready_unsure"), `</p>`)
	}
	v.add(`<p>`, v.t("ready_"+fw.Kind), `</p><div class="btns">`)
	v.form("/install", hidden("sum", fw.Sum), "ready_go", "")
	v.form("/discard", "", "ready_no", "quiet")
	v.add(`</div></section>`)
}
