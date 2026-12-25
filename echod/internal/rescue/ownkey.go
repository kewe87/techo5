//go:build linux

package rescue

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// A key of one's own: whoever builds firmware of their own can have the device take it, with one public key
// beside the release's. The key comes in by the page and counts only after the action button on the device
// was pressed, so nobody can put it there from the network. Until then it is in memory only. It goes again by
// the page alone, which makes the device take less, not more.
//
// It counts for what a person brings, an upload or a link. The newest release from the address built in is the
// release's, and is held to its key alone.
//
// It is kept in the store, which the firmware that runs normally can write as well: like the rest of the
// device, the rescue system's partition included, it is in the hands of whatever runs there as root.
//
// The press stands for the fingerprint the page shows, so the page has to be believed. It goes over plain http:
// somebody on the way could swap the key and what is shown of it, and nothing here can tell. The page therefore
// advises the device's own network, with nothing else in it.
//
// After a wait ends without a press no other key can wait for a while: whoever is about to press for the key
// they saw would otherwise confirm the one that took its place.

const (
	ownKeyFile = "rescue-key.pub" // in the store: base64 of an Ed25519 public key, and a newline
	maxKeyFile = 4 << 10          // of an upload, and of the file in the store
	keyWait    = 2 * time.Minute  // for the press
	keyPause   = time.Minute      // after a wait without one
)

// printCommand prints, on a person's computer, the fingerprint the page shows of the public key in the file
// key.pub, base64 or PEM: both end in the key's 32 bytes.
const printCommand = `python3 -c "import sys,base64,hashlib;b=''.join(l.strip() for l in open(sys.argv[1],encoding='utf-8-sig') if not l.startswith('-'));h=hashlib.sha256(base64.b64decode(b)[-32:]).hexdigest()[:16].upper();print(h[:4],h[4:8],h[8:12],h[12:])" key.pub`

// ownerID is whose the file of the key has to be, this program's own: root's on the device.
var ownerID = os.Geteuid

// What can be wrong with a key, for the page to say in its own words.
var (
	errPrivateKey = errors.New("rescue: this is a private key")
	errNotKey     = errors.New("rescue: this is not an Ed25519 public key")
	// errKeyGone is firmware that was checked with a key of one's own that does not count any more.
	errKeyGone = fmt.Errorf("%w: the key it was checked with does not count any more", errManifest)
)

// parseKey is the public key in an uploaded file, as base64 the way ReleaseKey has it: the base64 itself, or
// a PEM block "PUBLIC KEY". Whatever looks like a private key is said to be one.
//
// A private key's seed alone is 32 bytes like a public key, and nothing tells them apart.
func parseKey(b []byte) (string, error) {
	text := bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\ufeff")))
	if looksPrivate(b, text) {
		return "", errPrivateKey
	}
	if block, rest := pem.Decode(text); block != nil {
		if block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
			return "", errNotKey
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if k, ok := pub.(ed25519.PublicKey); err == nil && ok {
			return base64.StdEncoding.EncodeToString(k), nil
		}
		return "", errNotKey
	}
	raw, err := base64.StdEncoding.DecodeString(string(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return "", errNotKey
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// looksPrivate is whether what was uploaded is, by the look of it, a private key: the words of an armored one,
// 64 bytes as they are or written as base64 or hex, or a PKCS#8 structure. file is what came, text the same
// without the space around it, which in a key of plain bytes may be part of the key.
func looksPrivate(file, text []byte) bool {
	up := bytes.ToUpper(text)
	for _, mark := range []string{"PRIVATE KEY", "SECRET KEY", "PRIVATE-LINES"} {
		if bytes.Contains(up, []byte(mark)) {
			return true
		}
	}
	joined := strings.Join(strings.Fields(string(text)), "")
	forms := [][]byte{file, text} // as written; what follows is decoded
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err := enc.DecodeString(joined); err == nil {
			forms = append(forms, raw)
		}
	}
	if raw, err := hex.DecodeString(joined); err == nil {
		forms = append(forms, raw)
	}
	for i, raw := range forms {
		// 64 characters of hex are 32 bytes written out, not a key of 64.
		if len(raw) == ed25519.PrivateKeySize && (i > 1 || !isHex(raw)) {
			return true
		}
		if _, err := x509.ParsePKCS8PrivateKey(raw); err == nil {
			return true
		}
	}
	return false
}

func isHex(b []byte) bool {
	_, err := hex.DecodeString(string(b))
	return err == nil
}

// fingerprint is how a person tells one key from another: the first 16 hex digits of the sha256 of the key's
// 32 bytes, in fours. "" for no key.
func fingerprint(key string) string {
	raw, err := base64.StdEncoding.DecodeString(key)
	if key == "" || err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:8]))
	return h[:4] + " " + h[4:8] + " " + h[8:12] + " " + h[12:]
}

