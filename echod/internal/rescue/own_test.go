//go:build linux

package rescue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// overOwn is another browser at the same page, on the device's own network. v.leave closes that network.
func (v *visit) overOwn() *visit {
	v.t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		v.t.Fatal(err)
	}
	n := *v
	n.leave = v.s.serveOwn(l)
	v.t.Cleanup(n.leave)
	jar, err := cookiejar.New(nil)
	if err != nil {
		v.t.Fatal(err)
	}
	n.url, n.c = "http://"+l.Addr().String(), &http.Client{Jar: jar}
	return &n
}

// cookie is the session a browser has.
func (v *visit) cookie() string {
	v.t.Helper()
	at, err := url.Parse(v.url)
	if err != nil {
		v.t.Fatal(err)
	}
	for _, c := range v.c.Jar.Cookies(at) {
		if c.Name == cookieName {
			return c.Value
		}
	}
	v.t.Fatal("the browser has no session")
	return ""
}

// with sends a session of another browser's instead of its own.
func with(session string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName, Value: session}) }
}

// bare is the same place without the browser's cookies.
func (v *visit) bare() *visit {
	n := *v
	n.c = &http.Client{Transport: v.c.Transport}
	return &n
}

const passwordField = `name="password"`

// On the device's own network the page is there at once, in both languages and without a word about signing in
// or out. On a known one it asks for the password.
func TestOwnNetworkNeedsNoSignIn(t *testing.T) {
	g := device(t)
	home := visitor(t, g)
	own := home.overOwn()
	for lang, code := range []string{en: "en", de: "de"} {
		in := func(r *http.Request) { r.Header.Set("Accept-Language", code) }
		if _, b := home.do(http.MethodGet, "/", "", nil, in); !strings.Contains(b, passwordField) || strings.Contains(b, "/restart") {
			t.Errorf("%s: a known network has the page without the password", code)
		}
		_, b := own.do(http.MethodGet, "/", "", nil, in)
		if strings.Contains(b, passwordField) || !strings.Contains(b, `action="/restart"`) {
			t.Errorf("%s: the device's own network asks for the password", code)
		}
		for _, key := range []string{"sign_in", "sign_out", "sign_in_first", "password", "password_where"} {
			if strings.Contains(b, esc(say(lang, key))) {
				t.Errorf("%s: it says %s", code, key)
			}
		}
		if strings.Contains(b, "/logout") || strings.Contains(b, "/login") {
			t.Errorf("%s: it has a form to sign in or out", code)
		}
	}

	// A change works, with nothing typed.
	if code, _ := own.post("/slot", url.Values{"token": {own.token()}, "slot": {"b"}}); code != http.StatusOK {
		t.Errorf("a change: %d", code)
	}
	own.idle()
	if slots, _ := Slots(g.p); !slots[1].Active {
		t.Error("the change was not made")
	}
	if code, _ := own.do(http.MethodGet, "/log", "", nil, nil); code != http.StatusOK {
		t.Errorf("the log: %d", code)
	}
	// Trying passwords there tells nothing and signs nobody in elsewhere.
	if code, b := own.post("/login", url.Values{"password": {"wrong"}}); code != http.StatusOK || strings.Contains(b, passwordField) || len(home.s.wrong) != 0 {
		t.Errorf("a password sent there: %d", code)
	}
}

