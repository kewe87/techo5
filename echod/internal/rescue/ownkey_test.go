//go:build linux

package rescue

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"html"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// sampleOwnKey is 32 bytes that look like a public key, for pages that only show one.
var sampleOwnKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, ed25519.PublicKeySize))

var sampleFingerprint = fingerprint(sampleOwnKey)

// keyWaits has a key wait that the visitor uploaded.
func keyWaits(_ *testing.T, v *visit) {
	var by *session
	for _, x := range v.s.sessions {
		by = x
	}
	v.s.waiting = &waitingKey{key: sampleOwnKey, by: by, until: v.s.now().Add(keyWait), stop: func() {}}
}

// othersKeyWaits is one that somebody else uploaded.
func othersKeyWaits(_ *testing.T, v *visit) {
	v.s.waiting = &waitingKey{key: sampleOwnKey, by: &session{}, until: v.s.now().Add(keyWait), stop: func() {}}
}

// capsFor is a device's list of keys as sysfs writes it on a kernel whose long has wordBits.
func capsFor(wordBits int, codes ...int) string {
	longs := []uint64{0}
	for _, c := range codes {
		for len(longs) <= c/wordBits {
			longs = append(longs, 0)
		}
		longs[c/wordBits] |= 1 << (c % wordBits)
	}
	var out []string
	for _, l := range slices.Backward(longs) {
		out = append(out, strconv.FormatUint(l, 16))
	}
	return strings.Join(out, " ") + "\n"
}

// hasKeys has the kernel list keys for an input device.
func hasKeys(t *testing.T, p Paths, name string, codes ...int) {
	t.Helper()
	put(t, filepath.Join(p.InputClass, name, "device", "capabilities", "key"), []byte(capsFor(strconv.IntSize, codes...)))
}

func keyKept(content string) func(*testing.T, *visit) {
	return func(t *testing.T, v *visit) {
		put(t, filepath.Join(v.s.Guard.p.Store, ownKeyFile), []byte(content))
	}
}

// otherSigner is a key that is not the release's, and its public half as it is uploaded.
func otherSigner(t *testing.T) (signer, string) {
	t.Helper()
	was := releaseKey
	s := testSigner(t)
	pub := releaseKey
	releaseKey = was
	return s, pub
}

// buttons stands in input devices for a device's: pipes the test writes events into. event0 has the volume
// keys and no action button; event1 and event2 have the action button.
type buttons struct {
	t    *testing.T
	devs []*os.File
}

func inputs(t *testing.T, p Paths) *buttons {
	t.Helper()
	b := &buttons{t: t}
	if err := os.MkdirAll(p.Input, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"event0", "event1", "event2"} {
		file := filepath.Join(p.Input, name)
		if err := syscall.Mkfifo(file, 0o600); err != nil {
			t.Fatal(err)
		}
		// Open both ways: opening to read does not wait then, and there is no end of file.
		f, err := os.OpenFile(file, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		b.devs = append(b.devs, f)
	}
	hasKeys(t, p, "event0", 113, 114, 115)
	hasKeys(t, p, "event1", keyAction)
	hasKeys(t, p, "event2", 114, 115, keyAction)
	return b
}

func (b *buttons) send(dev int, typ, code uint16, value int32) {
	b.t.Helper()
	e := make([]byte, eventSize)
	at := eventSize - 8
	binary.NativeEndian.PutUint16(e[at:], typ)
	binary.NativeEndian.PutUint16(e[at+2:], code)
	binary.NativeEndian.PutUint32(e[at+4:], uint32(value))
	if _, err := b.devs[dev].Write(e); err != nil {
		b.t.Fatal(err)
	}
}

func (b *buttons) press() {
	b.t.Helper()
	b.send(1, evKey, keyAction, 1)
}

// read waits until what was sent to a device with the button has been taken from its pipe.
func (b *buttons) read() {
	b.t.Helper()
	for _, f := range b.devs[1:] {
		waitFor(b.t, "the events to be read", func() bool {
			c, err := f.SyscallConn()
			if err != nil {
				b.t.Fatal(err)
			}
			n := -1
			_ = c.Control(func(fd uintptr) { n, err = unix.IoctlGetInt(int(fd), unix.TIOCINQ) })
			return err == nil && n == 0
		})
	}
	time.Sleep(20 * time.Millisecond) // and looked at
}

// forget takes out of the pipes what nobody read: an input device keeps nothing for a reader that opens it
// later, and a pipe does.
func (b *buttons) forget() {
	b.t.Helper()
	for _, f := range b.devs {
		c, err := f.SyscallConn()
		if err != nil {
			b.t.Fatal(err)
		}
		n := 0
		_ = c.Control(func(fd uintptr) { n, err = unix.IoctlGetInt(int(fd), unix.TIOCINQ) })
		if err == nil && n > 0 {
			_, err = f.Read(make([]byte, n))
		}
		if err != nil {
			b.t.Fatal(err)
		}
	}
}

// sendKey uploads a file as a key.
func (v *visit) sendKey(token string, file []byte) (int, string) {
	v.t.Helper()
	return v.sendKeyAs(nil, token, file)
}

func (v *visit) sendKeyAs(change func(*http.Request), token string, file []byte) (int, string) {
	v.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("token", token)
	p, err := w.CreateFormFile("key", "key.pub")
	if err != nil {
		v.t.Fatal(err)
	}
	_, _ = p.Write(file)
	_ = w.Close()
	return v.do(http.MethodPost, "/key", w.FormDataContentType(), &b, change)
}

// clock is a server's time, which a test moves on.
type clock struct {
	mu    sync.Mutex
	ahead time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.ahead)
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ahead += d
}