// ownKey is the key of one's own that counts, or "". broken is something kept in its place that is no key,
// that is not this program's own file, or that others could write to: it is ignored, and the page says so.
func (g *Guard) ownKey() (key string, broken bool) {
	r, err := g.store()
	if err != nil {
		return "", false
	}
	defer r.Close()
	st, err := r.Lstat(ownKeyFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false
	case err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o022 != 0 || !ours(st) || st.Size() > maxKeyFile:
		return "", true
	}
	b, err := r.ReadFile(ownKeyFile)
	if err != nil {
		return "", true
	}
	raw, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(b)))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return "", true
	}
	return base64.StdEncoding.EncodeToString(raw), false
}

func ours(st fs.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == ownerID()
}

func (g *Guard) putOwnKey(key string) error { return g.Put(ownKeyFile, []byte(key+"\n"), 0o600) }

func (g *Guard) removeOwnKey() error { return g.Remove(ownKeyFile) }

// stands is whether the key something was checked with still counts; signer "" is the release's, which does
// always.
func (g *Guard) stands(signer string) bool {
	if signer == "" {
		return true
	}
	own, _ := g.ownKey()
	return own == signer
}

// signed is a manifest signed with the release's key, or else with the one of one's own, which signer then is.
func (g *Guard) signed(body, sig []byte) (m update.Manifest, signer string, err error) {
	if m, err = update.ReadSigned(releaseKey, body, sig); err == nil {
		return m, "", nil
	}
	if own, _ := g.ownKey(); own != "" {
		if theirs, e := update.ReadSigned(own, body, sig); e == nil {
			slog.Warn("rescue: this release is signed with the key of one's own", "version", theirs.Version, "fingerprint", fingerprint(own))
			return theirs, own, nil
		}
	}
	return m, "", err
}

// --- The key that waits for the button.

// waitingKey is a key that was uploaded and does not count yet.
type waitingKey struct {
	key   string
	by    *session // that uploaded it, and alone can cancel it
	until time.Time
	stop  context.CancelFunc // ends the watch over the buttons
}

// The methods below are called with s.mu held. The times are read and compared with the monotonic clock, which
// the time server does not move.

// expire forgets a waiting key whose time is up, whether or not its timer has said so.
func (s *Server) expire() {
	if w := s.waiting; w != nil && !s.now().Before(w.until) {
		s.giveUp(w.until, note{key: "key_expired", bad: true})
	}
}

// giveUp ends a wait without a press, at from: for a while no other key can wait.
func (s *Server) giveUp(from time.Time, n note) {
	s.pauseUntil = from.Add(keyPause)
	s.endWaiting(n)
}

// endWaiting forgets the waiting key, and says with n how that went. While something runs, whose end has a
// sentence of its own, n is kept beside it.
func (s *Server) endWaiting(n note) {
	s.waiting.stop()
	s.waiting = nil
	if s.job == "" {
		s.note, s.keyNote = n, note{}
	} else {
		s.keyNote = n
	}
	s.paint()
}

// dropStale forgets firmware and an offer that were checked with a key that does not count any more.
func (s *Server) dropStale() {
	if fw := s.staged; fw != nil && !s.Guard.stands(fw.signer) {
		s.Guard.Unstage(fw.file)
		s.staged = nil
	}
	if s.offer != nil && !s.Guard.stands(s.offer.signer) {
		s.offer = nil
	}
}

