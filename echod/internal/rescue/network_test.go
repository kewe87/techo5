//go:build linux

package rescue

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// sampleKey is a password for a network that is not there. Long enough, and nobody's.
func sampleKey(n int) string { return strings.Repeat("sample-", 2) + fmt.Sprint(n) }

// air is a device's surroundings and its programs: which networks are in reach with which key, and what
// wpa_supplicant, wpa_cli and udhcpc would say.
type air struct {
	t *testing.T

	mu       sync.Mutex
	networks map[string]string // name to key, in hex as the supplicant has them
	running  map[string]*fakeProc
	calls    []string
	started  []string // the arguments of everything that was started
	joined   string   // the network the station is on
	ip       string   // the station's address; it stays when the lease client is stopped, as it does on the device
	noDHCP   map[string]bool
	noTime   bool         // no time server answers
	say      func(string) // the access point's output
	apConf   string
	apFails  bool
	deaf     bool // the router does not answer a request with -B
	restarts int
}

type fakeProc struct {
	a    *air
	key  string
	done chan struct{}
	once sync.Once
}

func (p *fakeProc) Exited() <-chan struct{} { return p.done }
func (p *fakeProc) Stop() {
	p.once.Do(func() {
		close(p.done)
		p.a.mu.Lock()
		defer p.a.mu.Unlock()
		delete(p.a.running, p.key)
		switch p.key {
		case "wpa_supplicant " + station:
			p.a.joined = ""
		case "wpa_supplicant " + ap:
			p.a.say = nil
		}
	})
}

func (a *air) Restart() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.restarts++
	return nil
}

func (a *air) Run(_ context.Context, name string, args ...string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, name+" "+strings.Join(args, " "))
	switch name {
	case "ntpd":
		if a.noTime {
			return "", errors.New("exit status 1")
		}
	case "killall":
		return "", errors.New("no process killed")
	case "ifconfig":
		if len(args) == 2 && args[0] == station && args[1] == "0.0.0.0" {
			a.ip = ""
		}
	case "iptables-legacy":
		if slices.Contains(args, "-C") {
			return "", errors.New("no such rule")
		}
		return "", nil
	case "wpa_cli":
		if a.running["wpa_supplicant "+station] == nil {
			return "", errors.New("not running")
		}
		switch args[len(args)-1] {
		case "status":
			if a.joined == "" {
				return "wpa_state=SCANNING\n", nil
			}
			out := "ssid=" + a.joined + "\nwpa_state=COMPLETED\n"
			if a.ip != "" {
				out += "ip_address=" + a.ip + "\n"
			}
			return out, nil
		case "scan_results":
			out := "bssid / frequency / signal level / flags / ssid\n"
			for n := range a.networks {
				out += "02:00:00:00:00:01\t2437\t-50\t[WPA2-PSK-CCMP][ESS]\t" + n + "\n"
			}
			return out, nil
		}
	}
	return "", nil
}

func (a *air) Start(name string, args []string, line func(string)) (Proc, error) {
	arg := func(flag string) string {
		i := slices.Index(args, flag)
		return args[i+1]
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := name + " " + arg("-i")
	if a.running[key] != nil {
		a.t.Errorf("a second %s", key)
	}
	p := &fakeProc{a: a, key: key, done: make(chan struct{})}
	a.running[key] = p
	a.started = append(a.started, args...)
	switch key {
	case "wpa_supplicant " + station:
		if a.running["wpa_supplicant "+ap] != nil {
			a.t.Error("the station and the access point at once")
		}
		b, err := os.ReadFile(arg("-c"))
		if err != nil {
			a.t.Error(err)
		}
		best := -1
		for _, n := range networksIn(string(b)) {
			prio := 0
			_, _ = fmt.Sscan(n.values["priority"], &prio)
			if psk, there := a.networks[n.ssid()]; there && strings.Trim(n.values["psk"], `"`) == psk && prio > best {
				a.joined, best = n.ssid(), prio
			}
		}
	case "wpa_supplicant " + ap:
		b, err := os.ReadFile(arg("-c"))
		if err != nil {
			a.t.Error(err)
		}
		a.apConf, a.say = string(b), line
		if !a.apFails {
			go line(ap + ": AP-ENABLED ")
		}
	case "udhcpc " + station:
		if a.joined != "" && !a.noDHCP[a.joined] && (!a.deaf || !slices.Contains(args, "-B")) {
			a.ip = "192.0.2.7"
		}
	}
	return p, nil
}

func (a *air) tell(line string) {
	a.mu.Lock()
	say := a.say
	a.mu.Unlock()
	if say == nil {
		a.t.Error("the access point is not up")
		return
	}
	say(line)
}

func (a *air) called(what string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.calls, func(c string) bool { return strings.Contains(c, what) })
}