// keyed is a signed-in visitor at a device with buttons and a ring.
func keyed(t *testing.T) (*Guard, *visit, *buttons, string) {
	t.Helper()
	g := device(t)
	for _, attr := range []string{"frame", "boot_animation", "led_current"} {
		put(t, filepath.Join(g.p.Ring, attr), nil)
	}
	b := inputs(t, g.p)
	v := visitor(t, g)
	v.signIn()
	return g, v, b, v.token()
}

func (v *visit) waits() bool {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	return v.s.waiting != nil
}

// confirmKey uploads a key and presses the button for it.
func confirmKey(t *testing.T, v *visit, b *buttons, token, key string) {
	t.Helper()
	if code, page := v.sendKey(token, []byte(key)); code != http.StatusOK || !v.waits() {
		t.Fatalf("uploading the key: %d, %.300s", code, page)
	}
	b.press()
	waitFor(t, "the key to be confirmed", func() bool { return !v.waits() })
}

func frame(t *testing.T, g *Guard) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(g.p.Ring, "frame"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func stored(g *Guard) string {
	b, _ := os.ReadFile(filepath.Join(g.p.Store, ownKeyFile))
	return strings.TrimSpace(string(b))
}

func ringOf(l Light) string {
	c := lights[l]
	return strings.Repeat(hex.EncodeToString(c[:]), ringSegments)
}

// refusedEverywhere holds that a release signed with another key than the release's is not taken.
func refusedEverywhere(t *testing.T, g *Guard, v *visit, token string, s signer) {
	t.Helper()
	m, sig := s.release(t, "v1.0.20", nil, newImage)
	if _, page := v.send(token, m, sig, newImage); !strings.Contains(page, say(en, "err_manifest")) {
		t.Error("an upload signed with a key that does not count was taken")
	}
	if _, err := g.Take(m, sig, bytes.NewReader(newImage)); !errors.Is(err, errManifest) {
		t.Errorf("Take: %v", err)
	}
}

func TestKeyCountsOnlyAfterTheButton(t *testing.T) {
	g, v, b, token := keyed(t)
	theirs, pub := otherSigner(t)
	v.s.light(LightReady)
	refusedEverywhere(t, g, v, token, theirs)
	v.s.light(LightReady)

	if code, _ := v.sendKey(token, []byte(pub+"\n")); code != http.StatusOK {
		t.Fatalf("uploading the key: %d", code)
	}
	page := v.get("/")
	for _, want := range []string{say(en, "key_press"), say(en, "key_press_warn"), fingerprint(pub), `http-equiv="refresh" content="5"`, `action="/key-cancel"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the waiting page lacks %q", want)
		}
	}
	// The page loads itself again, so there is nothing on it to type or pick.
	for _, not := range []string{`type="file"`, `type="password"`, `type="url"`, `name="ssid"`, `name="other"`, `<button class=""`} {
		if strings.Contains(page, not) {
			t.Errorf("the waiting page has %q", not)
		}
	}
	if got := frame(t, g); got != ringOf(LightKey) {
		t.Errorf("the ring while waiting: %s", got)
	}
	// The network's state does not take the ring from it.
	v.s.light(LightAP)
	if got := frame(t, g); got != ringOf(LightKey) {
		t.Errorf("the ring after a change of the network: %s", got)
	}
	refusedEverywhere(t, g, v, token, theirs)
	if stored(g) != "" {
		t.Fatal("the key was kept without a press")
	}
	if got := frame(t, g); got != ringOf(LightKey) {
		t.Errorf("the ring after something failed meanwhile: %s", got)
	}

	b.press()
	waitFor(t, "the key to be confirmed", func() bool { return !v.waits() })
	if got := stored(g); got != pub {
		t.Fatalf("stored %q", got)
	}
	st, err := os.Stat(filepath.Join(g.p.Store, ownKeyFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the key's file: %v, %v", st, err)
	}
	if got := frame(t, g); got != ringOf(LightFault) {
		t.Errorf("the ring did not go back to what it was: %s", got)
	}
	page = v.get("/")
	said := say(en, "key_accepted") + ` <code>` + fingerprint(pub) + `</code></p><p>` + say(en, "key_not_mine") + `</p><form method="post" action="/key-remove">`
	for _, want := range []string{said, say(en, "key_active"), say(en, "key_remove"), say(en, "key_http")[:30]} {
		if !strings.Contains(page, esc(want)) && !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, `http-equiv="refresh"`) {
		t.Error("the page goes on reloading")
	}
	// The button beside the news removes it.
	v.post("/key-remove", url.Values{"token": {token}})
	if stored(g) != "" || strings.Contains(v.get("/"), say(en, "key_not_mine")) {
		t.Error("the key is not removed")
	}
}

func TestKeyLapses(t *testing.T) {
	t.Run("a press too late", func(t *testing.T) {
		g, v, b, token := keyed(t)
		_, pub := otherSigner(t)
		c := &clock{}
		v.s.now = c.now
		if code, _ := v.sendKey(token, []byte(pub)); code != http.StatusOK || !v.waits() {
			t.Fatalf("uploading the key: %d", code)
		}
		c.pass(keyWait)
		b.press()
		waitFor(t, "the key to be forgotten", func() bool { return !v.waits() })
		if stored(g) != "" {
			t.Error("a press after two minutes counted")
		}
		if !strings.Contains(v.get("/"), say(en, "key_expired")) {
			t.Error("the page does not say that the key lapsed")
		}
	})
	t.Run("no press at all", func(t *testing.T) {
		g, v, b, token := keyed(t)
		_, pub := otherSigner(t)
		v.s.keyFor = 50 * time.Millisecond
		v.s.light(LightReady)
		if code, _ := v.sendKey(token, []byte(pub)); code != http.StatusOK {
			t.Fatalf("uploading the key: %d", code)
		}
		waitFor(t, "the key to be forgotten", func() bool { return !v.waits() })
		if got := frame(t, g); got != ringOf(LightReady) {
			t.Errorf("the ring: %s", got)
		}
		b.press()
		b.send(1, evKey, keyAction, 0)
		if stored(g) != "" {
			t.Error("the key was kept")
		}
	})
	t.Run("a new key after it", func(t *testing.T) {
		g, v, b, token := keyed(t)
		_, first := otherSigner(t)
		_, second := otherSigner(t)
		c := &clock{}
		v.s.now = c.now
		if code, _ := v.sendKey(token, []byte(first)); code != http.StatusOK {
			t.Fatalf("the first: %d", code)
		}
		c.pass(keyWait + keyPause + time.Second)
		confirmKey(t, v, b, token, second)
		if got := stored(g); got != second {
			t.Errorf("stored %q", got)
		}
	})
}

// A wait ends, and somebody else is quick with a key of their own: whoever now presses the button, for the key
// they saw, confirms nothing.
func TestNoKeySlipsIntoALapsedOnesPlace(t *testing.T) {
	for name, lapsed := range map[string]func(t *testing.T, v *visit, c *clock, token string){
		"the time ran out": func(_ *testing.T, _ *visit, c *clock, _ string) { c.pass(keyWait) },
		"it was cancelled": func(t *testing.T, v *visit, _ *clock, token string) {
			if code, _ := v.post("/key-cancel", url.Values{"token": {token}}); code != http.StatusOK || v.waits() {
				t.Fatalf("cancelling: %d", code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, v, b, token := keyed(t)
			_, mine := otherSigner(t)
			_, theirs := otherSigner(t)
			c := &clock{}
			v.s.now = c.now
			if code, _ := v.sendKey(token, []byte(mine)); code != http.StatusOK {
				t.Fatalf("the first: %d", code)
			}
			lapsed(t, v, c, token)
			code, page := v.sendKey(token, []byte(theirs))
			if code != http.StatusConflict || !strings.Contains(page, esc(say(en, "err_key_pause"))+" 60 s.") {
				t.Errorf("a key at once after it: %d", code)
			}
			if v.waits() {
				t.Fatal("it waits")
			}
			b.press() // late, for the first one
			time.Sleep(20 * time.Millisecond)
			if stored(g) != "" {
				t.Fatalf("a press confirmed %q", stored(g))
			}
			b.forget()
			c.pass(keyPause - 2*time.Second)
			if code, page := v.sendKey(token, []byte(theirs)); code != http.StatusConflict || v.waits() || !strings.Contains(page, esc(say(en, "err_key_pause"))) {
				t.Errorf("shortly before the pause ends: %d", code)
			}
			c.pass(3 * time.Second)
			if page := v.get("/"); strings.Contains(page, esc(say(en, "err_key_pause"))+" ") && !strings.Contains(page, `class="banner`) {
				t.Error("the page still tells of a pause")
			}
			confirmKey(t, v, b, token, theirs)
			if stored(g) != theirs {
				t.Error("after the pause no key is taken")
			}
		})
	}
}