// offerKey has a key wait for the press. refused is the key of the page's words for why not, and pause how long
// that lasts when it is only for a while.
func (s *Server) offerKey(key string, by *session) (refused string, pause time.Duration, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	switch left := s.pauseUntil.Sub(s.now()); {
	case s.job != "":
		return "busy", 0, http.StatusConflict
	case s.waiting != nil:
		return "err_key_waiting", 0, http.StatusConflict
	case left > 0:
		return "err_key_pause", left, http.StatusConflict
	case key == releaseKey:
		return "err_key_builtin", 0, http.StatusBadRequest
	case !s.Guard.stored():
		return "err_store", 0, http.StatusConflict
	}
	ctx, stop := context.WithTimeout(context.Background(), s.keyFor)
	// Watched from here on: a press before this is none for this key.
	pressed, err := s.Guard.presses(ctx, keyAction)
	if err != nil {
		stop()
		slog.Error("rescue: a key cannot be confirmed", "err", err)
		return "err_key_button", 0, http.StatusServiceUnavailable
	}
	w := &waitingKey{key: key, by: by, until: s.now().Add(s.keyFor), stop: stop}
	s.waiting, s.note, s.keyNote = w, note{}, note{}
	s.paint()
	slog.Info("rescue: a key waits for the action button", "fingerprint", fingerprint(key))
	safe.Go("rescue key", func() {
		select {
		case <-pressed:
			s.confirm(w)
		case <-ctx.Done():
			s.lapse(w)
		}
	})
	return "", 0, 0
}

// confirm makes the waiting key count: the button was pressed.
func (s *Server) confirm(w *waitingKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	if s.waiting != w {
		return
	}
	err := s.Guard.putOwnKey(w.key)
	// What counts is what is there now: a write can fail after the new file has its name.
	own, _ := s.Guard.ownKey()
	n := note{key: "key_accepted", print: fingerprint(w.key)}
	if own != w.key {
		n = note{key: "err_key_save", bad: true}
	}
	if err != nil {
		slog.Error("rescue: keeping the key", "err", err, "counts", own == w.key)
		n.detail = err.Error()
	} else {
		slog.Info("rescue: the button was pressed, the key counts from now on", "fingerprint", fingerprint(w.key))
	}
	s.dropStale()
	s.endWaiting(n)
}

// lapse is the end of the wait without a press.
func (s *Server) lapse(w *waitingKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == w {
		slog.Info("rescue: the button was not pressed, the key is forgotten")
		s.giveUp(w.until, note{key: "key_expired", bad: true})
	}
}

// --- The page's requests.

// cancelKey forgets the waiting key, for whoever uploaded it and nobody else.
func (s *Server) cancelKey(w http.ResponseWriter, r *http.Request) {
	by, _ := r.Context().Value(sessionKey{}).(*session)
	s.mu.Lock()
	s.expire()
	k := s.waiting
	if k != nil && k.by == by {
		slog.Info("rescue: the waiting key was cancelled")
		s.giveUp(s.now(), note{key: "key_cancelled"})
	}
	s.mu.Unlock()
	if k != nil && k.by != by {
		s.refuse(w, r, http.StatusForbidden, "err_key_not_yours")
		return
	}
	home(w, r)
}

// uploadKey takes a public key in, to wait for the button.
func (s *Server) uploadKey(w http.ResponseWriter, r *http.Request) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		s.refuse(w, r, http.StatusBadRequest, "err_key")
		return
	}
	r.Body = &patientReader{ReadCloser: http.MaxBytesReader(w, r.Body, maxForm), c: http.NewResponseController(w)}
	refuse := func(status int, key string) {
		s.letFinish(w, r)
		s.refuse(w, r, status, key)
	}
	parts, err := r.MultipartReader()
	if err != nil {
		refuse(http.StatusBadRequest, "err_key")
		return
	}
	p, err := parts.NextPart()
	if err != nil {
		refuse(http.StatusBadRequest, "err_key")
		return
	}
	token, err := io.ReadAll(io.LimitReader(p, 1<<10))
	if err != nil || p.FormName() != "token" || !tokenRight(r, string(token)) {
		refuse(http.StatusForbidden, "err_token")
		return
	}
	if p, err = parts.NextPart(); err != nil || p.FormName() != "key" || p.FileName() == "" {
		refuse(http.StatusBadRequest, "err_key")
		return
	}
	b, err := io.ReadAll(io.LimitReader(p, maxKeyFile+1))
	defer clear(b) // it may be what should not be here
	if err != nil {
		refuse(http.StatusBadRequest, "err_key")
		return
	}
	key, err := parseKey(b)
	switch {
	case errors.Is(err, errPrivateKey): // said first, whatever its size
		slog.Warn("rescue: a private key was uploaded in place of a public one; it was not kept")
		refuse(http.StatusBadRequest, "err_key_private")
		return
	case len(b) > maxKeyFile || err != nil:
		refuse(http.StatusBadRequest, "err_key")
		return
	}
	by, _ := r.Context().Value(sessionKey{}).(*session)
	switch why, pause, status := s.offerKey(key, by); {
	case why == "":
		home(w, r)
	case pause > 0:
		s.letFinish(w, r)
		s.say(w, r, status, note{key: why, after: spell(pause) + ".", bad: true})
	default:
		refuse(status, why)
	}
}

