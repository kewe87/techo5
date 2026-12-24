//go:build linux

package rescue

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"html"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/netguard"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// site is an https server that answers as github.com and as two others, and keeps what it was asked for.
type site struct {
	mu    sync.Mutex
	pages map[string]http.HandlerFunc // by host and path
	asked []string                    // host, path and query
	from  []string                    // the Referers it was sent
}

func (s *site) put(at string, body []byte) {
	s.pages[at] = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }
}

func (s *site) move(at, to string) {
	s.pages[at] = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", to)
		w.WriteHeader(http.StatusFound)
	}
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.asked = append(s.asked, r.Host+r.URL.RequestURI())
	if from := r.Header.Get("Referer"); from != "" {
		s.from = append(s.from, from)
	}
	f := s.pages[r.Host+r.URL.EscapedPath()]
	s.mu.Unlock()
	if f == nil {
		http.NotFound(w, r)
		return
	}
	f(w, r)
}

func (s *site) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// newSite has the site's names lead to servers on 127.0.0.1, which is allowed for the test; every other
// address meets the real rule. late.example has a certificate that has run out, down.example has no server,
// and inside.example leads to the device itself.
func newSite(t *testing.T) *site {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	cert := func(until time.Time, names ...string) tls.Certificate {
		c := &x509.Certificate{
			SerialNumber: big.NewInt(int64(len(names))), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
			NotBefore: until.Add(-48 * time.Hour), NotAfter: until,
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		}
		der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		if c, err = x509.ParseCertificate(der); err != nil {
			t.Fatal(err)
		}
		pool.AddCert(c)
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	s := &site{pages: map[string]http.HandlerFunc{}}
	serve := func(c tls.Certificate) string {
		srv := httptest.NewUnstartedServer(s)
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{c}}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.Listener.Addr().String()
	}
	good := serve(cert(time.Now().Add(24*time.Hour), "github.com", "files.example", "cdn.example"))
	late := serve(cert(time.Now().Add(-time.Hour), "late.example"))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	down := l.Addr().String()
	l.Close()
	_, port, _ := net.SplitHostPort(good)
	hosts := map[string]string{
		"github.com:443": good, "files.example:443": good, "cdn.example:443": good, "other.example:443": good,
		"late.example:443": late, "down.example:443": down, "inside.example:443": "127.0.0.2:" + port,
	}

	transport, refused, host := linkTransport, linkRefused, linkHost
	t.Cleanup(func() { linkTransport, linkRefused, linkHost = transport, refused, host })
	trust(t, pool)
	linkRefused = func(ip net.IP) bool { return !ip.Equal(net.IPv4(127, 0, 0, 1)) && netguard.Refused(ip) }
	linkHost = func(addr string) string {
		if to, ok := hosts[addr]; ok {
			return to
		}
		if name, _, _ := net.SplitHostPort(addr); net.ParseIP(name) == nil {
			t.Errorf("%s was looked up", addr)
			return down
		}
		return addr
	}
	return s
}

// trust puts a transport on the test's roots in the place of the updater's, which is on the image's
// (update.TestLinkTransport). The connections are made by the real linkDial.
func trust(t *testing.T, roots *x509.CertPool) {
	t.Helper()
	tr := &http.Transport{DialContext: linkDial, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}
	t.Cleanup(tr.CloseIdleConnections)
	linkTransport = tr
}