func TestOnlyTheUploaderCancels(t *testing.T) {
	g, v, _, token := keyed(t)
	_, pub := otherSigner(t)
	other := visitor(t, g)
	other.s, other.url = v.s, v.url
	other.signIn()
	if code, _ := v.sendKey(token, []byte(pub)); code != http.StatusOK {
		t.Fatalf("uploading the key: %d", code)
	}
	if page := other.get("/"); strings.Contains(page, `action="/key-cancel"`) || !strings.Contains(page, fingerprint(pub)) {
		t.Error("another browser is offered to cancel, or is not told of the key")
	}
	code, page := other.post("/key-cancel", url.Values{"token": {other.token()}})
	if code != http.StatusForbidden || !strings.Contains(page, esc(say(en, "err_key_not_yours"))) || !v.waits() {
		t.Errorf("another browser cancels: %d", code)
	}
	v.post("/key-cancel", url.Values{"token": {token}})
	if v.waits() || stored(g) != "" || !strings.Contains(v.get("/"), esc(say(en, "key_cancelled"))) {
		t.Error("its own browser does not cancel it")
	}
}

// While something runs the ring shows that, and the page says so; a press counts, and is answered then and
// after it.
func TestPressWhileSomethingRuns(t *testing.T) {
	g, v, b, token := keyed(t)
	_, pub := otherSigner(t)
	if code, _ := v.sendKey(token, []byte(pub)); code != http.StatusOK {
		t.Fatalf("uploading the key: %d", code)
	}
	v.s.begin("install")
	if page := v.get("/"); !strings.Contains(page, esc(say(en, "key_press_busy"))) || strings.Contains(page, esc(say(en, "key_press_text"))) || strings.Contains(page, `action="/restart"`) {
		t.Error("the page does not say what the ring shows while something runs")
	}
	if got := frame(t, g); got != ringOf(LightWork) {
		t.Errorf("the ring: %s", got)
	}
	b.press()
	waitFor(t, "the key to be confirmed", func() bool { return !v.waits() })
	said := say(en, "key_accepted") + ` <code>` + fingerprint(pub) + `</code>`
	if page := v.get("/"); !strings.Contains(page, said) || strings.Contains(page, `action="/key-remove"`) {
		t.Error("the press is not answered while something runs, or offers what is refused then")
	}
	v.s.end("done_slot", nil)
	if page := v.get("/"); !strings.Contains(page, said) || !strings.Contains(page, say(en, "done_slot")) || !strings.Contains(page, say(en, "key_not_mine")) {
		t.Error("after it, one of the two is not said")
	}
}

