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

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// The page is one page without a script, built with a string builder: html/template would be a fifth of this
// program's size. Whatever is not a constant goes through esc.
var esc = html.EscapeString

// The measures are those of the settings page (internal/feature/setup/tabs.go), so the two look alike.
const style = `:root{--bg:#101214;--text:#f1f3f4;--dim:#a9b0b6;--line:#2c3136;--edge:#8b9196;--field:#1d2124;--accent:#8ab4f8;--ok:#8bc34a;--bad:#ff8a65;--tap:2.75rem;color-scheme:dark}
@media (prefers-color-scheme:light){:root{--bg:#fff;--text:#1b1d1f;--dim:#565c61;--line:#d9dde0;--edge:#767c81;--field:#f2f4f5;--accent:#1a5fb4;--ok:#3f7a1c;--bad:#b3401e;color-scheme:light}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,sans-serif;overflow-wrap:anywhere}
.wrap{max-width:60rem;margin:0 auto;padding:1.5rem 1rem 3rem}
header{display:flex;justify-content:space-between;align-items:center;gap:1rem}
header a,.jump{display:inline-flex;align-items:center;min-height:var(--tap)}header a{flex:none}.jump{margin:-.8rem 0 .4rem}
h1{font-size:1.4rem;margin:0;min-width:0}h2{font-size:1.2rem;margin:0 0 .8rem}p{margin:0 0 .8rem}
.note{color:var(--dim);font-size:.9rem}
.cards{display:grid;gap:1rem;margin-top:1rem;grid-template-columns:minmax(0,1fr)}
.cards>h2{margin:.5rem 0 0}
@media (min-width:44rem){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}.wide{grid-column:1/-1}}
section{border:1px solid var(--line);border-radius:10px;padding:1rem}
section>:last-child{margin-bottom:0}
.banner{--tint:var(--accent);margin-top:1rem;border:1px solid color-mix(in srgb,var(--tint) 50%,var(--bg));background:color-mix(in srgb,var(--tint) 10%,var(--bg));border-radius:10px;padding:.8rem 1rem}
.banner.bad{--tint:var(--bad)}.banner.good{--tint:var(--ok)}.banner>:last-child{margin-bottom:0}
ul{margin:0 0 .8rem;padding-left:1.2rem}label{display:block;margin:0 0 .8rem}label>span{display:block;font-size:.9rem;color:var(--dim);margin-bottom:.25rem}
input,select{font:inherit;width:100%;height:var(--tap);padding:.6rem .7rem;border:1px solid var(--edge);border-radius:8px;background:var(--field);color:var(--text)}
input[type=file]{padding:.45rem .7rem}
button,.btn{display:inline-block;font:inherit;font-weight:600;min-height:var(--tap);padding:.6rem 1.2rem;border:1px solid var(--accent);border-radius:999px;background:var(--accent);color:var(--bg);cursor:pointer;text-decoration:none}
button.quiet,.btn.quiet,[open]>.btn{background:var(--field);color:var(--text);border-color:var(--edge);font-weight:500;padding:.5rem 1rem}
button.danger{background:transparent;color:var(--bad);border-color:var(--bad)}
button:disabled,input:disabled{opacity:.6;cursor:default}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.btns{display:flex;flex-wrap:wrap;gap:.6rem;margin-bottom:.8rem}form{margin:0 0 .8rem}.btns form,section>form:last-child,details form{margin:0}
summary{cursor:pointer}summary.btn{list-style:none}summary.btn::-webkit-details-marker{display:none}[open]>.btn{margin-bottom:.8rem}
.tech summary{color:var(--dim);min-height:var(--tap);padding:.6rem 0}.tech p{margin:0}
dl{display:grid;grid-template-columns:minmax(6.5rem,auto) minmax(0,1fr);gap:.35rem 1rem;margin:0 0 .8rem}dt{color:var(--dim)}dd{margin:0}
a{color:var(--accent)}.warn{color:var(--bad)}code{font:inherit;font-family:ui-monospace,monospace;white-space:nowrap}
.cmd{display:block;font-size:.85rem;white-space:pre-wrap;overflow-wrap:anywhere;user-select:all;-webkit-user-select:all;background:var(--field);border:1px solid var(--edge);border-radius:8px;padding:.6rem .7rem;margin:0 0 .8rem}
section.press{border:2px solid var(--accent);padding:calc(1rem - 1px);background:color-mix(in srgb,var(--accent) 12%,var(--bg))}
`

