//go:build linux

package rescue

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/redact"
	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// Server is the rescue page. What it shows without the device's password is why the device is here and a
// place to type it; everything else needs a session, and every change a request that came from the page
// itself (guarded). On the device's own network, which has the same password, the page starts the session
// itself (own.go).
type Server struct {
	Guard  *Guard
	Conn   *Connection
	Host   Host
	Log    *Log
	Ring   *Ring
	Reason Reason

	// password opens the page. An image without one has a page that changes nothing.
	password string

	// WrongPause is how long the answer to a wrong password takes.
	WrongPause time.Duration
	now        func() time.Time

	clock  sync.Mutex // one question for the time at a time
	synced bool       // it was answered

	looking sync.Mutex // one look at the partitions at a time

	mu       sync.Mutex
	sessions map[string]*session
	own      netID              // the device's own network while the page is on it, or 0
	nets     netID              // how often it was
	wrong    map[string]*misses // by address (login.go)
	// The attempts left over all addresses: for those without a wrong one, and for the others.
	newcomers, guessers limit

	job      string // the key of what is running, or ""
	percent  int    // of a download, or -1
	writing  bool   // the job writes the boot image
	seen     *state // what the partitions held after the last change, or nil when that was not looked at
	changes  int    // how often that may have become wrong
	note     note
	staged   *Firmware
	offer    *Offer // a release from a link that has more than one file for this device
	netLight Light
	lit      Light         // what the ring shows while no key waits
	waiting  *waitingKey   // a key that does not count yet (ownkey.go)
	keyFor   time.Duration // how long it waits
	// pauseUntil is until when no new key waits, and keyNote what became of one while something ran.
	pauseUntil time.Time
	keyNote    note
}

type session struct {
	token string // goes with every change, in the form
	used  time.Time
	net   netID // the way it was made, and the only one it is good for
}

// note is how the last thing ended: a key of the page's words, more of them as a list behind it, and an
// error's own text below.
type note struct {
	key, detail string
	after       string // text behind the sentence that is the same in every language
	print       string // the fingerprint of a key that now counts, with a button to remove it
	list        []string
	bad         bool
}

const (
	sessionFor  = 30 * time.Minute
	maxSessions = 16 // for each way to the page

	cookieName = "techo5_rescue"
	langCookie = "techo5_lang"

	maxForm = 16 << 10
)

// NewServer is the page for a device in the rescue system because of why.
func NewServer(g *Guard, c *Connection, h Host, l *Log, password string, why Reason) *Server {
	s := &Server{
		Guard: g, Conn: c, Host: h, Log: l, Ring: &Ring{g: g}, Reason: why, password: password,
		WrongPause: time.Second, now: time.Now, percent: -1, keyFor: keyWait,
		sessions: map[string]*session{}, wrong: map[string]*misses{},
	}
	c.Busy = func() bool { return s.running() != "" }
	c.Light = s.light
	c.Page = s.openOwn
	c.Online = func() {
		safe.Go("rescue clock", func() {
			_ = s.setClock(context.Background(), true) // and it is asked for again before a download
		})
	}
	return s
}

// ReadPassword is the device's password: what its image carries, or the copy on userdata. "" when there is
// none, or one too short to be a Wi-Fi password.
func ReadPassword(p Paths) string {
	for _, f := range []string{p.Password, filepath.Join(p.Data, dataPassword)} {
		if v := firstLine(f); len(v) >= 8 && len(v) <= 63 {
			return v
		}
	}
	return ""
}

// reasonFile keeps why the device is here until the restart. This program may crash and start again after it
// changed what the reason was found in.
const reasonFile = "reason"

func (g *Guard) keepReason(why Reason) {
	if _, err := g.PutRun(reasonFile, []byte(why), 0o600); err != nil {
		slog.Warn("rescue: the reason could not be kept", "err", err)
	}
}

// Why is why this device stays: what decide found, or what was done here since, and without either looked at
// again.
func Why(p Paths) Reason {
	if why := firstLine(filepath.Join(p.Run, reasonFile)); strings.HasPrefix(why, "why_") {
		if _, ok := words[why]; ok {
			return Reason(why)
		}
	}
	if why := judge(look(p)); why != ReasonNone && why != ReasonTrialBack {
		return why
	}
	return ReasonWrite // decide would have left, and could not
}

