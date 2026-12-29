package web

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// asUser has every connection from the device itself belong to uid, or to nobody that can be told,
// and the device hold the address 192.0.2.10.
func asUser(t *testing.T, uid uint32, err error) {
	t.Helper()
	oldUser, oldAddrs, oldApart := userOf, ownAddrs, usersApart
	userOf = func(string, string) (uint32, error) { return uid, err }
	ownAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.0.2.10"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	usersApart = func() bool { return true }
	t.Cleanup(func() { userOf, ownAddrs, usersApart = oldUser, oldAddrs, oldApart })
}

// ask is what the gate answers a request from remote, which reached the port at local.
func askGate(remote, local, target string) int {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.RemoteAddr = remote
	a := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(local))
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(a)))
	w := httptest.NewRecorder()
	addonGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, r)
	return w.Code
}

// An add-on's user gets the renderer's pages and nothing else, whichever of the device's addresses it
// comes by.
func TestAnAddOnGetsTheRendererOnly(t *testing.T) {
	asUser(t, 30000, nil)
	for _, c := range []struct{ remote, local string }{
		{"127.0.0.1:40000", "127.0.0.1:8181"},
		{"[::1]:40000", "[::1]:8181"},
		{"192.0.2.10:40000", "192.0.2.10:8181"},
		{"192.0.2.10:40000", "127.0.0.1:8181"},
		{"198.51.100.4:40000", "198.51.100.4:8181"}, // the same address both ends, one not listed
	} {
		for target, want := range map[string]int{
			"/dlna/device.xml": 200, "/dlna/": 200,
			"/": 403, "/setup": 403, "/camera.jpg": 403, "/announce": 403, "/dlna": 403,
			"/dlna/../setup": 403, "/dlna/%2e%2e/setup": 403, "/dlnaother": 403,
		} {
			if got := askGate(c.remote, c.local, target); got != want {
				t.Errorf("%s -> %s %s: %d, want %d", c.remote, c.local, target, got, want)
			}
		}
	}
}

// Root, the daemon's other programs and anybody on the network are served as before; only the add-ons'
// range is turned away.
func TestEverybodyElseIsServed(t *testing.T) {
	for _, uid := range []uint32{0, 1000, 29999, 31000} {
		asUser(t, uid, nil)
		if got := askGate("127.0.0.1:40000", "127.0.0.1:8181", "/setup"); got != 200 {
			t.Errorf("user %d on the device: %d", uid, got)
		}
	}
	asUser(t, 30999, nil)
	if got := askGate("127.0.0.1:40000", "127.0.0.1:8181", "/setup"); got != 403 {
		t.Errorf("the last add-on user: %d", got)
	}
	if got := askGate("192.0.2.77:40000", "192.0.2.10:8181", "/setup"); got != 200 {
		t.Errorf("a browser on the network: %d", got)
	}
	usersApart = func() bool { return false }
	if got := askGate("127.0.0.1:40000", "127.0.0.1:8181", "/setup"); got != 200 {
		t.Errorf("where add-ons have no users of their own: %d", got)
	}
}

// A program on the device whose user cannot be told is not let past the renderer; the network is not
// asked about at all.
func TestAUserThatCannotBeToldIsRefused(t *testing.T) {
	asUser(t, 0, errors.New("no such connection"))
	if got := askGate("127.0.0.1:40000", "127.0.0.1:8181", "/setup"); got != 403 {
		t.Errorf("unknown user on the device: %d", got)
	}
	if got := askGate("127.0.0.1:40000", "127.0.0.1:8181", "/dlna/control"); got != 200 {
		t.Errorf("unknown user, the renderer: %d", got)
	}
	if got := askGate("192.0.2.77:40000", "192.0.2.10:8181", "/setup"); got != 200 {
		t.Errorf("a browser on the network: %d", got)
	}
}

// The TLS port is gated as the plain one is.
func TestTheTLSPortTurnsAnAddOnAway(t *testing.T) {
	asUser(t, 30005, nil)
	c, pool := leafFor(t, "kitchen.example.test")
	withCert(t, c)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &Feature{poke: make(chan struct{}, 1), listenTLS: func() (net.Listener, error) { return ln, nil }}
	mux := http.NewServeMux()
	mux.HandleFunc("/setup", func(http.ResponseWriter, *http.Request) {})
	f.serveTLS(true, mux, f.tlsListener)
	t.Cleanup(f.closeTLS)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "kitchen.example.test"}}}
	resp, err := client.Get("https://" + ln.Addr().String() + "/setup")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("an add-on's program got %d over TLS", resp.StatusCode)
	}
}

// Over a real connection: the port's own server asks who is there, a program that is no add-on's is
// served (looked up in the kernel's tables as they are), and an add-on's is refused.
func TestThePortAsksWhoIsOnTheDevice(t *testing.T) {
	f := &Feature{poke: make(chan struct{}, 1), pages: []page{{path: "/page", open: func() bool { return true },
		h: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "served") }}}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = f.run(ctx, func() (net.Listener, error) { return ln, nil })
	}()
	t.Cleanup(func() {
		cancel()
		<-ended
	})

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func() int {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			resp, err := client.Get("http://" + ln.Addr().String() + "/page")
			if err == nil {
				resp.Body.Close()
				return resp.StatusCode
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
	}
	if got := get(); got != 200 {
		t.Fatalf("a program that is no add-on's got %d", got)
	}
	asUser(t, 30005, nil)
	if got := get(); got != 403 {
		t.Errorf("an add-on's program got %d", got)
	}
}
