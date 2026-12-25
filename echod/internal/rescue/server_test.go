//go:build linux

package rescue

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// visit is a browser at a rescue page.
type visit struct {
	t   *testing.T
	s   *Server
	url string
	c   *http.Client
	out *bytes.Buffer
	air *air

	leave func() // closes the device's own network, for a browser on it (overOwn)
}

func visitor(t *testing.T, g *Guard) *visit {
	t.Helper()
	put(t, filepath.Join(g.p.Net, station, "address"), []byte("02:00:00:00:be:ef\n"))
	a := &air{t: t, networks: map[string]string{}, running: map[string]*fakeProc{}}
	out := &bytes.Buffer{}
	log := NewLog(out)
	log.Secret(sampleKey(0))
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	c := NewConnection(a, g, log, sampleKey(0))
	s := NewServer(g, c, a, log, sampleKey(0), ReasonTries)
	s.WrongPause = 0
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &visit{t: t, s: s, url: srv.URL, c: &http.Client{Jar: jar}, out: out, air: a}
}

// do sends a request as a browser on the page would, unless change says otherwise, and gives the answer.
func (v *visit) do(method, path, kind string, body io.Reader, change func(*http.Request)) (int, string) {
	v.t.Helper()
	r, err := http.NewRequestWithContext(v.t.Context(), method, v.url+path, body)
	if err != nil {
		v.t.Fatal(err)
	}
	if method == http.MethodPost {
		r.Header.Set("Origin", v.url)
		r.Header.Set("Content-Type", kind)
	}
	if change != nil {
		change(r)
	}
	resp, err := v.c.Do(r)
	if err != nil {
		v.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		v.t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func (v *visit) get(path string) string {
	_, b := v.do(http.MethodGet, path, "", nil, nil)
	return b
}

const formType = "application/x-www-form-urlencoded"

func (v *visit) post(path string, form url.Values) (int, string) {
	v.t.Helper()
	return v.do(http.MethodPost, path, formType, strings.NewReader(form.Encode()), nil)
}

var tokenRE = regexp.MustCompile(`name="token" value="([^"]+)"`)

func (v *visit) token() string {
	v.t.Helper()
	m := tokenRE.FindStringSubmatch(v.get("/"))
	if m == nil {
		v.t.Fatal("the page has no token")
	}
	return m[1]
}

func (v *visit) signIn() {
	v.t.Helper()
	if code, b := v.post("/login", url.Values{"password": {sampleKey(0)}}); code != 200 || !strings.Contains(b, "/logout") {
		v.t.Fatalf("signing in: %d", code)
	}
}

// send uploads a release's three files.
func (v *visit) send(token string, manifest, sig, file []byte) (int, string) {
	v.t.Helper()
	return v.sendAs(nil, token, manifest, sig, file)
}

func (v *visit) sendAs(change func(*http.Request), token string, manifest, sig, file []byte) (int, string) {
	v.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("token", token)
	for _, f := range []struct {
		name string
		b    []byte
	}{{"manifest.json", manifest}, {"manifest.json.sig", sig}, {"file", file}} {
		p, err := w.CreateFormFile("files", f.name)
		if err != nil {
			v.t.Fatal(err)
		}
		_, _ = p.Write(f.b)
	}
	_ = w.Close()
	return v.do(http.MethodPost, "/upload", w.FormDataContentType(), &b, change)
}

func (v *visit) idle() {
	v.t.Helper()
	waitFor(v.t, "the job to end", func() bool { return v.s.running() == "" })
}

// print is everything on the device a page could change.
func print(t *testing.T, g *Guard) string {
	t.Helper()
	var b strings.Builder
	root := filepath.Dir(filepath.Dir(g.p.Store))
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || strings.HasPrefix(path, g.p.Run) {
			return err
		}
		if d.Type().IsRegular() {
			x, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			b.WriteString(path + " " + sum(x) + "\n")
		} else {
			b.WriteString(path + "\n")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

var changes = []string{"/logout", "/wifi", "/fetch", "/link", "/offer", "/install", "/discard", "/restore-boot", "/slot", "/restart", "/upload", "/key", "/key-remove", "/key-cancel"}

// Every route that changes something is in changes: a new one has to be, or this fails.
func TestEveryChangeIsListed(t *testing.T) {
	tree, err := parser.ParseFile(token.NewFileSet(), "server.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	ast.Inspect(tree, func(n ast.Node) bool {
		if f, ok := n.(*ast.FuncDecl); ok && f.Name.Name != "Handler" {
			return false
		}
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			s = strings.TrimPrefix(s, "POST ")
			if len(s) > 1 && s[0] == '/' && s != "/login" {
				have[s] = true
			}
		}
		return true
	})
	for _, c := range changes {
		delete(have, c)
	}
	if len(have) > 0 {
		t.Errorf("routes without a test of their guards: %v", have)
	}
}

func TestNoChangeWithoutThePassword(t *testing.T) {
	g := setup{prev: true, trial: "sum"}.device(t)
	m, sig := testSigner(t).release(t, "v1.0.20", nil, newImage)
	v := visitor(t, g)
	before := print(t, g)
	form := url.Values{"token": {"x"}, "slot": {"b"}, "kind": {KindBoot}, "ssid": {"x"}, "key": {sampleKey(1)}}
	for _, path := range changes {
		var code int
		switch path {
		case "/upload":
			code, _ = v.send("x", m, sig, newImage)
		case "/key":
			code, _ = v.sendKey("x", []byte(releaseKey))
		default:
			code, _ = v.post(path, form)
		}
		if code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", path, code)
		}
	}
	if code, _ := v.do(http.MethodGet, "/log", "", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("the log without a session: %d", code)
	}

	// Signed in, but with the wrong token.
	v.signIn()
	for _, path := range changes {
		var code int
		switch path {
		case "/upload":
			code, _ = v.send("x", m, sig, newImage)
		case "/key":
			code, _ = v.sendKey("x", []byte(releaseKey))
		default:
			code, _ = v.post(path, form)
		}
		if code != http.StatusForbidden {
			t.Errorf("%s with a wrong token: %d", path, code)
		}
	}
	v.idle()
	if print(t, g) != before {
		t.Error("something changed")
	}
	if v.air.restarts != 0 {
		t.Error("it restarted")
	}
	// And by a link rather than a form.
	form.Set("token", v.token())
	for _, path := range changes {
		_, _ = v.do(http.MethodGet, path+"?"+form.Encode(), "", nil, nil)
	}
	v.idle()
	if print(t, g) != before || v.air.restarts != 0 {
		t.Error("a link changed something")
	}
}

func TestForeignPages(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	v.signIn()
	form := url.Values{"token": {v.token()}, "slot": {"b"}}
	before := print(t, g)
	for name, change := range map[string]func(*http.Request){
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "http://example.com") },
		"an origin that starts alike": func(r *http.Request) {
			r.Header.Set("Origin", v.url+".example.com")
		},
		"no known origin": func(r *http.Request) { r.Header.Set("Origin", "null") },
		"https":           func(r *http.Request) { r.Header.Set("Origin", strings.Replace(v.url, "http:", "https:", 1)) },
		"neither origin nor referer": func(r *http.Request) {
			r.Header.Del("Origin")
		},
		"another referer": func(r *http.Request) {
			r.Header.Del("Origin")
			r.Header.Set("Referer", "http://example.com/"+v.url)
		},
		"another host": func(r *http.Request) { r.Host = "example.com"; r.Header.Set("Origin", "http://example.com") },
	} {
		if code, _ := v.do(http.MethodPost, "/slot", formType, strings.NewReader(form.Encode()), change); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	v.idle()
	if print(t, g) != before {
		t.Error("something changed")
	}
	// A browser that sends only a referer is let through.
	code, _ := v.do(http.MethodPost, "/slot", formType, strings.NewReader(form.Encode()), func(r *http.Request) {
		r.Header.Del("Origin")
		r.Header.Set("Referer", v.url+"/")
	})
	v.idle()
	if slots, _ := Slots(g.p); code != 200 || !slots[1].Active {
		t.Errorf("with a referer: %d", code)
	}
	// Any other name for the device leads to its address and shows nothing.
	v.c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, v.url+"/generate_204", nil)
	r.Host = "connectivity.example.com"
	resp, err := v.c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != v.url+"/" {
		t.Errorf("another name: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestThrottle(t *testing.T) {
	v := visitor(t, device(t))
	now := time.Now()
	var mu sync.Mutex
	v.s.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	pass := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	try := func(p string) int { code, _ := v.post("/login", url.Values{"password": {p}}); return code }

	for i := range freeMisses {
		if code := try("wrong"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i+1, code)
		}
	}
	if code := try(sampleKey(0)); code != http.StatusTooManyRequests {
		t.Errorf("the right one right after: %d", code)
	}
	wait := firstWait
	for range 8 {
		pass(wait - time.Second)
		if code := try("wrong"); code != http.StatusTooManyRequests {
			t.Errorf("a second before %v: %d", wait, code)
		}
		pass(2 * time.Second)
		if code := try("wrong"); code != http.StatusUnauthorized {
			t.Errorf("after %v: %d", wait, code)
		}
		wait = min(2*wait, longestWait)
	}
	pass(longestWait + time.Second)
	if code := try(sampleKey(0)); code != http.StatusOK {
		t.Errorf("the right one at last: %d", code)
	}
	// A session ends by itself.
	if !strings.Contains(v.get("/"), "/restart") {
		t.Error("not signed in")
	}
	pass(sessionFor + time.Second)
	if strings.Contains(v.get("/"), "/restart") {
		t.Error("the session goes on")
	}
}