// why is the reason as it stands now.
func (s *Server) why() Reason {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Reason
}

// repaired has the page say that something was done about the reason, unless there is still nothing to start.
func (s *Server) repaired() {
	if _, _, err := imageIn(s.Guard.p.Recovery); err != nil {
		return
	}
	s.mu.Lock()
	s.Reason = ReasonFixed
	s.mu.Unlock()
	s.Guard.keepReason(ReasonFixed)
}

// partitions is what the page shows of the boot image and of the one before, and whether that is being written
// right now, when there is nothing to show. Every look reads both images whole, so one is enough until
// something here changes them.
func (s *Server) partitions() (st state, writing bool) {
	s.looking.Lock()
	defer s.looking.Unlock()
	s.mu.Lock()
	have, writing, changes := s.seen, s.writing, s.changes
	s.mu.Unlock()
	if writing {
		return state{}, true
	}
	if have != nil {
		return *have, false
	}
	st = look(s.Guard.p)
	if !st.trial {
		st.prev, st.prevSum, st.prevErr = PrevBoot(s.Guard.p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changes == changes {
		s.seen = &st
	}
	return st, s.writing
}

// writes says that the job writes the boot image from here on.
func (s *Server) writes() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writing, s.seen = true, nil
	s.changes++
}

// light sets the ring to the network's state, unless something is running, which shows its own.
func (s *Server) light(l Light) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.netLight = l
	if s.job == "" {
		s.show(l)
	}
}

// show is the ring's state from here on, and paint what is on it: a waiting key has its own, except while
// something is running, which says not to pull the plug. Both with s.mu held.
func (s *Server) show(l Light) {
	s.lit = l
	s.paint()
}

func (s *Server) paint() {
	if s.waiting != nil && s.job == "" {
		s.Ring.Show(LightKey)
		return
	}
	s.Ring.Show(s.lit)
}

func (s *Server) running() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job
}

// begin takes the one place for something that changes the device, and says whether it was free.
func (s *Server) begin(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != "" {
		return false
	}
	s.job, s.percent, s.note, s.keyNote = key, -1, note{}, note{}
	s.show(LightWork)
	return true
}

// end gives the place back and keeps how it went.
func (s *Server) end(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.job
	s.job, s.percent, s.writing, s.seen = "", -1, false, nil
	s.changes++
	if err != nil {
		text := redact.URLSecrets(err.Error())
		slog.Error("rescue: failed", "what", was, "err", text)
		s.note = note{key: failure(err, was), detail: text, bad: true}
		if gone, ok := err.(missing); ok {
			s.note = note{key: "err_missing", list: gone, bad: true}
		}
		s.show(LightFault)
		return
	}
	slog.Info("rescue: done", "what", was, "result", key)
	s.note = note{key: key}
	s.show(s.netLight)
}

// failure is the page's sentence for an error.
func failure(err error, what string) string {
	for _, k := range []struct {
		err error
		key string
	}{
		{errManifest, "err_manifest"},
		{errFile, "err_file"},
		{errBoard, "err_board"},
		{errRoom, "err_room"},
		{ErrNoStore, "err_store"},
		{ErrReadBack, "err_readback"},
		{update.ErrClock, "err_clock"},
		{errUnsureDate, "err_unsure_date"},
		{update.ErrExpired, "err_expired"},
		{errNoImage, "err_image"},
		{errLink, "err_link_bad"},
		{errRedirect, "err_link_redirect"},
		{errAddress, "err_link_address"},
		{errCertTime, "err_link_time"},
		{errCert, "err_link_cert"},
		{errNoRelease, "err_link_none"},
		{errNoneHere, "err_none_here"},
		{errReach, "err_link_reach"},
		{errTwice, "err_twice"},
	} {
		if errors.Is(err, k.err) {
			if k.err == errReach && what == "fetch" {
				return "err_reach" // there is no link to check
			}
			return k.key
		}
	}
	return "err_" + what
}