// The key's file has its name before the directory is on the flash: what the page says goes by what counts.
func TestKeyThatIsKeptThoughTheWriteFailed(t *testing.T) {
	for name, c := range map[string]struct {
		op     string
		rename bool
		says   string
		kept   bool
	}{
		"after the rename": {"rename " + ownKeyFile, true, "key_accepted", true},
		"before it":        {"write " + ownKeyFile, false, "err_key_save", false},
	} {
		t.Run(name, func(t *testing.T) {
			g, v, b, token := keyed(t)
			_, pub := otherSigner(t)
			g.fault = func(op string, _ int) (int, error) {
				if op != c.op {
					return 0, nil
				}
				if c.rename {
					file := filepath.Join(g.p.Store, ownKeyFile)
					if err := os.Rename(file+".tmp", file); err != nil {
						t.Error(err)
					}
				}
				return 0, errPower
			}
			confirmKey(t, v, b, token, pub)
			if (stored(g) == pub) != c.kept {
				t.Fatalf("stored %q", stored(g))
			}
			page := v.get("/")
			if !strings.Contains(page, esc(say(en, c.says))) || strings.Contains(page, say(en, "err_key_save")) == c.kept {
				t.Errorf("the page does not say %s", c.says)
			}
		})
	}
}

// The command the page shows prints, from the public key's file, what the page shows of that key.
func TestFingerprintCommand(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	g, v, _, token := keyed(t)
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pkix, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(pub)
	asPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkix}))
	shown := regexp.MustCompile(`<code class="cmd" tabindex="0">([^<]*)</code>`)
	before := shown.FindStringSubmatch(v.get("/"))
	if code, _ := v.sendKey(token, []byte(key)); code != http.StatusOK || !exists(filepath.Join(g.p.Store, storeMarker)) {
		t.Fatalf("uploading the key: %d", code)
	}
	waiting := shown.FindStringSubmatch(v.get("/"))
	if before == nil || waiting == nil || before[1] != waiting[1] {
		t.Fatal("the command is not there before the upload and while the key waits")
	}
	command := html.UnescapeString(waiting[1])
	for name, content := range map[string]string{
		"base64": key + "\n", "base64 with a byte order mark": "\ufeff" + key + "\r\n",
		"PEM": asPEM, "PEM with Windows ends": strings.ReplaceAll(asPEM, "\n", "\r\n"),
	} {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "key.pub"), []byte(content))
		run := exec.Command("sh", "-c", command)
		run.Dir = dir
		out, err := run.CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != fingerprint(key) {
			t.Errorf("%s: %q, %v, want %q", name, got, err, fingerprint(key))
		}
	}
}