// view is what one answer is built from.
type view struct {
	b     strings.Builder
	lang  int // the column of words
	token string
	own   bool // it is for somebody on the device's own network, where nobody signs in or out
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
		word = strings.ToLower(word)
		return strings.Contains(word, "techo5") || strings.Contains(word, strings.ToLower(layout.Product))
	}), " ")
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if l := r.URL.Query().Get("lang"); l == "de" || l == "en" {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		home(w, r)
		return
	}
	s.mu.Lock()
	s.expire() // it may be what there is to say
	n := s.note
	s.mu.Unlock()
	if netOf(r) == 0 && s.sessionOf(r) == nil {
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
	v := &view{lang: langOf(r), own: netOf(r) != 0}
	have := s.sessionOf(r)
	if have == nil && v.own {
		have = s.newSession(w, r)
	}
	s.mu.Lock()
	s.expire()
	job, percent, staged, offer, keyNote := s.job, s.percent, s.staged, s.offer, s.keyNote
	var waiting *waitingView
	if k := s.waiting; k != nil {
		waiting = &waitingView{fingerprint: fingerprint(k.key), left: k.until.Sub(s.now()), mine: k.by == have}
	}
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
	if have != nil && (job != "" || waiting != nil) && r.Method == http.MethodGet {
		every := "3"
		if job == "" {
			every = "5" // waiting for the button: time enough to take the command off the page
		}
		v.add(`<meta http-equiv="refresh" content="`, every, `">`)
	}
	called := esc(s.Conn.Name)
	v.add(`<title>`, called, `</title><style nonce="`, nonce, `">`, style, `</style></head><body><div class="wrap"><header><h1>`,
		called, `</h1><a href="/?lang=`, other, `" lang="`, other, `">`, name, `</a></header>`)

	if have != nil {
		v.token = have.token
	}
	v.banner(n, have != nil, job != "")
	if have != nil {
		v.banner(keyNote, true, job != "")
	}
	if have == nil {
		s.outside(v)
	} else {
		if job != "" && job != "restart" {
			v.add(`<div class="banner" role="status"><p>`, v.t("job_"+job))
			if percent >= 0 {
				v.add(" ", strconv.Itoa(percent), " %")
			}
			v.add(`</p><p class="note">`, v.t("plug"), `</p></div>`)
		}
		s.inside(v, job != "", waiting, staged, offer)
	}
	v.add(`</div></body></html>`)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(v.b.String()))
}

// banner is how something went, for none without a key. Somebody who has not signed in gets the sentence alone.
func (v *view) banner(n note, signedIn, busy bool) {
	if n.key == "" {
		return
	}
	class := "banner good"
	if n.bad {
		class = "banner bad"
	}
	v.add(`<div class="`, class, `" role="status"><p>`, v.t(n.key))
	if n.after != "" {
		v.add(" ", esc(n.after))
	}
	if n.print != "" && signedIn {
		v.add(` <code>`, esc(n.print), `</code>`)
	}
	v.add(`</p>`)
	if signedIn && len(n.list) > 0 {
		v.add(`<ul>`)
		for _, key := range n.list {
			v.add(`<li>`, v.t(key), `</li>`)
		}
		v.add(`</ul>`)
	}
	if n.detail != "" && signedIn { // in English, for whoever helps
		v.add(`<details class="tech"><summary>`, v.t("details"), `</summary><p class="note">`, esc(general(n.detail)), `</p></details>`)
	}
	if n.print != "" && signedIn && !busy && n.key == "key_accepted" {
		v.add(`<p>`, v.t("key_not_mine"), `</p>`)
		v.form("/key-remove", "", "key_remove", "danger")
	}
	v.add(`</div>`)
}