// run does something that takes longer than a page may, and answers with the page, which waits for it.
func (s *Server) run(w http.ResponseWriter, r *http.Request, key string, f func(ctx context.Context) (string, error)) {
	if !s.begin(key) {
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	safe.Go("rescue "+key, func() {
		done, err := "", errors.New("rescue: it stopped halfway")
		defer func() { s.end(done, err) }()
		// Not the request's context: a phone that leaves the page must not stop a write halfway.
		done, err = f(context.Background())
	})
	home(w, r)
}

func home(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusSeeOther) }

// Handler is the page's routes behind their checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /log", s.signedIn(s.downloadLog))
	mux.HandleFunc("POST /login", s.login)
	for path, f := range map[string]http.HandlerFunc{
		"/logout": s.logout, "/wifi": s.wifi, "/fetch": s.fetch, "/link": s.link, "/offer": s.take, "/install": s.install, "/discard": s.discard,
		"/restore-boot": s.restoreBoot, "/slot": s.slot, "/restart": s.restart, "/key-remove": s.removeKey, "/key-cancel": s.cancelKey,
	} {
		mux.HandleFunc("POST "+path, s.signedIn(s.form(f)))
	}
	mux.HandleFunc("POST /upload", s.signedIn(s.upload))
	mux.HandleFunc("POST /key", s.signedIn(s.uploadKey))
	// A phone that looks for the internet is led to the page, by whatever name it asked for.
	mux.HandleFunc("GET /", home)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Not no-referrer: with that a browser sends "Origin: null" with the page's own forms.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		self := ownAddress(r)
		if self == "" || !strings.EqualFold(r.Host, self) {
			// Another name for this device: a phone on its network, where every name leads here, or a site
			// that had its own name point here. Only the address gets the page.
			if self == "" || r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "wrong host", http.StatusForbidden)
				return
			}
			http.Redirect(w, r, "http://"+self+"/", http.StatusFound)
			return
		}
		if r.Method == http.MethodPost && !fromHere(r, self) {
			http.Error(w, "wrong origin", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// ownAddress is the address this request came in on, as a browser writes it.
func ownAddress(r *http.Request) string {
	a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return ""
	}
	if host, port, err := net.SplitHostPort(a.String()); err == nil && port == "80" {
		return host
	}
	return a.String()
}

// fromHere is whether a request was sent by a page of this server's: by its Origin, or by the Referer from a
// browser that sends none.
func fromHere(r *http.Request, self string) bool {
	from := r.Header.Get("Origin")
	if from == "" {
		from = r.Header.Get("Referer")
	}
	u, err := url.Parse(from)
	return err == nil && u.Scheme == "http" && strings.EqualFold(u.Host, self)
}

// --- Signing in.

// sessionOf is the request's session, or nil. One from the device's own network is good there and only while
// that network is open, and none from elsewhere is good on it.
func (s *Server) sessionOf(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	have := s.sessions[c.Value]
	if have == nil || have.net != netOf(r) || have.net != 0 && have.net != s.own {
		return nil
	}
	if s.now().Sub(have.used) > sessionFor {
		delete(s.sessions, c.Value)
		return nil
	}
	have.used = s.now()
	return have
}

type sessionKey struct{}

func (s *Server) signedIn(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		have := s.sessionOf(r)
		if have == nil {
			w.Header().Set("Connection", "close") // whatever it is sending
			key := "sign_in_first"
			if netOf(r) != 0 {
				key = "err_token" // the answer is a page with a new session
			}
			s.refuse(w, r, http.StatusUnauthorized, key)
			return
		}
		f(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, have)))
	}
}

// form reads a small form and checks its token.
func (s *Server) form(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !readForm(w, r) || !tokenRight(r, r.PostFormValue("token")) {
			s.refuse(w, r, http.StatusForbidden, "err_token")
			return
		}
		f(w, r)
	}
}

func readForm(w http.ResponseWriter, r *http.Request) bool {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	return r.ParseForm() == nil
}

func tokenRight(r *http.Request, token string) bool {
	have, ok := r.Context().Value(sessionKey{}).(*session)
	return ok && same(token, have.token)
}