// publish puts a release at a folder of the site. Its files are named by the address in file, below which the
// system is "system" and the boot image "boot".
func (s *site) publish(t *testing.T, key signer, folder, file string, system, boot []byte) {
	t.Helper()
	b := func(name string, x []byte) update.Binary {
		if at, err := url.Parse(file); err == nil && at.Host != "" {
			s.put(at.Host+at.Path+name, x)
		}
		return update.Binary{URL: file + name, SHA256: sum(x), Size: int64(len(x))}
	}
	m := update.Manifest{Version: "v1.0.20", Binaries: map[string]update.Binary{"arm-dot": {URL: "https://files.example/echod", SHA256: sum(nil), Size: 1}}}
	if system != nil {
		m.Rootfs = map[string]update.Binary{update.RootfsKey(): b("system", system)}
	}
	if boot != nil {
		m.Assets = map[string]update.Binary{bootAsset("radar"): b("boot", boot)}
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := update.Sign(body, key.seed)
	if err != nil {
		t.Fatal(err)
	}
	s.put(folder+"manifest.json", body)
	s.put(folder+"manifest.json.sig", []byte(sig))
}

func (v *visit) load(link string) string {
	v.t.Helper()
	v.post("/link", url.Values{"token": {v.token()}, "url": {link}})
	v.idle()
	return v.get("/")
}

func TestManifestAt(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/o/r/releases/tag/v1.2.3":                    "https://github.com/o/r/releases/download/v1.2.3/manifest.json",
		" https://GitHub.com/o/r/releases/tag/v1.2.3/?a=b#files ":       "https://GitHub.com/o/r/releases/download/v1.2.3/manifest.json",
		"https://github.com/o/r/releases/tag/a%2Fb":                     "https://github.com/o/r/releases/download/a%2Fb/manifest.json",
		"https://github.com/o/r/releases/latest":                        "https://github.com/o/r/releases/latest/download/manifest.json",
		"https://github.com/o/r/releases/latest/download/x.img":         "https://github.com/o/r/releases/latest/download/manifest.json",
		"https://github.com/o/r/releases/download/v1.2.3/system.tar.gz": "https://github.com/o/r/releases/download/v1.2.3/manifest.json",
		"https://github.com/o/r/releases/download/v1.2.3/manifest.json": "https://github.com/o/r/releases/download/v1.2.3/manifest.json",
		"https://files.example:8443/a/manifest.json":                    "https://files.example:8443/a/manifest.json",
		"https://files.example/a/manifest.json.sig?key=x":               "https://files.example/a/manifest.json?key=x",
		"https://files.example/a/":                                      "https://files.example/a/manifest.json",
		"https://files.example":                                         "https://files.example/manifest.json",
		"https://192.168.201.5/releases/latest":                         "https://192.168.201.5/releases/manifest.json",
		"http://github.com/o/r/releases/latest":                         "",
		"HTTP://files.example/manifest.json":                            "",
		"ftp://files.example/manifest.json":                             "",
		"file:///etc/techo5/rescue-password":                            "",
		"files.example/manifest.json":                                   "",
		"https:///manifest.json":                                        "",
		"https:files.example/manifest.json":                             "",
		"https://user@files.example/manifest.json":                      "",
		"https://user:" + sampleKey(4) + "@files.example/manifest.json": "",
		"https://user:" + sampleKey(4) + "%zz@files.example/x":          "",
		"": "",
		"https://files.example/" + strings.Repeat("a", maxLink) + "/x": "",
	} {
		m, sig, err := manifestAt(link)
		if want == "" {
			if err == nil {
				t.Errorf("%.60s: taken as %s", link, m)
			} else if strings.Contains(err.Error(), sampleKey(4)) {
				t.Errorf("the error repeats the login: %v", err)
			}
			continue
		}
		if err != nil || m.String() != want || sig.String() != strings.Replace(want, "manifest.json", "manifest.json.sig", 1) {
			t.Errorf("%s: %v, %v, %v", link, m, sig, err)
		}
	}
}

// A release with one file for this device is loaded at once, by every kind of link.
func TestLink(t *testing.T) {
	const gh = "github.com/o/r/releases/"
	for name, c := range map[string]struct{ link, folder string }{
		"a release's page":       {"https://" + gh + "tag/v1.0.20", gh + "download/v1.0.20/"},
		"the latest one's page":  {"https://" + gh + "latest", gh + "latest/download/"},
		"a file of the release":  {"https://" + gh + "download/v1.0.20/anything.img", gh + "download/v1.0.20/"},
		"another's manifest":     {"https://files.example/my/manifest.json", "files.example/my/"},
		"with a token in it":     {"https://files.example/my/manifest.json?t=" + sampleKey(5), "files.example/my/"},
		"files beside the first": {"https://files.example/my/manifest.json", "files.example/my/"},
	} {
		t.Run(name, func(t *testing.T) {
			g := device(t)
			s := newSite(t)
			at := "https://cdn.example/v1.0.20/"
			if strings.HasPrefix(name, "files beside") {
				at = "" // named by the file's name alone
				s.put("files.example/my/boot", newImage)
			}
			s.publish(t, testSigner(t), c.folder, at, nil, newImage)
			// Every file of a GitHub release is one redirect away.
			s.pages["cdn.example/moved"] = s.pages[c.folder+"manifest.json"]
			s.move(c.folder+"manifest.json", "https://cdn.example/moved")
			v := visitor(t, g)
			v.signIn()
			b := v.load(c.link)
			if !strings.Contains(b, html.EscapeString(say(en, "ready"))) || !strings.Contains(b, short(sum(newImage))) {
				t.Fatalf("it does not wait to be installed; asked %q, log %s", s.requests(), v.out)
			}
			if inRecovery(t, g.p) != sum(oldImage) {
				t.Error("it was installed without being asked")
			}
			if strings.Contains(v.out.String(), sampleKey(5)) || strings.Contains(v.get("/log"), sampleKey(5)) {
				t.Error("the log has the link's query")
			}
			if len(s.from) > 0 {
				t.Errorf("the next server was told of the link: %q", s.from)
			}
			v.post("/install", url.Values{"token": {v.token()}, "sum": {sum(newImage)}})
			v.idle()
			if inRecovery(t, g.p) != sum(newImage) {
				t.Error("it was not installed")
			}
		})
	}
}