// removeKey has the release's key count alone again.
func (s *Server) removeKey(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.job != "" {
		s.mu.Unlock()
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	s.note, s.keyNote = note{key: "key_removed"}, note{}
	if err := s.Guard.removeOwnKey(); err != nil {
		slog.Error("rescue: the key could not be removed", "err", err)
		s.note = note{key: "err_key_remove", detail: err.Error(), bad: true}
	} else {
		slog.Info("rescue: the key of one's own was removed")
	}
	s.dropStale()
	s.mu.Unlock()
	home(w, r)
}

// --- What the page shows of it.

// waitingView is the waiting key as one answer shows it.
type waitingView struct {
	fingerprint string
	left        time.Duration
	mine        bool // this answer goes to whoever uploaded it
}

// pressKey asks for the press, at the top of the page. While something runs, the ring shows that.
func (v *view) pressKey(w waitingView, busy bool) {
	text := "key_press_text"
	if busy {
		text = "key_press_busy"
	}
	v.add(`<section class="wide press" role="status"><h2>`, v.t("key_press"), `</h2><p>`, v.t(text), `</p><dl>`)
	v.row("key_print", `<code>`+esc(w.fingerprint)+`</code>`)
	v.row("key_left", esc(spell(w.left)))
	v.add(`</dl>`)
	v.command()
	v.add(`<p class="warn">`, v.t("key_press_warn"), `</p>`)
	if w.mine {
		v.form("/key-cancel", "", "key_cancel", "quiet")
	}
	v.add(`</section>`)
}

// command is how to tell a key's fingerprint beforehand. One tap takes all of it.
func (v *view) command() {
	v.add(`<p class="note">`, v.t("key_command"), `</p><code class="cmd" tabindex="0">`, esc(printCommand), `</code>`)
}

// keyCard is where a key of one's own is uploaded and removed. pause is how long no new one is taken.
func (v *view) keyCard(own string, broken bool, pause time.Duration) {
	v.add(`<section class="wide"><h2>`, v.t("key"), `</h2><p>`, v.t("key_text"), `</p><p class="warn">`, v.t("key_http"), `</p>`)
	switch {
	case broken:
		v.add(`<p class="warn">`, v.t("key_broken"), `</p>`)
	case own != "":
		v.add(`<p>`, v.t("key_active"), ` <code>`, esc(fingerprint(own)), `</code></p>`)
	default:
		v.add(`<p>`, v.t("key_none"), `</p>`)
	}
	v.command()
	if pause > 0 {
		v.add(`<p class="warn">`, v.t("err_key_pause"), " ", esc(spell(pause)), `.</p>`)
	}
	v.add(`<form method="post" action="/key" enctype="multipart/form-data">`, hidden("token", v.token),
		v.field("key_file", `<input type="file" name="key" required>`),
		`<p class="note">`, v.t("key_how"), `</p><button class="quiet">`, v.t("key_go"), `</button></form>`)
	if own != "" || broken {
		v.form("/key-remove", "", "key_remove", "danger")
	}
	v.add(`</section>`)
}

// ownWarning is said of firmware that the release's key did not sign, before it is installed.
func (v *view) ownWarning(signer string) {
	if signer != "" {
		v.add(`<p class="warn"><strong>`, v.t("ready_own"), `</strong> <code>`, esc(fingerprint(signer)), `</code></p>`)
	}
}