// A device whose input devices have no action button is not waited for.
func TestNoDeviceHasTheButton(t *testing.T) {
	g, v, b, token := keyed(t)
	_, pub := otherSigner(t)
	for _, name := range []string{"event0", "event1", "event2"} {
		hasKeys(t, g.p, name, 113, 114, 115)
	}
	code, page := v.sendKey(token, []byte(pub))
	if code != http.StatusServiceUnavailable || !strings.Contains(page, esc(say(en, "err_key_button"))) || v.waits() {
		t.Errorf("%d, waiting: %v", code, v.waits())
	}
	b.press()
	if stored(g) != "" {
		t.Error("the key was kept")
	}
}

func TestHasKey(t *testing.T) {
	for name, c := range map[string]struct {
		list string
		bits int
		want bool
	}{
		"32-bit, the button":            {"400 0 0 0 0\n", 32, true},
		"32-bit, more above":            {"1000000 0 400 0 0 0 0\n", 32, true},
		"32-bit, the bit beside":        {"200 0 0 0 0", 32, false},
		"32-bit, the word beside":       {"400 0 0 0", 32, false},
		"32-bit, volume keys":           {"e0000 0 0 0", 32, false},
		"32-bit, a 64-bit list":         {"400 0 0", 32, false},
		"64-bit, the button":            {"400 0 0\n", 64, true},
		"64-bit, more above":            {"3 400 0 0", 64, true},
		"64-bit, a 32-bit list":         {"400 0 0 0 0", 64, false},
		"nothing":                       {"", 32, false},
		"not a number":                  {"x 0 0 0 0", 32, false},
		"too wide for the long":         {"100000400 0 0 0 0", 32, false},
		"as written for a 32-bit":       {capsFor(32, keyAction, 114), 32, true},
		"as written for a 64-bit":       {capsFor(64, keyAction, 114), 64, true},
		"as written without the button": {capsFor(32, 114, 115), 32, false},
	} {
		if got := hasKey(c.list, keyAction, c.bits); got != c.want {
			t.Errorf("%s: %q: %v", name, c.list, got)
		}
	}
}

func TestOnlyTheActionButtonGoingDownCounts(t *testing.T) {
	g, v, b, token := keyed(t)
	_, pub := otherSigner(t)
	if code, _ := v.sendKey(token, []byte(pub)); code != http.StatusOK {
		t.Fatalf("uploading the key: %d", code)
	}
	// A button that was held before: it repeats and is let go, and never goes down.
	b.send(1, evKey, keyAction, 2)
	b.send(1, evKey, keyAction, 2)
	b.send(1, evKey, keyAction, 0)
	// Other keys, and the same number of another kind of event.
	for _, code := range []uint16{113, 114, 115, 116} {
		b.send(0, evKey, code, 1)
		b.send(2, evKey, code, 1)
	}
	b.send(2, 3, keyAction, 1)
	// A device that does not have the button is not listened to, whatever it sends.
	b.send(0, evKey, keyAction, 1)
	b.read()
	if !v.waits() || stored(g) != "" {
		t.Fatal("something else than a press of the action button counted")
	}
	// And they are listened to: the press does count, on any of the devices.
	b.send(2, evKey, keyAction, 1)
	waitFor(t, "the key to be confirmed", func() bool { return !v.waits() })
	if stored(g) != pub {
		t.Error("the press did not count")
	}
}

func TestSecondKeyIsRefused(t *testing.T) {
	g, v, b, token := keyed(t)
	_, first := otherSigner(t)
	_, second := otherSigner(t)
	// From another browser, which signed in by itself.
	other := visitor(t, g)
	other.s, other.url = v.s, v.url
	other.signIn()
	otherToken := other.token()
	if code, _ := v.sendKey(token, []byte(first)); code != http.StatusOK {
		t.Fatalf("the first: %d", code)
	}
	code, page := other.sendKey(otherToken, []byte(second))
	if code != http.StatusConflict || !strings.Contains(page, say(en, "err_key_waiting")) || !strings.Contains(page, fingerprint(first)) || strings.Contains(page, fingerprint(second)) {
		t.Errorf("a second key: %d", code)
	}
	b.press()
	waitFor(t, "the key to be confirmed", func() bool { return !v.waits() })
	if got := stored(g); got != first {
		t.Errorf("stored %q, want the first", got)
	}
}