// Session, token, Origin and Host count on the device's own network as on any other.
func TestOwnNetworkKeepsItsGuards(t *testing.T) {
	g := setup{prev: true, trial: "sum"}.device(t)
	m, sig := testSigner(t).release(t, "v1.0.20", nil, newImage)
	own := visitor(t, g).overOwn()
	token := own.token()
	before := print(t, g)
	form := url.Values{"token": {token}, "slot": {"b"}, "kind": {KindBoot}, "ssid": {"x"}, "key": {sampleKey(1)}}
	wrong := url.Values{"token": {"x"}, "slot": {"b"}, "kind": {KindBoot}, "ssid": {"x"}, "key": {sampleKey(1)}}
	for _, path := range changes {
		send := func(v *visit, form url.Values, change func(*http.Request)) (int, string) {
			switch path {
			case "/upload":
				return v.sendAs(change, form.Get("token"), m, sig, newImage)
			case "/key":
				return v.sendKeyAs(change, form.Get("token"), []byte(sampleOwnKey))
			}
			return v.do(http.MethodPost, path, formType, strings.NewReader(form.Encode()), change)
		}
		if code, b := send(own.bare(), form, nil); code != http.StatusUnauthorized || !strings.Contains(b, esc(say(en, "err_token"))) || strings.Contains(b, esc(say(en, "sign_in_first"))) {
			t.Errorf("%s without a session: %d", path, code)
		}
		if code, _ := send(own, wrong, nil); code != http.StatusForbidden {
			t.Errorf("%s with a wrong token: %d", path, code)
		}
		if code, _ := send(own, form, func(r *http.Request) { r.Header.Set("Origin", "http://example.com") }); code != http.StatusForbidden {
			t.Errorf("%s from another origin: %d", path, code)
		}
		if code, _ := send(own, form, func(r *http.Request) { r.Header.Del("Origin") }); code != http.StatusForbidden {
			t.Errorf("%s from nowhere: %d", path, code)
		}
		if code, _ := send(own, form, func(r *http.Request) {
			r.Host = "example.com"
			r.Header.Set("Origin", "http://example.com")
		}); code != http.StatusForbidden {
			t.Errorf("%s under another name: %d", path, code)
		}
	}
	own.idle()
	if print(t, g) != before || own.air.restarts != 0 {
		t.Error("something changed")
	}

	// Another name leads to the address and starts no session.
	had, plain := own.sessions(), own.bare()
	plain.c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if code, b := plain.do(http.MethodGet, "/", "", nil, func(r *http.Request) { r.Host = "example.com" }); code != http.StatusFound || strings.Contains(b, "token") || own.sessions() != had {
		t.Errorf("another name: %d", code)
	}
}

// A session is good for the way it was made and no other, and one of the device's own network ends with it.
func TestSessionsStayOnTheirNetwork(t *testing.T) {
	g := device(t)
	home := visitor(t, g)
	home.signIn()
	own := home.overOwn()
	ownToken, homeToken := own.token(), home.token()
	before := print(t, g)
	try := func(name string, at *visit, session, token string) {
		t.Helper()
		form := url.Values{"token": {token}, "slot": {"b"}}
		if code, _ := at.bare().do(http.MethodPost, "/slot", formType, strings.NewReader(form.Encode()), with(session)); code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, code)
		}
		at.idle()
		if print(t, g) != before {
			t.Errorf("%s: something changed", name)
		}
	}
	first := own.cookie()
	try("the own network's session on a known one", home, first, ownToken)
	if _, b := home.bare().do(http.MethodGet, "/", "", nil, with(first)); !strings.Contains(b, passwordField) {
		t.Error("the own network's session opens the page on a known one")
	}
	try("a known network's session on the own one", own, home.cookie(), homeToken)
	if own.token() != ownToken || home.token() != homeToken {
		t.Error("a session was lost over it")
	}

	own.leave()
	if _, err := own.c.Get(own.url); err == nil {
		t.Error("the page is still on the network that closed")
	}
	try("a session of the network that closed", home, first, ownToken)
	try("a session of the network that closed, on the next", home.overOwn(), first, ownToken)
	if home.token() != homeToken {
		t.Error("the known network's session ended as well")
	}
}

// A phone that looks at the page over and over without a cookie pushes out no session but its own network's,
// and not the one in use.
func TestManySessions(t *testing.T) {
	home := visitor(t, device(t))
	begun, asked := time.Now(), atomic.Int64{}
	home.s.now = func() time.Time { return begun.Add(time.Duration(asked.Add(1)) * time.Millisecond) }
	home.signIn()
	homeToken := home.token()
	own := home.overOwn()
	token := own.token()
	for range 3 * maxSessions {
		own.bare().get("/")
		if own.token() != token {
			t.Fatal("the session in use is gone")
		}
	}
	if home.token() != homeToken {
		t.Error("the known network's session is gone")
	}
	if n := home.sessions(); n != 1+maxSessions {
		t.Errorf("%d sessions", n)
	}
}