// wifiDevice is a device that knows the networks in saved, with times a test can wait for.
func wifiDevice(t *testing.T, saved ...Network) (*Connection, *air, *bytes.Buffer) {
	t.Helper()
	g := device(t)
	put(t, filepath.Join(g.p.Net, station, "address"), []byte("02:00:00:00:be:ef\n"))
	put(t, filepath.Join(g.p.Net, ap, "address"), []byte("02:00:00:00:be:f0\n"))
	if len(saved) > 0 {
		put(t, filepath.Join(g.p.Data, dataWifi), []byte(configFor("/run/wpa", savedOf(saved...))))
	}
	a := &air{t: t, networks: map[string]string{}, running: map[string]*fakeProc{}}
	out := &bytes.Buffer{}
	c := NewConnection(a, g, NewLog(out), sampleKey(0))
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(c.Log, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	c.JoinFor, c.APFor, c.APStart, c.Poll = 200*time.Millisecond, 300*time.Millisecond, 200*time.Millisecond, 2*time.Millisecond
	c.Serve = func(ctx context.Context) error { <-ctx.Done(); return nil }
	c.Announce = func(ctx context.Context, _, name string, tell func([]string)) error {
		tell([]string{name, sharedName})
		<-ctx.Done()
		return nil
	}
	return c, a, out
}

func savedOf(n ...Network) []saved {
	var out []saved
	for _, x := range n {
		out = append(out, x.saved())
	}
	return out
}

func (a *air) add(n Network) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.networks[n.SSID] = pskOf(n.SSID, n.Password)
}

func start(t *testing.T, c *Connection) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

func netIs(c *Connection, s NetState) func() bool {
	return func() bool { return c.Status().State == s }
}

func TestJoinsAKnownNetwork(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, _ := wifiDevice(t, home)
	a.add(home)
	start(t, c)
	waitFor(t, "the network", netIs(c, NetHome))
	if s := c.Status(); s.SSID != home.SSID || s.Address != "192.0.2.7" || len(s.Found) == 0 {
		t.Errorf("status %+v", s)
	}
	// And the store has a copy for a rescue without userdata.
	copied := filepath.Join(c.Guard.p.Store, wifiCopy)
	waitFor(t, "the copy", func() bool { return exists(copied) })
	if st, err := os.Stat(copied); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the copy: %v, %v", st, err)
	}
	if err := os.RemoveAll(c.Guard.p.Data); err != nil {
		t.Fatal(err)
	}
	if n := knownNetworks(c.Guard.p); len(n) != 1 || n[0].ssid() != home.SSID {
		t.Errorf("known without userdata: %v", n)
	}
}

func TestLeaseTheOtherWay(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, _ := wifiDevice(t, home)
	a.add(home)
	a.deaf = true
	start(t, c)
	waitFor(t, "an address from a router that wants no -B", netIs(c, NetHome))
}