func TestPrivateKeysAreRefused(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	// The words are put together so that nothing here looks like a key to whoever scans the source.
	armor := func(kind, body string) string {
		return "-----BEGIN " + kind + "-----\n" + body + "\n-----END " + kind + "-----\n"
	}
	secret := "PRIVATE" + " KEY"
	spaced := bytes.Clone(priv) // bytes of a key that a trim would take away
	spaced[0], spaced[len(spaced)-1] = '\n', ' '
	for name, file := range map[string]string{
		"64 bytes with space around": string(spaced),
		"64 bytes in base64":         b64(priv),
		"64 bytes as they are":       string(priv),
		"64 bytes in hex":            hex.EncodeToString(priv),
		"PEM":                        armor(secret, b64(der)),
		"PKCS8 in base64":            b64(der),
		"PKCS8 as it is":             string(der),
		"OpenSSH":                    armor("OPENSSH "+secret, "c2FtcGxl"),
		"minisign":                   "untrusted comment: minisign encrypted " + "secret key\nc2FtcGxl",
		"beside the public":          b64(pub) + "\n" + armor(secret, b64(der)),
		"too large as well":          armor(secret, strings.Repeat("A", 2*maxKeyFile)),
	} {
		t.Run(name, func(t *testing.T) {
			g, v, b, token := keyed(t)
			code, page := v.sendKey(token, []byte(file))
			if code != http.StatusBadRequest || !strings.Contains(page, say(en, "err_key_private")) {
				t.Errorf("%d, and the page does not warn", code)
			}
			if v.waits() {
				t.Fatal("it waits for the button")
			}
			b.press()
			if exists(filepath.Join(g.p.Store, ownKeyFile)) {
				t.Error("it was kept")
			}
			v.s.Log.mu.Lock()
			defer v.s.Log.mu.Unlock()
			// The longest line of it that is not the armor's: plain bytes break into lines anywhere.
			long := ""
			for line := range strings.SplitSeq(file, "\n") {
				if len(line) > len(long) && !strings.HasPrefix(line, "-----") && !strings.HasPrefix(line, "untrusted") {
					long = line
				}
			}
			if len(long) >= 8 && (strings.Contains(v.out.String(), long) || strings.Contains(page, long)) {
				t.Error("it is in the log or on the page")
			}
			if !strings.Contains(v.out.String(), "a private key was uploaded") {
				t.Error("the log does not say what happened")
			}
		})
	}
}

func TestKeyForms(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := base64.StdEncoding.EncodeToString(pub)
	pkix, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	asPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkix}))
	for name, file := range map[string]string{
		"base64": want, "with a line's end": want + "\r\n", "with a byte order mark": "\ufeff" + want + "\n", "PEM": asPEM,
	} {
		if got, err := parseKey([]byte(file)); err != nil || got != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	weak, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := x509.MarshalPKIXPublicKey(&weak.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{
		"nothing": "", "text": "hello", "31 bytes": base64.StdEncoding.EncodeToString(pub[:31]),
		"33 bytes": base64.StdEncoding.EncodeToString(append(bytes.Clone(pub), 1)), "64 digits of hex": hex.EncodeToString(pub),
		"RSA": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: other})), "two keys": asPEM + asPEM,
		"a certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pkix})),
	} {
		if got, err := parseKey([]byte(file)); !errors.Is(err, errNotKey) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	sum := sha256.Sum256(pub)
	if got := strings.ReplaceAll(fingerprint(want), " ", ""); !strings.EqualFold(got, hex.EncodeToString(sum[:8])) || len(fingerprint(want)) != 19 {
		t.Errorf("fingerprint %q", fingerprint(want))
	}
}

func TestKeyUploadRefused(t *testing.T) {
	_, pub := otherSigner(t)
	refused := func(t *testing.T, v *visit, code int, page string, status int, key string) {
		t.Helper()
		if code != status || !strings.Contains(page, esc(say(en, key))) || v.waits() {
			t.Errorf("%d, waiting: %v, want %d and %s", code, v.waits(), status, key)
		}
	}
	t.Run("not a key, too large, the release's", func(t *testing.T) {
		_, v, _, token := keyed(t)
		testSigner(t)
		code, page := v.sendKey(token, []byte("hello"))
		refused(t, v, code, page, http.StatusBadRequest, "err_key")
		code, page = v.sendKey(token, []byte(pub+strings.Repeat("\n", maxKeyFile)))
		refused(t, v, code, page, http.StatusBadRequest, "err_key")
		code, page = v.sendKey(token, bytes.Repeat([]byte("\n"), 4*maxForm))
		refused(t, v, code, page, http.StatusBadRequest, "err_key")
		code, page = v.sendKey(token, []byte(releaseKey))
		refused(t, v, code, page, http.StatusBadRequest, "err_key_builtin")
	})
	t.Run("no token", func(t *testing.T) {
		_, v, _, _ := keyed(t)
		for _, token := range []string{"", "x"} {
			code, page := v.sendKey(token, []byte(pub))
			refused(t, v, code, page, http.StatusForbidden, "err_token")
		}
		code, page := v.post("/key-remove", url.Values{})
		refused(t, v, code, page, http.StatusForbidden, "err_token")
	})
	t.Run("busy", func(t *testing.T) {
		g, v, _, token := keyed(t)
		put(t, filepath.Join(g.p.Store, ownKeyFile), []byte(pub))
		v.s.begin("install")
		code, page := v.sendKey(token, []byte(pub))
		refused(t, v, code, page, http.StatusConflict, "busy")
		code, page = v.post("/key-remove", url.Values{"token": {token}})
		refused(t, v, code, page, http.StatusConflict, "busy")
		if stored(g) != pub {
			t.Error("removed while something ran")
		}
	})
	t.Run("no input device", func(t *testing.T) {
		g := device(t)
		v := visitor(t, g)
		v.signIn()
		code, page := v.sendKey(v.token(), []byte(pub))
		refused(t, v, code, page, http.StatusServiceUnavailable, "err_key_button")
	})
	t.Run("no store", func(t *testing.T) {
		g := setup{noStore: true}.device(t)
		inputs(t, g.p)
		v := visitor(t, g)
		v.signIn()
		code, page := v.sendKey(v.token(), []byte(pub))
		refused(t, v, code, page, http.StatusConflict, "err_store")
		if strings.Contains(v.get("/"), `action="/key"`) || exists(g.p.Store) {
			t.Error("a key is offered a place where there is none")
		}
	})
}