// A release with both files is offered, and only the one chosen is loaded.
func TestLinkOffersBoth(t *testing.T) {
	g := device(t)
	s := newSite(t)
	s.publish(t, testSigner(t), "files.example/", "https://files.example/", system(t), newImage)
	v := visitor(t, g)
	v.signIn()
	b := v.load("https://files.example/manifest.json")
	if !strings.Contains(b, say(en, "offer_system")) || !strings.Contains(b, say(en, "offer_boot")) || strings.Contains(b, say(en, "ready_go")+"</button>") {
		t.Fatal("there is no choice")
	}
	if got := s.requests(); len(got) != 2 {
		t.Errorf("before the choice it asked for %q", got)
	}
	o := *v.s.offer
	form := url.Values{"token": {v.token()}, "sum": {o.Sum}, "kind": {KindBoot}}
	for field, wrong := range map[string]string{"sum": sum(oldImage), "kind": "both"} {
		bad := url.Values{"token": form["token"], "sum": form["sum"], "kind": form["kind"]}
		bad.Set(field, wrong)
		if code, _ := v.post("/offer", bad); code != http.StatusConflict {
			t.Errorf("another %s than offered: %d", field, code)
		}
	}
	v.post("/offer", form)
	v.idle()
	if b := v.get("/"); !strings.Contains(b, short(sum(newImage))) || strings.Contains(b, say(en, "offer_system")) {
		t.Error("the boot image does not wait to be installed")
	}
	if got := s.requests(); len(got) != 3 || got[2] != "files.example/boot" {
		t.Errorf("it asked for %q", got)
	}
	if code, _ := v.post("/offer", form); code != http.StatusConflict {
		t.Errorf("an offer that was taken: %d", code)
	}

	v.load("https://files.example/manifest.json")
	form.Set("kind", KindSystem)
	v.post("/offer", form)
	v.idle()
	if !strings.Contains(v.get("/"), short(sum(system(t)))) {
		t.Error("the system does not wait to be installed")
	}
	v.load("https://files.example/manifest.json")
	v.post("/discard", url.Values{"token": {v.token()}})
	if strings.Contains(v.get("/"), say(en, "offer_system")) {
		t.Error("a discarded offer is still there")
	}
}