func TestOwnNetworkWhenNoneIsInReach(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, out := wifiDevice(t, home)
	begun := time.Now()
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	if time.Since(begun) < c.JoinFor {
		t.Error("it gave up on the known network early")
	}
	s := c.Status()
	if s.SSID != "Rescue-Mode-BEEF" || s.Address != apAddress {
		t.Errorf("status %+v", s)
	}
	n := networksIn(a.apConf)
	if len(n) != 1 || n[0].values["key_mgmt"] != "WPA-PSK" || n[0].values["proto"] != "RSN" || n[0].values["psk"] != pskOf(s.SSID, c.Password) {
		t.Errorf("the network is set up as %q", a.apConf)
	}
	if strings.Contains(a.apConf, c.Password) {
		t.Error("the password itself is in the configuration")
	}
	if !a.called("ifconfig p2p0 "+apAddress) || !a.called("-I INPUT -i p2p0 -p udp --dport 67") {
		t.Errorf("calls %q", a.calls)
	}

	// Somebody is on it: it stays, for however long.
	a.tell("p2p0: AP-STA-CONNECTED 02:00:00:00:00:99")
	waitFor(t, "the phone", func() bool { return c.Status().Clients == 1 })
	time.Sleep(2 * c.APFor)
	if c.Status().State != NetAP {
		t.Fatal("the network went away under a phone")
	}
	// They leave, and the known network is back: it is tried again.
	a.add(home)
	left := time.Now()
	a.tell("p2p0: AP-STA-DISCONNECTED 02:00:00:00:00:99")
	waitFor(t, "the known network", netIs(c, NetHome))
	if time.Since(left) < c.APFor {
		t.Error("it left its own network early")
	}
	c.Log.mu.Lock()
	defer c.Log.mu.Unlock()
	if s := out.String(); s == "" || strings.Contains(s, home.Password) || strings.Contains(s, c.Password) || strings.Contains(s, pskOf(home.SSID, home.Password)) {
		t.Errorf("a password is in the log, or there is none: %q", s)
	}
}

func TestOwnNetworkStaysWhileBusy(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, _ := wifiDevice(t, home)
	c.Busy = func() bool { return true }
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	a.add(home)
	time.Sleep(2 * c.APFor)
	if c.Status().State != NetAP {
		t.Error("the network went away under an upload")
	}
}

func TestJoinANetworkFromThePage(t *testing.T) {
	for name, n := range map[string]struct{ typed, real string }{"right": {sampleKey(2), sampleKey(2)}, "wrong": {sampleKey(3), sampleKey(2)}} {
		t.Run(name, func(t *testing.T) {
			c, a, _ := wifiDevice(t, Network{"Gone", sampleKey(1)})
			before, err := os.ReadFile(filepath.Join(c.Guard.p.Data, dataWifi))
			if err != nil {
				t.Fatal(err)
			}
			a.add(Network{"New \"one\"", n.real})
			start(t, c)
			waitFor(t, "the device's own network", netIs(c, NetAP))
			if err := c.Join(Network{"New \"one\"", n.typed}); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(c.Guard.p.Data, dataWifi)
			if name == "wrong" {
				waitFor(t, "the refusal", func() bool { s := c.Status(); return s.State == NetAP && s.Failed != "" })
				if now, _ := os.ReadFile(file); !bytes.Equal(now, before) {
					t.Error("a network that was not joined was kept")
				}
				return
			}
			waitFor(t, "the new network", netIs(c, NetHome))
			waitFor(t, "it to be kept", func() bool { return len(knownNetworks(c.Guard.p)) == 2 })
			k := knownNetworks(c.Guard.p)
			if k[0].ssid() != "New \"one\"" || k[1].ssid() != "Gone" || k[0].values["priority"] != "2" {
				t.Errorf("kept %v", k)
			}
			if b, _ := os.ReadFile(file); strings.Contains(string(b), n.typed) {
				t.Error("the password itself was kept")
			}
		})
	}
}