// Attempts from many addresses are no faster than from one: they wait for each other.
// guess tries a password from an address, without a browser in between.
func (v *visit) guess(from, password string) (int, string) {
	v.t.Helper()
	const self = "192.0.2.7"
	r := httptest.NewRequest(http.MethodPost, "http://"+self+"/login", strings.NewReader(url.Values{"password": {password}}.Encode()))
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(&net.TCPAddr{IP: net.ParseIP(self), Port: 80})))
	r.RemoteAddr = from + ":4000"
	r.Header.Set("Content-Type", formType)
	r.Header.Set("Origin", "http://"+self)
	w := httptest.NewRecorder()
	v.s.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// Somebody who guesses is slowed down, by address and all together, and the owner gets in all the same.
func TestGuessersDoNotLockTheOwnerOut(t *testing.T) {
	v := visitor(t, device(t))
	now := time.Now()
	v.s.now = func() time.Time { return now }
	const owner = "198.51.100.1"

	// Many at the same time are no more than one after the other.
	var wg sync.WaitGroup
	var mu sync.Mutex
	tried := 0
	for range 30 {
		wg.Go(func() {
			if code, _ := v.guess("203.0.113.1", "wrong"); code == http.StatusUnauthorized {
				mu.Lock()
				tried++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if tried != freeMisses {
		t.Errorf("%d attempts at once", tried)
	}
	code, b := v.guess("203.0.113.1", sampleKey(0))
	if code != http.StatusTooManyRequests || !strings.Contains(b, say(en, "err_wait")+" 30 s.") {
		t.Errorf("an address that has to wait: %d, and the page does not say how long", code)
	}
	if code, _ := v.guess(owner, sampleKey(0)); code != http.StatusSeeOther {
		t.Errorf("the owner beside it: %d", code)
	}

	// A whole network of them, for an hour: as many attempts as the limit has, and nobody is forgotten.
	tried = 0
	for range 60 * 6 {
		now = now.Add(10 * time.Second)
		for i := range 25 {
			if code, _ := v.guess(fmt.Sprintf("203.0.113.%d", 1+i*10), "wrong"); code == http.StatusUnauthorized {
				tried++
			}
		}
		// Only while all of them are new may the owner have to press the button again.
		for waited := 0; ; waited++ {
			code, _ := v.guess(owner, sampleKey(0))
			if code == http.StatusSeeOther {
				break
			}
			if waited == 3 || tried > 25 {
				t.Fatalf("the owner after %d attempts: %d", tried, code)
			}
			now = now.Add(allPause)
		}
	}
	if tried > 25*15 {
		t.Errorf("%d attempts in an hour", tried)
	}
	now = now.Add(time.Minute)
	for i := range 600 { // each with an address of its own
		v.guess(fmt.Sprintf("198.18.%d.%d", i/250, i%250), "wrong")
	}
	if code, b := v.guess("198.18.9.9", sampleKey(0)); code != http.StatusTooManyRequests || !strings.Contains(b, say(en, "err_wait_all")) {
		t.Errorf("past the limit for all: %d", code)
	}
	v.s.mu.Lock()
	m := v.s.wrong["203.0.113.1"]
	v.s.mu.Unlock()
	if m == nil || m.n < freeMisses {
		t.Error("the addresses before were forgotten")
	}
	now = now.Add(2 * allPause)
	if code, _ := v.guess(owner, sampleKey(0)); code != http.StatusSeeOther {
		t.Errorf("the owner a moment later: %d", code)
	}
	for i := range maxAddresses + 50 {
		v.s.mu.Lock()
		v.s.forgetOne()
		v.s.wrong[fmt.Sprint(i)] = &misses{last: now}
		v.s.mu.Unlock()
	}
	if len(v.s.wrong) > maxAddresses {
		t.Errorf("%d addresses are remembered", len(v.s.wrong))
	}
}

// A form that never arrives whole keeps nobody waiting.
func TestSlowFormHoldsNobodyUp(t *testing.T) {
	v := visitor(t, device(t))
	host := strings.TrimPrefix(v.url, "http://")
	c, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "POST /login HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nContent-Type: %s\r\nContent-Length: 30\r\n\r\npass", host, v.url, formType)
	time.Sleep(50 * time.Millisecond)
	v.signIn()
}

func TestUploadAndInstall(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	m, sig := testSigner(t).release(t, "v1.0.20", system(t), newImage)
	v.signIn()
	token := v.token()

	bad := bytes.Clone(newImage)
	bad[5000] ^= 1
	if _, b := v.send(token, m, sig, bad); !strings.Contains(b, say(en, "err_file")) {
		t.Error("a changed file was not refused")
	}
	if _, b := v.send(token, m, append([]byte("AAAA"), sig...), newImage); !strings.Contains(b, say(en, "err_manifest")) {
		t.Error("a wrong signature was not refused")
	}
	_, b := v.send(token, m, sig, newImage)
	if !strings.Contains(b, say(en, "ready")) || !strings.Contains(b, "v1.0.20") || inRecovery(t, g.p) != sum(oldImage) {
		t.Fatal("the good one does not wait to be installed")
	}
	if code, _ := v.post("/install", url.Values{"token": {token}, "sum": {sum(oldImage)}}); code != http.StatusConflict {
		t.Errorf("another one than shown: %d", code)
	}
	v.post("/install", url.Values{"token": {token}, "sum": {sum(newImage)}})
	v.idle()
	if inRecovery(t, g.p) != sum(newImage) || !strings.Contains(v.get("/"), say(en, "done_boot")) {
		t.Error("the image was not installed")
	}
	v.post("/restore-boot", url.Values{"token": {token}})
	v.idle()
	if inRecovery(t, g.p) != sum(oldImage) {
		t.Error("the previous image was not put back")
	}

	v.send(token, m, sig, system(t))
	v.post("/install", url.Values{"token": {token}, "sum": {sum(system(t))}})
	v.idle()
	if slots, _ := Slots(g.p); slots[1].State != "trial 2" || !slots[1].Active {
		t.Errorf("slots %+v", slots)
	}

	v.send(token, m, sig, newImage)
	v.post("/discard", url.Values{"token": {token}})
	if exists(filepath.Join(g.p.Store, stageName)) || strings.Contains(v.get("/"), say(en, "ready_go")+"</button>") {
		t.Error("a discarded file is still there")
	}

	setMisc(t, g.p, 4, "")
	if _, b := v.post("/restart", url.Values{"token": {token}}); !strings.Contains(b, "restarting") {
		t.Error("the restart is not announced")
	}
	waitFor(t, "the restart", func() bool { v.air.mu.Lock(); defer v.air.mu.Unlock(); return v.air.restarts == 1 })
	if m := readMisc(t, g.p); m != (Misc{Message: messageBoot}) {
		t.Errorf("misc = %+v", m)
	}
}

func TestOneThingAtATime(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	v.signIn()
	token := v.token()
	if !v.s.begin("install") {
		t.Fatal("busy at the start")
	}
	before := print(t, g)
	for _, path := range []string{"/wifi", "/fetch", "/restore-boot", "/slot", "/restart", "/discard"} {
		form := url.Values{"token": {token}, "slot": {"b"}, "kind": {KindBoot}, "ssid": {"x"}}
		if code, _ := v.post(path, form); code != http.StatusConflict {
			t.Errorf("%s while installing: %d", path, code)
		}
	}
	if print(t, g) != before {
		t.Error("something changed")
	}
	v.s.end("done_slot", nil)
}

func TestRestartRefusedWithoutAnImage(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	v.signIn()
	token := v.token()
	partition(t, g.p.Recovery, partSize, nil)
	_, b := v.post("/restart", url.Values{"token": {token}})
	if v.air.restarts != 0 || !strings.Contains(b, say(en, "restart_no_image")) || readMisc(t, g.p).Message != "" {
		t.Error("it restarts into nothing")
	}
}

func TestNoSecretsOnThePage(t *testing.T) {
	g := device(t)
	home := Network{"Example Home", sampleKey(1)}
	put(t, filepath.Join(g.p.Data, dataWifi), []byte(configFor("/run/wpa", savedOf(home))))
	v := visitor(t, g)
	v.s.Conn.known()
	outside := v.get("/")
	v.post("/login", url.Values{"password": {"sample-wrong"}})
	v.signIn()
	v.post("/wifi", url.Values{"token": {v.token()}, "other": {"New"}, "key": {sampleKey(2)}})
	slog.Error("a careless line", "key", sampleKey(2), "psk", pskOf(home.SSID, home.Password), "own", sampleKey(0))
	inside, log := v.get("/"), v.get("/log")
	v.s.Log.mu.Lock()
	defer v.s.Log.mu.Unlock()
	for where, text := range map[string]string{"the page outside": outside, "the page": inside, "the log": log, "the output": v.out.String()} {
		for _, secret := range []string{sampleKey(0), home.Password, pskOf(home.SSID, home.Password), sampleKey(2), pskOf("New", sampleKey(2))} {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %q", where, secret)
			}
		}
	}
	if strings.Contains(log, home.SSID) || !strings.Contains(log, "a careless line") {
		t.Errorf("the log %q", log)
	}
	for _, s := range []string{home.SSID, "v1.0.10", short(sum(oldImage))} {
		if strings.Contains(outside, s) {
			t.Errorf("the page tells %q to anybody", s)
		}
	}
}

func TestNoPasswordNoChange(t *testing.T) {
	v := visitor(t, device(t))
	v.s.password = ""
	for _, p := range []string{"", sampleKey(0)} {
		if code, _ := v.post("/login", url.Values{"password": {p}}); code != http.StatusForbidden {
			t.Errorf("signed in with %q: %d", p, code)
		}
	}
	if strings.Contains(v.get("/"), `type="password"`) {
		t.Error("the page asks for a password it does not have")
	}
}

func TestReadPassword(t *testing.T) {
	g := device(t)
	if got := ReadPassword(g.p); got != "" {
		t.Errorf("%q from nowhere", got)
	}
	put(t, filepath.Join(g.p.Data, dataPassword), []byte(sampleKey(1)+"\n"))
	if got := ReadPassword(g.p); got != sampleKey(1) {
		t.Errorf("from userdata: %q", got)
	}
	put(t, g.p.Password, []byte(sampleKey(2)+"\n"))
	if got := ReadPassword(g.p); got != sampleKey(2) {
		t.Errorf("the image's own: %q", got)
	}
	put(t, g.p.Password, []byte("short\n"))
	if got := ReadPassword(g.p); got != sampleKey(1) {
		t.Errorf("one too short: %q", got)
	}
}

func TestLanguage(t *testing.T) {
	for accept, want := range map[string]int{
		"": en, "de": de, "de-AT,de;q=0.9,en;q=0.8": de, "en-US,en;q=0.9,de;q=0.8": en, "fr,de;q=0.5": de, "fr": en, "deutsch": en,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept-Language", accept)
		if got := langOf(r); got != want {
			t.Errorf("%q: %d", accept, got)
		}
	}
	v := visitor(t, device(t))
	if b := v.get("/?lang=de"); !strings.Contains(b, `<html lang="de">`) || !strings.Contains(b, say(de, "sign_in")) {
		t.Error("the page does not change to German")
	}
}

// Every key the code uses has its words in both languages, and every word is used. What the code puts
// together at run time is put together here as well.
func TestWords(t *testing.T) {
	used := map[string]bool{}
	for _, k := range []string{"slot_good", "slot_trial", "slot_bad", "slot_none", "kind_system", "kind_boot", "ready_system", "ready_boot", "offer_system", "offer_boot"} {
		used[k] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "words.go" {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if s, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING {
					used[s] = true
				}
			case *ast.CallExpr:
				f, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || len(n.Args) == 0 {
					return true
				}
				key := ""
				for i, a := range n.Args {
					if l, ok := a.(*ast.BasicLit); ok && l.Kind == token.STRING {
						s, _ := strconv.Unquote(l.Value)
						switch {
						case f.Sel.Name == "t" && i == 0, f.Sel.Name == "field" && i == 0, f.Sel.Name == "row" && i == 0, f.Sel.Name == "form" && i == 2, f.Sel.Name == "refuse" && i == 3:
							key = s
						case f.Sel.Name == "begin" && i == 0, f.Sel.Name == "run" && i == 2:
							// A job has a sentence while it runs and one for when it fails.
							used["job_"+s], used["err_"+s] = true, true
						}
					}
				}
				if _, there := words[key]; key != "" && !there {
					t.Errorf("%s: no words for %q", file, key)
				}
			}
			return true
		})
	}
	for k, w := range words {
		if w[en] == "" || w[de] == "" {
			t.Errorf("%q is missing a language", k)
		}
		if !used[k] {
			t.Errorf("%q is not used", k)
		}
	}
	for _, r := range []Reason{ReasonAsked, ReasonTries, ReasonNoSystem, ReasonNoImage, ReasonUnread, ReasonNoPrev, ReasonMisc, ReasonWrite} {
		if _, ok := words[string(r)]; !ok {
			t.Errorf("no words for %q", r)
		}
	}
	for _, j := range []string{"upload", "fetch", "install", "restore", "slot"} {
		for _, k := range []string{"job_" + j, "err_" + j} {
			if _, ok := words[k]; !ok {
				t.Errorf("no words for %q", k)
			}
		}
	}
}