// Whatever is wrong with a link has its own sentence, and no file is asked for that is not signed for.
func TestLinkRefused(t *testing.T) {
	const link, file = "https://files.example/manifest.json", "files.example/boot"
	good := func(t *testing.T, s *site) {
		s.publish(t, testSigner(t), "files.example/", "https://files.example/", nil, newImage)
	}
	fileAt := func(at string) func(*testing.T, *site) {
		return func(t *testing.T, s *site) { s.publish(t, testSigner(t), "files.example/", at, nil, newImage) }
	}
	// hops has the manifest behind n redirects, the last to the address at.
	hops := func(n int, at string) func(*testing.T, *site) {
		return func(t *testing.T, s *site) {
			good(t, s)
			s.pages["files.example/end"] = s.pages["files.example/manifest.json"]
			next := "files.example/manifest.json"
			for i := 1; i < n; i++ {
				hop := "cdn.example/" + strconv.Itoa(i)
				s.move(next, "https://"+hop)
				next = hop
			}
			s.move(next, at)
		}
	}
	for _, c := range []struct {
		name, link string
		site       func(*testing.T, *site)
		key        string // of the page's sentence
		file       bool   // the file may be asked for
	}{
		{"five redirects", link, hops(5, "https://files.example/end"), "staged", true},
		{"six redirects", link, hops(6, "https://files.example/end"), "err_link_redirect", false},
		{"a redirect to http", link, hops(1, "http://files.example/end"), "err_link_redirect", false},
		{"a later redirect to http", link, hops(3, "http://files.example/end"), "err_link_redirect", false},
		{"a redirect with a login", link, hops(1, "https://a:b@files.example/end"), "err_link_redirect", false},
		{"a redirect to loopback", link, hops(1, "https://127.0.0.2/end"), "err_link_address", false},
		{"a redirect to loopback, IPv6", link, hops(1, "https://[::1]/end"), "err_link_address", false},
		{"a redirect to a name that leads to loopback", link, hops(1, "https://inside.example/end"), "err_link_address", false},
		{"a redirect to a link-local address", link, hops(1, "https://169.254.169.254/end"), "err_link_address", false},
		{"a redirect to its own network", link, hops(1, "https://"+apAddress+"/end"), "err_link_address", false},
		{"loopback", "https://127.0.0.2/manifest.json", good, "err_link_address", false},
		{"a phone on its own network", "https://192.168.77.23/manifest.json", good, "err_link_address", false},
		{"http", "http://files.example/manifest.json", good, "err_link_bad", false},
		{"a login", "https://a:b@files.example/manifest.json", good, "err_link_bad", false},

		{"no server", "https://down.example/manifest.json", good, "err_link_reach", false},
		{"a server that fails", link, func(t *testing.T, s *site) {
			s.pages["files.example/manifest.json"] = func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusBadGateway) }
		}, "err_link_reach", false},
		{"a certificate for another name", "https://other.example/manifest.json", good, "err_link_cert", false},
		{"a certificate nobody trusts", link, func(t *testing.T, s *site) { good(t, s); trust(t, x509.NewCertPool()) }, "err_link_cert", false},
		{"a certificate that has run out", "https://late.example/manifest.json", good, "err_link_time", false},

		{"nothing there", "https://github.com/o/r/releases/tag/v9", good, "err_link_none", false},
		{"no signature", link, func(t *testing.T, s *site) { good(t, s); delete(s.pages, "files.example/manifest.json.sig") }, "err_link_none", false},
		{"a page and no manifest", link, func(t *testing.T, s *site) { good(t, s); s.put("files.example/manifest.json", []byte("<html>")) }, "err_link_none", false},
		{"a manifest without end", link, func(t *testing.T, s *site) {
			good(t, s)
			s.put("files.example/manifest.json", make([]byte, maxManifest+1))
		}, "err_link_none", false},
		{"a signature without end", link, func(t *testing.T, s *site) {
			good(t, s)
			s.put("files.example/manifest.json.sig", make([]byte, maxSignature+1))
		}, "err_link_none", false},

		{"another's key", link, func(t *testing.T, s *site) { good(t, s); testSigner(t) }, "err_manifest", false},
		{"a changed manifest", link, func(t *testing.T, s *site) {
			good(t, s)
			s.put("files.example/manifest.json", []byte(`{"version":"v1.0.20"}`))
		}, "err_manifest", false},
		{"nothing for this device", link, func(t *testing.T, s *site) {
			s.publish(t, testSigner(t), "files.example/", "https://files.example/", nil, nil)
		}, "err_none_here", false},

		{"the file by http", link, fileAt("http://files.example/"), "err_link_redirect", false},
		{"the file with a login", link, fileAt("https://a:b@files.example/"), "err_link_redirect", false},
		{"the file on loopback", link, fileAt("https://inside.example/"), "err_link_address", false},
		{"the file moved to loopback", link, func(t *testing.T, s *site) { good(t, s); s.move(file, "https://127.0.0.2/boot") }, "err_link_address", true},
		{"the file moved to http", link, func(t *testing.T, s *site) { good(t, s); s.move(file, "http://files.example/x") }, "err_link_redirect", true},
		{"another file than signed for", link, func(t *testing.T, s *site) {
			good(t, s)
			other := slices.Clone(newImage)
			other[5000] ^= 1
			s.put(file, other)
		}, "err_link", true},
		{"a longer file than signed for", link, func(t *testing.T, s *site) {
			good(t, s)
			s.put(file, append(slices.Clone(newImage), make([]byte, 1<<20)...))
		}, "err_link", true},
		{"no file", link, func(t *testing.T, s *site) { good(t, s); delete(s.pages, file) }, "err_link", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := device(t)
			s := newSite(t)
			c.site(t, s)
			v := visitor(t, g)
			v.signIn()
			before := inRecovery(t, g.p)
			var b string
			if c.key == "err_link_bad" {
				var code int
				if code, b = v.post("/link", url.Values{"token": {v.token()}, "url": {c.link}}); code != http.StatusBadRequest {
					t.Errorf("answered with %d", code)
				}
			} else {
				b = v.load(c.link)
			}
			for key := range words {
				if (strings.HasPrefix(key, "err_") || key == "staged") && strings.Contains(b, ">"+html.EscapeString(say(en, key))+"<") != (key == c.key) {
					t.Errorf("want %q; %q is on the page or missing. Log: %s", c.key, key, v.out)
				}
			}
			if asked := slices.Contains(s.requests(), file); asked != c.file {
				t.Errorf("the file was asked for: %v; requests %q", asked, s.requests())
			}
			if c.key != "staged" && v.s.staged != nil || inRecovery(t, g.p) != before {
				t.Error("something of it was taken")
			}
			left, _ := filepath.Glob(filepath.Join(g.p.Store, incoming, "*"))
			if c.key != "staged" && len(left) > 0 {
				t.Errorf("left behind: %q", left)
			}
		})
	}
}