// What is kept in the key's place and is no key is ignored: nothing but the release's key counts then.
func TestBrokenStoredKey(t *testing.T) {
	theirs, pub := otherSigner(t)
	for name, spoil := range map[string]func(t *testing.T, file string){
		"garbage":   func(t *testing.T, f string) { put(t, f, []byte("garbage\n")) },
		"empty":     func(t *testing.T, f string) { put(t, f, nil) },
		"31 bytes":  func(t *testing.T, f string) { put(t, f, []byte(base64.StdEncoding.EncodeToString(make([]byte, 31)))) },
		"too large": func(t *testing.T, f string) { put(t, f, []byte(pub+strings.Repeat("\n", maxKeyFile))) },
		"a directory": func(t *testing.T, f string) {
			put(t, filepath.Join(f, "x"), []byte(pub))
		},
		"a link": func(t *testing.T, f string) {
			put(t, f+".real", []byte(pub))
			if err := os.Symlink(f+".real", f); err != nil {
				t.Fatal(err)
			}
		},
		"another's file": func(t *testing.T, f string) {
			put(t, f, []byte(pub))
			was := ownerID
			t.Cleanup(func() { ownerID = was })
			ownerID = func() int { return os.Geteuid() + 1 }
		},
		"writable by others": func(t *testing.T, f string) {
			put(t, f, []byte(pub))
			if err := os.Chmod(f, 0o622); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, v, _, token := keyed(t)
			release := testSigner(t)
			spoil(t, filepath.Join(g.p.Store, ownKeyFile))
			if key, broken := g.ownKey(); key != "" || !broken {
				t.Fatalf("ownKey = %q, %v", key, broken)
			}
			if page := v.get("/"); !strings.Contains(page, say(en, "key_broken")) || strings.Contains(page, say(en, "key_counts")) {
				t.Error("the page does not say that what is kept is ignored")
			}
			refusedEverywhere(t, g, v, token, theirs)
			m, sig := release.release(t, "v1.0.20", nil, newImage)
			if fw, err := g.Take(m, sig, bytes.NewReader(newImage)); err != nil || fw.signer != "" {
				t.Errorf("the release's key: %v", err)
			}
			v.post("/key-remove", url.Values{"token": {token}})
			if key, broken := g.ownKey(); key != "" || broken {
				t.Errorf("after removing: %q, %v", key, broken)
			}
		})
	}
}

func TestOwnKeyFirmware(t *testing.T) {
	g, v, b, token := keyed(t)
	release := testSigner(t)
	theirs, pub := otherSigner(t)
	confirmKey(t, v, b, token, pub)

	sys := system(t)
	m, sig := theirs.release(t, "v1.0.20", sys, newImage)
	_, page := v.send(token, m, sig, newImage)
	if !strings.Contains(page, say(en, "ready_own")) || !strings.Contains(page, fingerprint(pub)) {
		t.Fatal("an upload signed with one's own key does not wait, or does not say so")
	}
	v.post("/install", url.Values{"token": {token}, "sum": {sum(newImage)}})
	v.idle()
	if inRecovery(t, g.p) != sum(newImage) {
		t.Fatal("it was not installed")
	}

	// The release's key counts as before, and nothing is said of it.
	m2, sig2 := release.release(t, "v1.0.21", sys, nil)
	if _, page := v.send(token, m2, sig2, sys); !strings.Contains(page, say(en, "ready")) || strings.Contains(page, say(en, "ready_own")) {
		t.Error("the release's key beside one's own")
	}
	v.post("/discard", url.Values{"token": {token}})

	// The newest release from the address built in is held to the release's key alone.
	was := fetchRelease
	defer func() { fetchRelease = was }()
	fetchRelease = func(_ context.Context, key string) (update.Manifest, error) { return update.ReadSigned(key, m, sig) }
	for _, kind := range []string{KindSystem, KindBoot} {
		if _, err := g.Fetch(t.Context(), kind, nil); err == nil || !strings.Contains(err.Error(), "not signed by the release key") {
			t.Errorf("Fetch %s of one's own release: %v", kind, err)
		}
	}

	// After the key is removed, what waited is gone, and nothing more of it is taken.
	v.send(token, m, sig, sys)
	v.s.mu.Lock()
	staged := v.s.staged
	v.s.mu.Unlock()
	if staged == nil || staged.signer != pub {
		t.Fatalf("staged %+v", staged)
	}
	held := *staged
	held.file = filepath.Join(t.TempDir(), "copy")
	put(t, held.file, sys)
	if _, page := v.post("/key-remove", url.Values{"token": {token}}); !strings.Contains(page, say(en, "key_removed")) {
		t.Error("the page does not say that the key is removed")
	}
	if exists(staged.file) || strings.Contains(v.get("/"), say(en, "ready_own")) || stored(g) != "" {
		t.Error("what was checked with the key is still there")
	}
	if code, _ := v.post("/install", url.Values{"token": {token}, "sum": {sum(sys)}}); code != http.StatusConflict {
		t.Errorf("installing it: %d", code)
	}
	if _, err := g.Install(t.Context(), held); !errors.Is(err, errManifest) {
		t.Errorf("Install after the key was removed: %v", err)
	}
	if slots, _ := Slots(g.p); slots[1].State != "good" {
		t.Errorf("a slot changed: %+v", slots)
	}
	refusedEverywhere(t, g, v, token, theirs)
}