// The page names no product: this system starts whatever firmware the device has. That holds for its words, and
// for what comes from elsewhere, a system's release line or an error with a path in it.
func TestPageNamesNoProduct(t *testing.T) {
	const product = "techo5"
	for k, w := range words {
		for _, text := range w {
			if strings.Contains(strings.ToLower(text), product) {
				t.Errorf("%s: %q", k, text)
			}
		}
	}

	g := device(t)
	put(t, filepath.Join(g.p.Store, "slots/a/etc/techo5-release"), []byte("techo5 v1.0.114.1_test-2 radar\n"))
	put(t, filepath.Join(g.p.Store, "slots/b/etc/techo5-release"), []byte("TECHO5 homemade\n"))
	v := visitor(t, g)
	look := func(name string, want ...string) {
		t.Helper()
		for _, lang := range []string{"en", "de"} {
			_, b := v.do(http.MethodGet, "/", "", nil, func(r *http.Request) { r.Header.Set("Accept-Language", lang) })
			if at := strings.Index(strings.ToLower(b), product); at >= 0 {
				t.Errorf("%s, %s: ...%s", name, lang, b[max(0, at-60):min(len(b), at+60)])
			}
			for _, w := range want {
				if !strings.Contains(b, w) {
					t.Errorf("%s, %s: no %q", name, lang, w)
				}
			}
		}
	}
	look("signed out")
	v.signIn()
	look("signed in", `<span class="note">v1.0.114.1_test-2</span>`, `<span class="note">homemade</span>`)

	v.s.begin("install")
	look("at work")
	v.s.end("", fmt.Errorf("open /store/techo5/slots/a: %w", os.ErrPermission))
	look("a failure", `<p class="note">open permission denied</p>`)
	if !strings.Contains(v.get("/log"), "/store/techo5/slots/a") {
		t.Error("the log lacks the path of the failure")
	}

	key := testSigner(t)
	m, sig := key.release(t, "v1.0.20", nil, newImage)
	v.send(v.token(), m, sig, newImage)
	look("waiting to be installed", "v1.0.20")

	partition(t, g.p.Recovery, partSize, nil)
	v.s.begin("restart")
	v.s.end("", g.Again())
	look("no normal start", "a normal start is not possible")
}