// address is where the page is on the network the device is on, by number and by name, or "".
func address(net NetStatus) string {
	if net.Address == "" {
		return ""
	}
	at := "http://" + esc(net.Address)
	if len(net.Names) > 0 {
		at += "<br>http://" + esc(net.Names[len(net.Names)-1]) + ".local"
	}
	return at
}

// browser is said on the device's own network: the window a phone opens there by itself often cannot choose
// files.
func (v *view) browser(net NetStatus) {
	if net.State == NetAP {
		v.add(`<p class="note">`, v.t("browser"), ` http://`, apAddress, `</p>`)
	}
}

// outside is the page for somebody who has not signed in: why the device is here, and the way in.
func (s *Server) outside(v *view) {
	net := s.Conn.Status()
	v.add(`<div class="cards"><section><h2>`, v.t("state"), `</h2><p>`, v.t(string(s.why())), `</p><p class="note">`, v.t("intro"), `</p>`)
	if at := address(net); at != "" {
		v.add(`<dl>`)
		v.row("address", at)
		v.add(`</dl>`)
	}
	v.add(`</section><section><h2>`, v.t("sign_in"), `</h2>`)
	if s.password == "" {
		v.add(`<p>`, v.t("no_password"), `</p></section></div>`)
		return
	}
	v.add(`<form method="post" action="/login">`, v.field("password",
		`<input type="password" name="password" autocomplete="current-password" autocapitalize="none" required autofocus>`),
		`<button>`, v.t("sign_in"), `</button></form><p class="note">`, v.t("password_where"), `</p><p class="note">`, v.t("password_wait"), `</p>`)
	v.browser(net)
	v.add(`</section></div>`)
}

// step is something that can be done on the page, and stepNone that something else comes first.
type step int

const (
	stepNone step = iota
	stepRestart
	stepSystem
	stepBoot
	stepPrev
	stepSlot
	stepWifi
)

// firstStep is what to try first, with the page's one main button. It goes by what is broken, and by what
// works without the internet while there is none. other is the system that would start instead, if there is
// one that was fine the last time.
func (s *Server) firstStep(st state, net NetStatus, stored bool, other string) step {
	online := net.State != NetAP
	why := s.why()
	switch {
	case st.imageErr != nil && st.prevErr == nil:
		return stepPrev
	case st.imageErr != nil || why == ReasonNoPrev:
		if online {
			return stepBoot
		}
		return stepWifi
	case (why == ReasonTries || why == ReasonNoSystem) && stored:
		switch {
		case online:
			return stepSystem
		case other != "":
			return stepSlot
		}
		return stepWifi
	}
	return stepRestart
}