// The rule itself: the rest of the home network may be asked, the device and what it opens itself may not.
func TestOffLimits(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "127.9.9.9": true, "::1": true, "::ffff:127.0.0.1": true, "0.0.0.0": true, "::": true,
		"169.254.0.1": true, "169.254.169.254": true, "fe80::1": true, "224.0.0.1": true, "255.255.255.255": false,
		"192.168.77.1": true, "192.168.77.200": true, "::ffff:192.168.77.9": true, "": true, "fe80::1%wlan0": true,
		"192.168.201.5": false, "192.168.78.1": false, "10.201.0.5": false, "fd12:3456::5": false, "192.0.2.9": false, "2001:db8::9": false,
	} {
		if got := offLimits(net.ParseIP(addr)); got != want {
			t.Errorf("%q: %v, want %v", addr, got, want)
		}
	}
}

// Without the internet the field is there and cannot be used, and says why; without a clock nothing is asked.
func TestLinkNeedsNetworkAndClock(t *testing.T) {
	g := device(t)
	s := newSite(t)
	s.publish(t, testSigner(t), "files.example/", "https://files.example/", nil, newImage)
	v := visitor(t, g)
	v.signIn()
	const field = `autocomplete="off" required`
	if b := v.get("/"); !strings.Contains(b, field+">") {
		t.Error("the field is not there")
	}
	v.s.Conn.update(func(n *NetStatus) { n.State = NetAP })
	if b := v.get("/"); !strings.Contains(b, field+" disabled>") || !strings.Contains(b, `<button class="quiet" disabled>`+say(en, "link_go")) || !strings.Contains(b, say(en, "fetch_offline")) {
		t.Error("the field can be used without the internet")
	}
	form := url.Values{"token": {v.token()}, "url": {"https://files.example/manifest.json"}}
	if code, b := v.post("/link", form); code != http.StatusConflict || !strings.Contains(b, say(en, "fetch_offline")) {
		t.Errorf("without the internet: %d", code)
	}
	v.s.Conn.update(func(n *NetStatus) { n.State = NetHome })
	real := v.s.now
	v.s.now = func() time.Time { return real().AddDate(-50, 0, 0) }
	v.signIn()
	if b := v.load("https://files.example/manifest.json"); !strings.Contains(b, say(en, "err_clock")) || !v.air.called("ntpd") {
		t.Error("without a clock the page does not say so")
	}
	if got := s.requests(); len(got) > 0 {
		t.Errorf("asked for %q", got)
	}
}
