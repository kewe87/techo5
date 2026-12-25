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
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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

func keyWaits(_ *testing.T, v *visit) {
	v.s.waiting = &waitingKey{key: sampleOwnKey, until: v.s.now().Add(keyWait), stop: func() {}}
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

// buttons stands in input devices for a device's: pipes the test writes events into.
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

// read waits until what was sent has been taken from the pipes.
func (b *buttons) read() {
	b.t.Helper()
	for _, f := range b.devs {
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
	for _, want := range []string{say(en, "key_press"), say(en, "key_press_warn"), fingerprint(pub), `http-equiv="refresh"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the waiting page lacks %q", want)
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
	for _, want := range []string{say(en, "key_accepted"), say(en, "key_active"), say(en, "key_remove"), fingerprint(pub)} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, `http-equiv="refresh"`) {
		t.Error("the page goes on reloading")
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
		c.pass(keyWait + time.Second)
		confirmKey(t, v, b, token, second)
		if got := stored(g); got != second {
			t.Errorf("stored %q", got)
		}
	})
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
	if code, _ := v.sendKey(token, []byte(first)); code != http.StatusOK {
		t.Fatalf("the first: %d", code)
	}
	// From another browser, which signed in by itself.
	other := visitor(t, g)
	other.s, other.url = v.s, v.url
	other.signIn()
	code, page := other.sendKey(other.token(), []byte(second))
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
