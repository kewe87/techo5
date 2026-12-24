//go:build linux

package rescue

import (
	"crypto/rand"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Signing in. A password can be tried a few times at once, and then after longer and longer waits, by each
// address for itself. Over all addresses together there is a limit as well, or a network full of them would
// be that much faster. Nobody is kept out by what others do: an address without a wrong password behind it
// draws on a limit of its own, which those who keep guessing do not touch.

const (
	freeMisses   = 5 // wrong passwords of an address before its first wait
	firstWait    = 30 * time.Second
	longestWait  = 15 * time.Minute
	forgetMisses = 2 * longestWait

	// maxAddresses is how many are remembered: all of a usual home network several times over.
	maxAddresses = 1024

	// The limit over all addresses: so many attempts at once, and one more after each pause.
	allAtOnce = 20
	allPause  = 2 * time.Second
)

// misses are the wrong passwords that came from one address.
type misses struct {
	n           int
	last, until time.Time
}

// limit is how many attempts are left, as of a time.
type limit struct {
	left float64
	at   time.Time
}

// take takes one attempt, if there is one.
func (l *limit) take(now time.Time) bool {
	if l.at.IsZero() {
		l.left = allAtOnce
	} else if gone := now.Sub(l.at); gone > 0 {
		l.left = min(allAtOnce, l.left+float64(gone)/float64(allPause))
	}
	l.at = now
	if l.left < 1 {
		return false
	}
	l.left--
	return true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if netOf(r) != 0 { // the page there has no such form
		home(w, r)
		return
	}
	if s.password == "" {
		s.refuse(w, r, http.StatusForbidden, "no_password")
		return
	}
	// Read first: whoever sends it slowly keeps nobody else waiting.
	if !readForm(w, r) {
		s.refuse(w, r, http.StatusBadRequest, "err_token")
		return
	}
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	if key, wait := s.attempt(from); key != "" {
		n := note{key: key, bad: true}
		if wait > 0 {
			n.after = spell(wait) + "."
		}
		s.say(w, r, http.StatusTooManyRequests, n)
		return
	}
	if !same(strings.TrimSpace(r.PostFormValue("password")), s.password) {
		time.Sleep(s.WrongPause)
		s.refuse(w, r, http.StatusUnauthorized, "err_password")
		return
	}
	s.mu.Lock()
	delete(s.wrong, from)
	s.mu.Unlock()
	s.newSession(w, r)
	slog.Info("rescue: signed in to the page")
	home(w, r)
}

// newSession starts a session for whoever sent r, good for the way it came, and nil when that was the device's
// own network and it has just closed. The one used least lately of the same way goes when there are too many: a
// phone looks at the page now and then without keeping the cookie.
func (s *Server) newSession(w http.ResponseWriter, r *http.Request) *session {
	id, have := rand.Text(), &session{token: rand.Text(), used: s.now(), net: netOf(r)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if have.net != 0 && have.net != s.own {
		return nil
	}
	n, oldest := 0, ""
	for k, v := range s.sessions {
		if v.net != have.net {
			continue
		}
		if n++; oldest == "" || v.used.Before(s.sessions[oldest].used) {
			oldest = k
		}
	}
	if n >= maxSessions {
		delete(s.sessions, oldest)
	}
	s.sessions[id] = have
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return have
}

// attempt lets an address try a password, or says with a key of the page's words why not, and for how long. The
// attempt counts as a wrong one until it was right, so many at the same time are no more than one after the
// other.
func (s *Server) attempt(from string) (refused string, wait time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	m := s.wrong[from]
	if m != nil && now.Sub(m.last) > forgetMisses {
		delete(s.wrong, from)
		m = nil
	}
	if m != nil && now.Before(m.until) {
		return "err_wait", m.until.Sub(now)
	}
	all := &s.newcomers
	if m != nil {
		all = &s.guessers
	}
	if !all.take(now) {
		return "err_wait_all", 0
	}
	if m == nil {
		s.forgetOne()
		m = &misses{}
		s.wrong[from] = m
	}
	m.n, m.last = m.n+1, now
	if over := m.n - freeMisses; over >= 0 {
		pause := longestWait
		if over < 5 {
			pause = min(firstWait<<over, longestWait)
		}
		m.until = now.Add(pause)
		slog.Warn("rescue: many passwords tried on the page", "attempts", m.n, "wait", pause)
	}
	return "", 0
}

// forgetOne makes room for another address when too many are remembered: the one that tried least lately goes.
func (s *Server) forgetOne() {
	if len(s.wrong) < maxAddresses {
		return
	}
	oldest := ""
	for a, m := range s.wrong {
		if oldest == "" || m.last.Before(s.wrong[oldest].last) {
			oldest = a
		}
	}
	delete(s.wrong, oldest)
}

// spell is a wait as a person reads it.
func spell(d time.Duration) string {
	if d <= 90*time.Second {
		return strconv.Itoa(int((d+time.Second-1)/time.Second)) + " s"
	}
	return strconv.Itoa(int((d+time.Minute-1)/time.Minute)) + " min"
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	home(w, r)
}