// Text from outside, a network's name or a system's release line, does not become part of the page.
func TestPageEscapes(t *testing.T) {
	g := device(t)
	evil := `"><script>alert(1)</script>`
	put(t, filepath.Join(g.p.Store, "slots/a/etc/techo5-release"), []byte(evil))
	v := visitor(t, g)
	v.s.Conn.update(func(s *NetStatus) { s.Found, s.Failed, s.SSID = []Found{{SSID: evil}}, evil, evil })
	v.signIn()
	if b := v.get("/"); strings.Contains(b, "<script") || strings.Count(b, "&lt;script&gt;") < 4 {
		t.Error("the page takes in markup")
	}
}

func TestSweep(t *testing.T) {
	g := device(t)
	for _, dir := range []string{g.p.Store, g.p.Run} {
		left := []string{"rescue-upload", "rescue-prev", "rescue-system", "rescue-boot", "rescue-system.0123456789abcdef.part", "rescue-boot.0123456789abcdef.part"}
		for _, name := range left {
			put(t, filepath.Join(dir, incoming, name), []byte("half"))
		}
		others := []string{"daemon", "daemon.part", "rescue-wifi.conf"}
		for _, name := range others {
			put(t, filepath.Join(dir, incoming, name), []byte("its own"))
		}
		g.Sweep()
		for _, name := range left {
			if exists(filepath.Join(dir, incoming, name)) {
				t.Errorf("%s is still in %s", name, dir)
			}
		}
		for _, name := range others {
			if !exists(filepath.Join(dir, incoming, name)) {
				t.Errorf("%s is gone from %s", name, dir)
			}
		}
	}
}

// TestServe runs the whole program's part against files, as serve --root does.
func TestServe(t *testing.T) {
	g := device(t)
	log := NewLog(io.Discard)
	s := NewServer(g, NewConnection(Nowhere{}, g, log, sampleKey(0)), Nowhere{}, log, sampleKey(0), Why(g.p))
	if s.Reason != ReasonWrite {
		t.Errorf("reason %q for a device decide would have sent back", s.Reason)
	}
	if err := s.Serve(t.Context(), "256.0.0.1:0"); err == nil {
		t.Error("it serves on an address that is none")
	}
	if got := fmt.Sprint(Verdict(ExitStay, ReasonTries, nil)); !strings.Contains(got, "why_tries") {
		t.Errorf("verdict %q", got)
	}
}