// sessions is how many the page keeps.
func (v *visit) sessions() int {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	return len(v.s.sessions)
}

// The page opens without the password only where the network has the same one.
func TestOwnPageNeedsTheNetworksPassword(t *testing.T) {
	for name, p := range map[string][2]string{"none": {"", ""}, "another": {sampleKey(0), sampleKey(1)}, "an open network": {sampleKey(0), ""}} {
		v := visitor(t, device(t))
		v.s.password, v.s.Conn.Password = p[0], p[1]
		if _, err := v.s.openOwn(t.Context()); err == nil || !strings.Contains(err.Error(), "not the page's") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The page is on the device's own network for as long as that is open, and without it the network opens still.
func TestOwnNetworkHasThePage(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, out := wifiDevice(t, home)
	steps := make(chan string, 9)
	c.Page = func(context.Context) (func(), error) {
		if c.Status().State == NetAP {
			t.Error("the network was open before the page was there")
		}
		steps <- "up"
		return func() { steps <- "down " + strconv.FormatBool(a.tellable()) }, nil
	}
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	a.add(home)
	waitFor(t, "the known network", netIs(c, NetHome))
	if up, down := <-steps, <-steps; up != "up" || down != "down true" {
		t.Errorf("the page went %q, %q", up, down)
	}
	logged := func(text string) bool {
		c.Log.mu.Lock()
		defer c.Log.mu.Unlock()
		return strings.Contains(out.String(), text)
	}
	if logged("as well") {
		t.Error("it logged a failure")
	}

	c, _, out = wifiDevice(t)
	c.Page = func(context.Context) (func(), error) { return nil, errors.New("no such device") }
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	if !logged("no such device") {
		t.Error("the log does not say so")
	}
}

// tellable is whether the access point is up.
func (a *air) tellable() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running["wpa_supplicant "+ap] != nil
}

// place is a machine with a network of its own: a thread in another network namespace.
type place chan func()

func newPlace(t *testing.T) (place, int) {
	t.Helper()
	p, ready := make(place), make(chan error)
	tid := 0
	go func() {
		runtime.LockOSThread() // and never unlocked: the thread ends with this
		tid = unix.Gettid()
		err := unix.Unshare(unix.CLONE_NEWNET)
		ready <- err
		if err != nil {
			return
		}
		for f := range p {
			f()
		}
	}()
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(p) })
	return p, tid
}

func (p place) do(f func()) {
	done := make(chan struct{})
	p <- func() { defer close(done); f() }
	<-done
}

// ip runs one ip command for each line.
func ip(t *testing.T, lines string) {
	t.Helper()
	for line := range strings.Lines(lines) {
		if f := strings.Fields(line); len(f) > 0 {
			if out, err := exec.Command("ip", f...).CombinedOutput(); err != nil {
				t.Errorf("ip %s: %v: %s", strings.TrimSpace(line), err, out)
			}
		}
	}
}

// client is a browser in that place, for the page at an address, sending from another if there is one.
func (p place) client(t *testing.T, v *visit, address, from string) *visit {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	if from != "" {
		d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(from)}
	}
	n := *v
	n.url = "http://" + address
	n.c = &http.Client{Jar: jar, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (c net.Conn, err error) {
			p.do(func() { c, err = d.DialContext(ctx, "tcp4", addr) })
			return c, err
		},
	}}
	return &n
}

const inNamespace = "RESCUE_TEST_IN_NAMESPACE"