// A network that gives no address is not one the device is on, whatever address it still has from the last one;
// and it is not kept, or the device would be lost on it in normal operation.
func TestNetworkWithoutAnAddress(t *testing.T) {
	home, dry := Network{"Example Home", sampleKey(1)}, Network{"Dry", sampleKey(2)}
	c, a, _ := wifiDevice(t, home)
	a.add(home)
	a.add(dry)
	a.noDHCP = map[string]bool{dry.SSID: true}
	a.ip = "198.51.100.9" // from an earlier run of this program
	online := make(chan bool, 10)
	c.Online = func() { online <- true }
	file := filepath.Join(c.Guard.p.Data, dataWifi)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	start(t, c)
	waitFor(t, "the known network", netIs(c, NetHome))
	if s := c.Status(); s.Address != "192.0.2.7" {
		t.Errorf("the address is %s, not the one it was given", s.Address)
	}
	if err := c.Join(dry); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the other network to fail", func() bool { return c.Status().Failed != "" })
	if s := c.Status(); s.State == NetHome || s.Failed != dry.SSID {
		t.Errorf("status %+v", s)
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(now, before) {
		t.Error("a network without an address was kept")
	}
	if len(online) != 1 {
		t.Errorf("it was online %d times", len(online))
	}
}

// The page has names on a network, and the router is told the first.
func TestNamesOnANetwork(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, _ := wifiDevice(t, home)
	a.add(home)
	start(t, c)
	waitFor(t, "the names", func() bool { return slices.Equal(c.Status().Names, []string{"rescue-mode-beef", "rescue-mode"}) })
	if !a.called("-I INPUT -i wlan0 -p udp --dport 5353") {
		t.Errorf("calls %q", a.calls)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.started, "hostname:rescue-mode-beef") {
		t.Errorf("the lease client was started with %q", a.started)
	}
}

// A name that ends in a space is one of its own.
func TestNetworkNameWithASpaceAtItsEnd(t *testing.T) {
	odd := Network{"Odd one ", sampleKey(2)}
	c, a, _ := wifiDevice(t)
	a.add(odd)
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	if err := c.Join(odd); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the network", netIs(c, NetHome))
	waitFor(t, "it to be kept", func() bool { return len(knownNetworks(c.Guard.p)) == 1 })
	if s := c.Status(); s.SSID != odd.SSID || s.Failed != "" {
		t.Errorf("status %+v", s)
	}
}

// No password: no network of its own, and never an open one.
func TestNoOpenNetwork(t *testing.T) {
	c, a, _ := wifiDevice(t)
	c.Password = ""
	start(t, c)
	waitFor(t, "it to give up", netIs(c, NetNone))
	time.Sleep(20 * time.Millisecond)
	if a.apConf != "" {
		t.Errorf("an access point was set up: %q", a.apConf)
	}
}

func TestAccessPointThatFails(t *testing.T) {
	c, a, _ := wifiDevice(t)
	a.apFails = true
	var mu sync.Mutex
	var last Light
	c.Light = func(l Light) { mu.Lock(); last = l; mu.Unlock() }
	start(t, c)
	waitFor(t, "the fault", netIs(c, NetNone))
	waitFor(t, "the red ring", func() bool { mu.Lock(); defer mu.Unlock(); return last == LightFault })
	a.mu.Lock()
	a.apFails = false
	a.mu.Unlock()
	waitFor(t, "the next try", netIs(c, NetAP))
}

func TestKnownNetworks(t *testing.T) {
	g := device(t)
	fire := filepath.Join(g.p.Data, dataWifiFire)
	put(t, fire, []byte("ctrl_interface=wlan0\nnetwork={\n\tssid=\"Fire = OS\"\n\tpsk=\"sample }#key\"\n\tkey_mgmt=WPA-PSK\n\tmap_wps=1\n}\nnetwork={\n\tpsk=\"x\"\n}\n"))
	n := knownNetworks(g.p)
	if len(n) != 1 || n[0].ssid() != "Fire = OS" || n[0].values["psk"] != `"sample }#key"` {
		t.Fatalf("Fire OS's: %v", n)
	}
	if strings.Contains(n[0].block(), "map_wps") {
		t.Error("a setting this supplicant does not know was taken over")
	}
	kept, own := filepath.Join(g.p.Data, dataWifi), filepath.Join(g.p.Data, dataWifiSet)
	put(t, kept, []byte("network={\n\tssid=\"Kept\"\n\tpsk="+strings.Repeat("ab", 32)+"\n}\n"))
	if n := knownNetworks(g.p); len(n) != 1 || n[0].ssid() != "Kept" {
		t.Errorf("TECHO5's: %v", n)
	}
	put(t, own, []byte("ssid="+hex.EncodeToString([]byte("Set"))+"\npsk="+strings.Repeat("cd", 32)+"\n"))
	at := time.Now().Add(time.Hour)
	if err := os.Chtimes(own, at, at); err != nil {
		t.Fatal(err)
	}
	if n := knownNetworks(g.p); len(n) != 2 || n[0].ssid() != "Set" {
		t.Errorf("wifi-set's, the newer: %v", n)
	}
	// A network kept now has to be the newer file, even by a clock an hour behind.
	if err := g.keepNetwork(Network{"Now", sampleKey(1)}.saved()); err != nil {
		t.Fatal(err)
	}
	if n := knownNetworks(g.p); len(n) != 3 || n[0].ssid() != "Now" || newer(own, kept) {
		t.Errorf("kept now: %v", n)
	}
}

func TestPSK(t *testing.T) {
	// IEEE 802.11i, H.4.3: the first test vector.
	if got := pskOf("IEEE", "pass"+"word"); got != "f42c6fc52df0ebef9ebb4b90b38a5f902e83fe1b135a70e23aed762e9710a12e" {
		t.Errorf("psk %s", got)
	}
	if h := strings.Repeat("AB", 32); pskOf("x", h) != strings.ToLower(h) {
		t.Error("a key in hex was made into another")
	}
}

func TestNetworkCheck(t *testing.T) {
	for n, ok := range map[Network]bool{
		{"x", ""}: true, {"x", sampleKey(1)}: true, {"", ""}: false, {"x", "short"}: false,
		{strings.Repeat("x", 33), ""}: false, {"x", strings.Repeat("y", 65)}: false,
	} {
		if (n.check() == nil) != ok {
			t.Errorf("%+v: %v", n, n.check())
		}
	}
	// A name cannot break out of its line.
	if b := (Network{"x\n}\nnetwork={", ""}).saved().block(); strings.Count(b, "network={") != 1 {
		t.Errorf("block %q", b)
	}
}

func TestScanned(t *testing.T) {
	got := scanned("bssid / frequency / signal level / flags / ssid\n" +
		"02:00:00:00:00:01\t2412\t-70\t[WPA2-PSK-CCMP][ESS]\tHome\n" +
		"02:00:00:00:00:02\t5180\t-40\t[WPA2-PSK-CCMP][ESS]\tHome\n" +
		"02:00:00:00:00:03\t2412\t-30\t[ESS]\tCaf\\xc3\\xa9 \\\"x\\\"\n" +
		"02:00:00:00:00:04\t2412\t-20\t[WPA2-PSK-CCMP][ESS]\t\n")
	want := []Found{{"Caf\u00e9 \"x\"", -30, true}, {"Home", -40, false}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// ask builds a phone's DHCP message.
func ask(kind byte, mac byte, opts ...byte) []byte {
	q := make([]byte, 240)
	q[0], q[1], q[2] = 1, 1, 6
	copy(q[4:8], []byte{1, 2, 3, 4})
	q[33] = mac
	binary.BigEndian.PutUint32(q[236:], 0x63825363)
	q = append(q, optType, 1, kind)
	return append(append(q, opts...), optEnd)
}

func TestDHCP(t *testing.T) {
	var l leases
	a := l.dhcpAnswer(ask(dhcpDiscover, 1))
	if a == nil || a[0] != 2 || !bytes.Equal(a[4:8], []byte{1, 2, 3, 4}) || !bytes.Equal(a[16:20], []byte{192, 168, 77, firstHost}) || a[242] != dhcpOffer {
		t.Fatalf("offer % x", a)
	}
	if b := l.dhcpAnswer(ask(dhcpDiscover, 2)); b[19] != firstHost+1 {
		t.Errorf("the second phone was offered .%d", b[19])
	}
	a = l.dhcpAnswer(ask(dhcpRequest, 1, optAsked, 4, 192, 168, 77, firstHost, optServer, 4, 192, 168, 77, 1))
	if a == nil || a[242] != dhcpAck || a[19] != firstHost {
		t.Errorf("ack % x", a)
	}
	if a = l.dhcpAnswer(ask(dhcpRequest, 1, optAsked, 4, 10, 0, 0, 5)); a == nil || a[242] != dhcpNak {
		t.Errorf("an address of another network: % x", a)
	}
	if a = l.dhcpAnswer(ask(dhcpRequest, 1, optServer, 4, 10, 0, 0, 1)); a != nil {
		t.Error("answered for another server")
	}
	for i := range 200 { // more phones than addresses
		if a := l.dhcpAnswer(ask(dhcpDiscover, byte(i))); a[19] < firstHost || a[19] > lastHost {
			t.Fatalf("offered .%d", a[19])
		}
	}
	for n := range 250 {
		l.dhcpAnswer(ask(dhcpDiscover, 1)[:n])
	}
}

func TestDNS(t *testing.T) {
	q := append([]byte{7, 7, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}, "\x07example\x03com\x00\x00\x01\x00\x01"...)
	a := dnsAnswer(q)
	if a == nil || a[0] != 7 || a[2]&0x80 == 0 || a[7] != 1 || !bytes.HasSuffix(a, []byte{192, 168, 77, 1}) {
		t.Errorf("A: % x", a)
	}
	q[len(q)-3] = 28 // AAAA: there is none
	if a = dnsAnswer(q); a == nil || a[7] != 0 || len(a) != len(q) {
		t.Errorf("AAAA: % x", a)
	}
	for n := range len(q) {
		if dnsAnswer(q[:n]) != nil {
			t.Errorf("answered %d bytes of a question", n)
		}
	}
}

func TestLog(t *testing.T) {
	l := NewLog(io.Discard)
	l.Secret(sampleKey(1), "ab")
	l.Name("Example Home")
	fmt.Fprintf(l, "joined with %s about\n", sampleKey(1))
	file := filepath.Join(t.TempDir(), "last_kmsg")
	put(t, file, []byte("ssid Example Home key "+sampleKey(1)+" from 02:aa:bb:cc:dd:ee\n"+
		"[wlan] SSID[Next Door] RSSI -61\n<6>wlan0: associate with 02:aa:bb:cc:dd:ef (SSID='Upstairs' freq=2437)\nfound ESSID: Down, stairs\nthe BSSID stays a word\n"))
	got := l.Report("head", nil, []string{file, "/nowhere"})
	if !strings.Contains(got, "RSSI -61") || !strings.Contains(got, "freq=2437") || !strings.Contains(got, "stays a word") {
		t.Errorf("too much was taken out: %q", got)
	}
	for _, s := range []string{sampleKey(1), "Example Home", "02:aa:bb:cc:dd:ee", "Next Door", "Upstairs", "Down", "stairs"} {
		if strings.Contains(got, s) {
			t.Errorf("%q is in the report", s)
		}
	}
	if !strings.Contains(got, "about") || !strings.Contains(got, "/last_kmsg\n") {
		t.Errorf("report %q", got)
	}
	for range 3000 {
		fmt.Fprintln(l, strings.Repeat("x", 100))
	}
	if len(l.kept) > logKept {
		t.Errorf("%d bytes kept", len(l.kept))
	}
}
