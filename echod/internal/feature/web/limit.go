package web

import (
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// How many connections the web port holds at once, plain and TLS together, so that nobody on the
// network can use up the device's memory and descriptors by opening them. A house is far under both
// numbers: a camera's stream, a sound stream or a page's event stream is one connection each, and a
// Home Assistant watching all of them from its one address stays under the share of one address. A
// connection taken over (the intercom, a WebSocket) is no longer counted here.
const (
	connsMost    = 128
	connsFromOne = 32
)

// connLimit counts the web servers' connections and turns away those over the limits. Its zero value
// holds to connsMost and connsFromOne.
type connLimit struct {
	mu            sync.Mutex
	most, fromOne int // the limits, where a test has its own
	held          map[net.Conn]string
	from          map[string]int
	said          time.Time
}

// state is the servers' ConnState.
func (l *connLimit) state(c net.Conn, s http.ConnState) {
	switch s {
	case http.StateNew:
		if !l.take(c) {
			drop(c) // the server's read of it fails at once, and it is done with
		}
	case http.StateClosed, http.StateHijacked:
		l.release(c)
	}
}

func (l *connLimit) take(c net.Conn) bool {
	from := Source(c.RemoteAddr().String())
	l.mu.Lock()
	defer l.mu.Unlock()
	most, fromOne := l.most, l.fromOne
	if most == 0 {
		most, fromOne = connsMost, connsFromOne
	}
	if len(l.held) >= most || l.from[from] >= fromOne {
		// Once a minute at most: the log is on the flash, and this is the network's to repeat.
		if time.Since(l.said) >= time.Minute {
			l.said = time.Now()
			slog.Warn("web port: too many connections, one turned away", "from", from, "open", len(l.held), "from it", l.from[from])
		}
		return false
	}
	if l.held == nil {
		l.held, l.from = map[net.Conn]string{}, map[string]int{}
	}
	l.held[c] = from
	l.from[from]++
	return true
}

func (l *connLimit) release(c net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	from, ok := l.held[c]
	if !ok {
		return // turned away, or released already
	}
	delete(l.held, c)
	if l.from[from]--; l.from[from] <= 0 {
		delete(l.from, from)
	}
}

// Source is who a caller's address counts as, for a limit kept per caller: a global IPv6 address by
// its /64, which one machine has to itself and can change at will within, anything else by itself.
func Source(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil && !ip.IsLinkLocalUnicast() && !ip.IsPrivate() {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return host
}