func (s *Server) inside(v *view, busy bool, waiting *waitingView, staged *Firmware, offer *Offer) {
	st, writing := s.partitions()
	net := s.Conn.Status()
	slots, storeErr := Slots(s.Guard.p)
	own, broken := s.Guard.ownKey()

	v.add(`<div class="cards">`)
	if waiting != nil {
		v.pressKey(*waiting, busy)
		// The page loads itself again while it waits, so it has nothing to type or pick. A normal start is
		// still there, behind the press.
		if !busy {
			if st.imageErr == nil {
				v.add(`<section class="wide"><p>`, v.t("key_restart"), `</p>`)
				v.form("/restart", "", "restart_go", "quiet")
				v.add(`</section>`)
			}
			s.state(v, st, writing, net, slots, own, storeErr)
			v.add(`</div>`)
			return
		}
	}
	if busy { // nothing else can be started, and what the page shows is changing
		s.state(v, st, writing, net, slots, own, storeErr)
		v.add(`</div>`)
		return
	}

	other, fine := "", ""
	for _, x := range slots {
		if x.There && !x.Active {
			if other = x.Name; x.State == "good" {
				fine = x.Name
			}
		}
	}
	first := stepNone
	switch {
	case staged != nil:
		s.waiting4install(v, *staged)
	case offer != nil:
		main := KindSystem
		if st.imageErr != nil || storeErr != nil {
			main = KindBoot
		}
		v.add(`<section class="wide"><h2>`, v.t("offer"), `</h2><dl>`)
		v.row("ready_version", esc(offer.Version))
		v.add(`</dl>`)
		v.ownWarning(offer.signer)
		v.add(`<p>`, v.t("offer_text"), `</p><div class="btns">`)
		for _, kind := range offer.Kinds {
			class := "quiet"
			if kind == main {
				class = ""
			}
			v.form("/offer", hidden("sum", offer.Sum)+hidden("kind", kind), "offer_"+kind, class)
		}
		v.form("/discard", "", "ready_no", "quiet")
		v.add(`</div></section>`)
	default:
		first = s.firstStep(st, net, storeErr == nil, fine)
		v.add(`<section class="wide"`)
		if first == stepWifi {
			v.add(` id="wifi"`)
		}
		v.add(`><h2>`, v.t("first"), `</h2>`)
		switch first {
		case stepSystem:
			v.add(`<p>`, v.t("first_system"), `</p>`)
			v.form("/fetch", hidden("kind", KindSystem), "fetch_system", "")
		case stepBoot:
			v.add(`<p>`, v.t("first_boot"), `</p>`)
			v.form("/fetch", hidden("kind", KindBoot), "fetch_boot", "")
		case stepPrev:
			v.add(`<p>`, v.t("first_prev"), `</p>`)
			v.putBack("")
		case stepSlot:
			v.add(`<p>`, v.t("first_slot"), `</p>`)
			v.change(fine, "")
		case stepWifi:
			v.add(`<p>`, v.t("first_wifi"), `</p>`)
			v.join(net, "")
		default:
			v.add(`<p>`, v.t("first_restart"), `</p>`)
			v.form("/restart", "", "restart_go", "")
		}
		v.add(`</section>`)
	}
	s.state(v, st, writing, net, slots, own, storeErr)

	v.add(`<h2 class="wide">`, v.t("more"), `</h2>`)
	v.firmware(net, storeErr == nil, first)
	if storeErr == nil { // or there is nowhere to keep one
		s.mu.Lock()
		pause := s.pauseUntil.Sub(s.now())
		s.mu.Unlock()
		v.keyCard(own, broken, pause)
	}
	small := 0 // cards that take half the width where there is room for two
	card := func(key string) {
		small++
		v.add(`<section><h2>`, v.t(key), `</h2>`)
	}
	if first != stepRestart {
		card("restart")
		v.add(`<p>`, v.t("restart_text"), `</p>`)
		if st.imageErr != nil {
			v.add(`<p class="warn">`, v.t("restart_no_image"), `</p>`)
		} else {
			v.form("/restart", "", "restart_go", "quiet")
		}
		v.add(`</section>`)
	}
	if storeErr == nil && first != stepPrev {
		card("prev")
		switch {
		case st.prevErr != nil:
			v.add(`<p>`, v.t("prev_none"), `</p>`)
		case st.prevSum == st.sum:
			v.add(`<p>`, v.t("prev_same"), `</p>`)
		default:
			v.add(`<p>`, v.t("prev_text"), ` <span class="note">`, esc(short(st.prevSum)), `</span></p>`)
			v.putBack("quiet")
		}
		v.add(`</section>`)
	}
	if other != "" && first != stepSlot {
		card("slots")
		v.add(`<p>`, v.t("slots_text"), `</p>`)
		v.change(other, "quiet")
		v.add(`</section>`)
	}
	if first != stepWifi {
		small++
		v.add(`<section id="wifi"><h2>`, v.t("wifi"), `</h2><p>`, v.t("wifi_text"), `</p>`)
		v.join(net, "quiet")
		v.add(`</section>`)
	}
	class := ""
	if small%2 == 0 {
		class = "wide" // nothing would be beside it
	}
	v.add(`<section class="`, class, `"><h2>`, v.t("log"), `</h2><p>`, v.t("log_text"), `</p><div class="btns"><a class="btn quiet" href="/log">`, v.t("log_go"), `</a>`)
	if !v.own {
		v.form("/logout", "", "sign_out", "quiet")
	}
	v.add(`</div></section></div>`)
}