// TestOnlyTheInterfaceCounts runs the whole program with the device's two interfaces, a phone on its own
// network and a computer on the other one, each a network namespace. The computer sends to the page's address
// on the device's own network, also from an address of that network, and is asked for the password.
func TestOnlyTheInterfaceCounts(t *testing.T) {
	if os.Getenv(inNamespace) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOnlyTheInterfaceCounts$", "-test.v")
		cmd.Env = append(os.Environ(), inNamespace+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
			UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}},
		}
		out, err := cmd.CombinedOutput()
		switch {
		case err != nil && len(out) == 0:
			t.Skipf("no network namespace here: %v", err)
		case err != nil:
			t.Fatalf("%v\n%s", err, out)
		case bytes.Contains(out, []byte("--- SKIP")):
			t.Skipf("%s", out)
		case !bytes.Contains(out, []byte("--- PASS: TestOnlyTheInterfaceCounts")):
			t.Fatalf("it did not run:\n%s", out)
		}
		return
	}

	if out, err := exec.Command("ip", "link", "add", ap, "type", "veth", "peer", "name", "phone0").CombinedOutput(); err != nil {
		t.Skipf("no interfaces can be made here: %v: %s", err, out)
	}
	phone, phoneTid := newPlace(t)
	computer, computerTid := newPlace(t)
	ip(t, fmt.Sprintf(`
		link add %s type veth peer name home0
		link set phone0 netns %d
		link set home0 netns %d
		link set lo up
		addr add %s/24 dev %s
		link set %s up
		addr add 192.0.2.20/24 dev %s
		link set %s up
		route add 192.168.77.66 dev %s`, station, phoneTid, computerTid, apAddress, ap, ap, station, station, station))
	phone.do(func() { ip(t, "addr add 192.168.77.5/24 dev phone0\nlink set phone0 up") })
	computer.do(func() {
		ip(t, `addr add 192.0.2.30/24 dev home0
			addr add 192.168.77.66/32 dev home0
			link set home0 up
			route add 192.168.77.1 via 192.0.2.20`)
	})
	if t.Failed() {
		return
	}

	g := device(t)
	v := visitor(t, g)
	put(t, filepath.Join(g.p.Net, ap, "address"), []byte("02:00:00:00:be:f0\n"))
	c := v.s.Conn
	c.JoinFor, c.APFor, c.APStart, c.Poll = 50*time.Millisecond, time.Hour, time.Second, 2*time.Millisecond
	c.Serve = func(ctx context.Context) error { <-ctx.Done(); return nil }
	c.Announce = func(ctx context.Context, _, _ string, _ func([]string)) error { <-ctx.Done(); return nil }
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- v.s.Serve(ctx, ":80") }()
	defer func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	}()
	waitFor(t, "the device's own network", netIs(c, NetAP))

	onPhone := phone.client(t, v, apAddress, "")
	if b := onPhone.get("/"); strings.Contains(b, passwordField) {
		t.Fatal("the phone on the device's own network is asked for the password")
	}
	token, session := onPhone.token(), onPhone.cookie()
	before := print(t, g)
	for name, at := range map[string]*visit{
		"at its own address":                    computer.client(t, v, "192.0.2.20", ""),
		"at the own network's address":          computer.client(t, v, apAddress, ""),
		"at and from the own network's address": computer.client(t, v, apAddress, "192.168.77.66"),
	} {
		if b := at.get("/"); !strings.Contains(b, passwordField) || strings.Contains(b, `name="token"`) {
			t.Errorf("a computer on another network, %s, is not asked for the password", name)
		}
		if _, b := at.do(http.MethodGet, "/", "", nil, with(session)); !strings.Contains(b, passwordField) {
			t.Errorf("%s: the phone's session opens the page", name)
		}
		form := url.Values{"token": {token}, "slot": {"b"}}
		if code, _ := at.do(http.MethodPost, "/slot", formType, strings.NewReader(form.Encode()), with(session)); code != http.StatusUnauthorized {
			t.Errorf("%s: a change with the phone's session: %d", name, code)
		}
	}
	v.idle()
	if print(t, g) != before {
		t.Error("something changed")
	}

	// The device moves to a network it knows: the phone's way is no different from any other then.
	home := Network{"Example Home", sampleKey(1)}
	v.air.add(home)
	if code, _ := onPhone.post("/wifi", url.Values{"token": {token}, "other": {home.SSID}, "key": {home.Password}}); code != http.StatusOK {
		t.Errorf("joining: %d", code)
	}
	waitFor(t, "the known network", netIs(c, NetHome))
	if b := onPhone.get("/"); !strings.Contains(b, passwordField) {
		t.Error("the session outlives the device's own network")
	}
}