// A new key takes the old one's place, and what the old one signed is not installed any more.
func TestAnotherKeyTakesItsPlace(t *testing.T) {
	g, v, b, token := keyed(t)
	first, pub1 := otherSigner(t)
	_, pub2 := otherSigner(t)
	confirmKey(t, v, b, token, pub1)
	m, sig := first.release(t, "v1.0.20", nil, newImage)
	v.send(token, m, sig, newImage)
	confirmKey(t, v, b, token, pub2)
	if code, _ := v.post("/install", url.Values{"token": {token}, "sum": {sum(newImage)}}); code != http.StatusConflict {
		t.Errorf("installing what the old key signed: %d", code)
	}
	if stored(g) != pub2 || inRecovery(t, g.p) != sum(oldImage) {
		t.Error("the new key is not the one, or something was written")
	}
	refusedEverywhere(t, g, v, token, first)
}

func TestOwnKeyByLink(t *testing.T) {
	g, v, b, token := keyed(t)
	testSigner(t)
	theirs, pub := otherSigner(t)
	s := newSite(t)
	s.publish(t, theirs, "files.example/one/", "https://cdn.example/one/", nil, newImage)
	s.publish(t, theirs, "files.example/two/", "https://cdn.example/two/", system(t), newImage)

	if page := v.load("https://files.example/one/manifest.json"); !strings.Contains(page, say(en, "err_manifest")) {
		t.Error("a link signed with a key that does not count was taken")
	}
	confirmKey(t, v, b, token, pub)
	if page := v.load("https://files.example/one/manifest.json"); !strings.Contains(page, say(en, "ready_own")) {
		t.Fatal("a link signed with one's own key does not wait")
	}

	if page := v.load("https://files.example/two/manifest.json"); !strings.Contains(page, say(en, "offer_system")) || !strings.Contains(page, say(en, "ready_own")) {
		t.Fatal("the offer does not say whose it is")
	}
	v.s.mu.Lock()
	o := *v.s.offer
	v.s.mu.Unlock()
	v.post("/key-remove", url.Values{"token": {token}})
	if code, _ := v.post("/offer", url.Values{"token": {token}, "sum": {o.Sum}, "kind": {KindBoot}}); code != http.StatusConflict {
		t.Errorf("taking the offer after the key was removed: %d", code)
	}
	if _, err := g.TakeOffer(t.Context(), o, KindBoot, nil); !errors.Is(err, errManifest) {
		t.Errorf("TakeOffer after the key was removed: %v", err)
	}
	if page := v.load("https://files.example/one/manifest.json"); !strings.Contains(page, say(en, "err_manifest")) {
		t.Error("a link was taken after the key was removed")
	}
}

func TestInputNodeIsAnInputDevice(t *testing.T) {
	g := device(t)
	for _, c := range []struct {
		name  string
		major uint32
	}{{"event0", 179}, {"../event0", inputMajor}, {"mmcblk0p11", inputMajor}} {
		if err := g.InputNode(c.name, c.major, 0); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s as %d: %v", c.name, c.major, err)
		}
	}
	put(t, filepath.Join(g.p.Input, "event3"), nil)
	if err := g.InputNode("event3", inputMajor, 67); err != nil {
		t.Errorf("a node that is there: %v", err)
	}
}

func TestEventSize(t *testing.T) {
	// struct input_event: two kernel longs of time, which are the int's size on Linux, and 8 bytes.
	if want := 2*(32<<(^uint(0)>>63))/8 + 8; eventSize != want {
		t.Errorf("eventSize = %d, want %d", eventSize, want)
	}
}