// state is what the device has, and why it is here.
func (s *Server) state(v *view, st state, writing bool, net NetStatus, slots []Slot, own string, storeErr error) {
	v.add(`<section class="wide"><h2>`, v.t("state"), `</h2><p>`, v.t(string(s.why())), `</p><dl>`)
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
		where += `<br><span class="note">` + esc(net.SSID) + `</span>`
	}
	v.row("network", where)
	if at := address(net); at != "" {
		v.row("address", at)
	}
	if own != "" {
		v.row("key_row", v.t("key_counts")+`<br><code>`+esc(fingerprint(own))+`</code>`)
	}
	v.add(`</dl><p class="note">`, v.t("parts"), `</p></section>`)
}

// firmware is the card with every way to get firmware onto the device but the one that is offered first.
func (v *view) firmware(net NetStatus, stored bool, first step) {
	v.add(`<section class="wide"><h2>`, v.t("firmware"), `</h2><p>`, v.t("firmware_text"), `</p>`)
	off := ""
	if net.State == NetAP {
		v.add(`<p class="note">`, v.t("fetch_offline"), `</p><a class="jump" href="#wifi">`, v.t("wifi_jump"), `</a>`)
		off = " disabled"
	} else {
		v.add(`<div class="btns">`)
		if stored && first != stepSystem { // a system is loaded into the store
			v.form("/fetch", hidden("kind", KindSystem), "fetch_system", "quiet")
		}
		if first != stepBoot {
			v.form("/fetch", hidden("kind", KindBoot), "fetch_boot", "quiet")
		}
		v.add(`</div>`)
	}
	v.add(`<form method="post" action="/link">`, hidden("token", v.token),
		v.field("link", `<input type="url" name="url" placeholder="https://" maxlength="`+strconv.Itoa(maxLink)+`" autocomplete="off" required`+off+`>`),
		`<p class="note">`, v.t("link_text"), `</p><button class="quiet"`, off, `>`, v.t("link_go"), `</button></form>`,
		`<form method="post" action="/upload" enctype="multipart/form-data">`, hidden("token", v.token),
		v.field("upload", `<input type="file" name="files" multiple required>`),
		`<p class="note">`, v.t("upload_text"), `</p><p class="note">`, v.t("upload_wait"), `</p>`)
	v.browser(net)
	v.add(`<button class="quiet">`, v.t("upload_go"), `</button></form></section>`)
}

// putBack asks once more before the previous boot image is put back, which works without a script.
func (v *view) putBack(class string) {
	v.add(`<details><summary class="btn `, class, `">`, v.t("prev_go"), `</summary><p>`, v.t("prev_ask"), `</p>`)
	v.form("/restore-boot", "", "prev_yes", "danger")
	v.add(`</details>`)
}

// change is the button to the other system.
func (v *view) change(slot, class string) {
	v.add(`<form method="post" action="/slot">`, hidden("token", v.token), hidden("slot", slot),
		`<button class="`, class, `">`, v.t("slots_go"), " ", strings.ToUpper(esc(slot)), `</button></form>`)
}

// join is the form for another Wi-Fi network.
func (v *view) join(net NetStatus, class string) {
	if net.Failed != "" {
		v.add(`<p class="warn">`, v.t("wifi_failed"), " ", esc(net.Failed), `</p>`)
	}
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
	v.form("/wifi", fields.String(), "wifi_go", class)
}

// waiting4install is the last question before firmware that was checked is written.
func (s *Server) waiting4install(v *view, fw Firmware) {
	v.add(`<section class="wide"><h2>`, v.t("ready"), `</h2><dl>`)
	v.row("ready_kind", v.t("kind_"+fw.Kind))
	v.row("ready_version", esc(fw.Version))
	v.row("ready_size", fmt.Sprintf("%.1f MB", float64(fw.Size)/1e6))
	v.row("ready_sum", esc(short(fw.Sum)))
	v.add(`</dl>`)
	v.ownWarning(fw.signer)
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