// same compares without telling by its time how much was right, or how long the right one is.
func same(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// --- What the page can do.

func (s *Server) wifi(w http.ResponseWriter, r *http.Request) {
	n := Network{SSID: r.PostFormValue("ssid"), Password: r.PostFormValue("key")}
	if typed := r.PostFormValue("other"); strings.TrimSpace(typed) != "" {
		// A phone's keyboard puts a space behind a word, and some networks do have one there.
		if n.SSID = strings.TrimSpace(typed); slices.ContainsFunc(s.Conn.Status().Found, func(f Found) bool { return f.SSID == typed }) {
			n.SSID = typed
		}
	}
	if err := n.check(); err != nil {
		s.refuse(w, r, http.StatusBadRequest, "err_wifi")
		return
	}
	if s.running() != "" { // it would lose its download or its upload
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	if err := s.Conn.Join(n); err != nil {
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	s.say(w, r, http.StatusOK, note{key: "joining", after: "http://" + s.Conn.hostName() + ".local", list: []string{"joining_router", "joining_back"}})
}

// upload takes a release's manifest, its signature and one file it names (Guard.receive).
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		s.refuse(w, r, http.StatusBadRequest, "err_upload")
		return
	}
	const small = 64 << 10
	r.Body = &patientReader{ReadCloser: http.MaxBytesReader(w, r.Body, maxSystem+4*small), c: http.NewResponseController(w)}
	parts, err := r.MultipartReader()
	if err != nil {
		s.refuse(w, r, http.StatusBadRequest, "err_upload")
		return
	}
	// The token first, before anything is taken in.
	p, err := parts.NextPart()
	if err != nil {
		s.refuse(w, r, http.StatusBadRequest, "err_upload")
		return
	}
	token, err := io.ReadAll(io.LimitReader(p, 1<<10))
	if err != nil || p.FormName() != "token" || !tokenRight(r, string(token)) {
		s.letFinish(w, r)
		s.refuse(w, r, http.StatusForbidden, "err_token")
		return
	}
	if !s.begin("upload") {
		s.letFinish(w, r)
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	if s.receive(parts) != nil {
		s.letFinish(w, r)
	}
	home(w, r)
}

// receive takes the files in and has what they are wait to be installed.
func (s *Server) receive(parts *multipart.Reader) (err error) {
	err = errors.New("rescue: it stopped halfway")
	defer func() { s.end("staged", err) }()
	s.drop()
	var fw Firmware
	if fw, err = s.Guard.receive(parts); err == nil {
		s.mu.Lock()
		s.staged = &fw
		s.mu.Unlock()
	}
	return err
}

// finishFor is how long the rest of a refused upload is read at the most.
const finishFor = 2 * time.Minute

// letFinish reads what is left of a refused upload and throws it away. A browser shows no answer before it has
// sent everything: with the connection closed on it, the person sees that instead of the reason.
func (s *Server) letFinish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	buf := make([]byte, 64<<10)
	for end := time.Now().Add(finishFor); time.Now().Before(end); {
		if _, err := r.Body.Read(buf); err != nil {
			return
		}
	}
}

// patientReader gives a slow upload time as long as something arrives, and ends one that has stopped.
type patientReader struct {
	io.ReadCloser
	c *http.ResponseController
}

func (p *patientReader) Read(b []byte) (int, error) {
	_ = p.c.SetReadDeadline(time.Now().Add(time.Minute))
	return p.ReadCloser.Read(b)
}

// drop forgets firmware that was waiting, and a release that was offered.
func (s *Server) drop() {
	s.mu.Lock()
	fw := s.staged
	s.staged, s.offer = nil, nil
	s.mu.Unlock()
	if fw != nil {
		s.Guard.Unstage(fw.file)
	}
}

// epoch is a clock that was never set: the device has none that runs without power.
const epoch = 2025

func (s *Server) fetch(w http.ResponseWriter, r *http.Request) {
	kind := r.PostFormValue("kind")
	if kind != KindSystem && kind != KindBoot {
		s.refuse(w, r, http.StatusBadRequest, "err_fetch")
		return
	}
	s.run(w, r, "fetch", func(ctx context.Context) (string, error) {
		s.drop()
		unsure := s.setClock(ctx, false)
		fw, err := s.Guard.Fetch(ctx, kind, s.progress)
		if errors.Is(err, update.ErrExpired) && unsure != nil {
			err = fmt.Errorf("%w: %w: %w", errUnsureDate, unsure, err)
		}
		return s.stage(fw, err)
	})
}

// errUnsureDate is a release past its date by a clock nobody confirmed.
var errUnsureDate = errors.New("rescue: the release is past its date, or the clock is wrong")

// setClock asks for the time, without which no certificate and no release's date can be checked. The device's
// clock says nothing by itself: without power it stands still, at whatever it was. Once a time server has
// answered it is asked again only when that is said, for another network. The error is that none answered.
func (s *Server) setClock(ctx context.Context, again bool) error {
	s.clock.Lock()
	defer s.clock.Unlock()
	if s.synced && !again {
		return nil
	}
	patience := 30 * time.Second
	if s.now().Year() >= epoch && !again {
		patience = 10 * time.Second // it may well be right, and somebody waits
	}
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	if _, err := s.Host.Run(ctx, "ntpd", "-n", "-q", "-p", "pool.ntp.org"); err != nil {
		slog.Warn("rescue: the clock could not be set", "err", err)
		return err
	}
	s.synced = true
	return nil
}

func (s *Server) progress(p float32) {
	s.mu.Lock()
	s.percent = int(p * 100)
	s.mu.Unlock()
}

// stage has firmware that was loaded wait to be installed.
func (s *Server) stage(fw Firmware, err error) (string, error) {
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.staged = &fw
	s.mu.Unlock()
	return "staged", nil
}

// link loads a release from the address in the form: at once when it has one file for this device, and
// otherwise once the person has said which (take).
func (s *Server) link(w http.ResponseWriter, r *http.Request) {
	link := r.PostFormValue("url")
	if _, _, err := manifestAt(link); err != nil {
		s.refuse(w, r, http.StatusBadRequest, "err_link_bad")
		return
	}
	if s.Conn.Status().State == NetAP {
		s.refuse(w, r, http.StatusConflict, "fetch_offline")
		return
	}
	s.run(w, r, "link", func(ctx context.Context) (string, error) {
		s.drop()
		_ = s.setClock(ctx, false)
		if s.now().Year() < epoch {
			return "", update.ErrClock
		}
		o, err := s.Guard.Look(ctx, link)
		if err != nil {
			return "", err
		}
		if len(o.Kinds) == 1 {
			return s.stage(s.Guard.TakeOffer(ctx, o, o.Kinds[0], s.progress))
		}
		s.mu.Lock()
		s.offer = &o
		s.mu.Unlock()
		return "offered", nil
	})
}

// take loads the file of an offered release that the person chose.
func (s *Server) take(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	o := s.offer
	s.mu.Unlock()
	kind := r.PostFormValue("kind")
	// The page says which release it showed: a second window may have looked at another since.
	if o == nil || r.PostFormValue("sum") != o.Sum || !slices.Contains(o.Kinds, kind) {
		s.refuse(w, r, http.StatusConflict, "err_gone")
		return
	}
	s.run(w, r, "link", func(ctx context.Context) (string, error) {
		done, err := s.stage(s.Guard.TakeOffer(ctx, *o, kind, s.progress))
		if err == nil { // or it can be tried again
			s.mu.Lock()
			s.offer = nil
			s.mu.Unlock()
		}
		return done, err
	})
}

func (s *Server) install(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	fw := s.staged
	s.mu.Unlock()
	// The page says which one it showed, so a second window cannot install another than the one looked at.
	if fw == nil || r.PostFormValue("sum") != fw.Sum {
		s.refuse(w, r, http.StatusConflict, "err_gone")
		return
	}
	s.run(w, r, "install", func(ctx context.Context) (string, error) {
		s.mu.Lock()
		s.staged = nil
		s.mu.Unlock()
		if fw.Kind == KindBoot {
			s.writes()
		}
		slog.Info("rescue: installing", "kind", fw.Kind, "version", fw.Version, "sha256", fw.Sum)
		done, err := s.Guard.Install(ctx, *fw)
		if errors.Is(err, errKeyGone) { // it is not to be tried again
			s.Guard.Unstage(fw.file)
			return "", err
		}
		if err != nil { // its file is still there
			s.mu.Lock()
			s.staged = fw
			s.mu.Unlock()
			return "", err
		}
		s.repaired()
		return done, nil
	})
}

func (s *Server) discard(w http.ResponseWriter, r *http.Request) {
	if s.running() != "" {
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	s.drop()
	s.mu.Lock()
	s.note = note{}
	s.mu.Unlock()
	home(w, r)
}

func (s *Server) restoreBoot(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, "restore", func(context.Context) (string, error) {
		s.writes()
		if err := s.Guard.RestoreBoot(); err != nil {
			return "", err
		}
		s.repaired()
		return "done_restore", nil
	})
}

func (s *Server) slot(w http.ResponseWriter, r *http.Request) {
	slot := r.PostFormValue("slot")
	s.run(w, r, "slot", func(context.Context) (string, error) {
		if err := s.Guard.Switch(slot); err != nil {
			return "", err
		}
		s.repaired()
		return "done_slot", nil
	})
}

func (s *Server) restart(w http.ResponseWriter, r *http.Request) {
	if !s.begin("restart") {
		s.refuse(w, r, http.StatusConflict, "busy")
		return
	}
	if err := s.Guard.Again(); err != nil {
		s.end("", err)
		home(w, r)
		return
	}
	slog.Info("rescue: restarting into TECHO5")
	s.say(w, r, http.StatusOK, note{key: "restarting"})
	safe.Go("rescue restart", func() {
		time.Sleep(s.WrongPause) // the page is on its way
		s.end("restarting", s.Host.Restart())
	})
}

func (s *Server) downloadLog(w http.ResponseWriter, r *http.Request) {
	st := look(s.Guard.p)
	head := fmt.Sprintf("reason: %s\nreturns: %d, tries: %d\nboot image: %q %s (%v), on trial: %v\n",
		s.why(), st.misc.Returns, st.misc.Tries, st.image.Name, st.sum, st.imageErr, st.trial)
	if slots, err := Slots(s.Guard.p); err == nil {
		for _, x := range slots {
			head += fmt.Sprintf("slot %s: %s, active: %v, %s\n", x.Name, x.State, x.Active, x.Release)
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="rescue.log"`)
	_, _ = io.WriteString(w, s.Log.Report(head, map[string]string{"misc": crumbs(s.Guard.p.Misc)}, s.Guard.p.Logs))
}

// crumbs are the lines TECHO5's init and this system's leave in misc of how far each start came.
func crumbs(dev string) string {
	f, err := os.Open(dev)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, blockSize)
	var out strings.Builder
	for n := int64(triesBlock); n < 512; n++ {
		if _, err := f.ReadAt(b, n*blockSize); err != nil {
			break
		}
		if line, _, _ := strings.Cut(strings.TrimRight(string(b), "\x00"), "\n"); strings.HasPrefix(line, "TECHO5-") {
			out.WriteString(strconv.FormatInt(n, 10) + " " + line + "\n")
		}
	}
	return out.String()
}

// Serve runs the network and the page until ctx ends. addr is where the page listens, ":80" on the device.
func (s *Server) Serve(ctx context.Context, addr string) error {
	l, err := listenPage(ctx, addr, "")
	if err != nil {
		return err
	}
	slog.Info("rescue: the page is up", "address", l.Addr().String(), "reason", string(s.why()))
	s.Guard.keepReason(s.why())
	s.Guard.Sweep()
	s.Conn.openPort(ctx, "-p", "tcp", "--dport", "80")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	network := make(chan struct{})
	go func() {
		defer close(network)
		s.Conn.Run(ctx)
	}()
	srv := s.server(0)
	context.AfterFunc(ctx, func() { srv.Close() })
	err = srv.Serve(l)
	cancel()
	<-network // its programs are stopped on its way out
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
