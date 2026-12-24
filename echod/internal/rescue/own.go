//go:build linux

package rescue

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The page on the device's own network. Whoever is on it has typed the device's password to get there, so the
// page does not ask for it again.
//
// Which way a request came is told by the socket that took its connection, never by an address: a listener of
// its own, bound to the access point's interface, is there while that network is open. A device on another
// network can send to apAddress, or name an address of that network as its own, but its packets come in on
// another interface, and the kernel gives them to the other listener, whose page asks for the password.
//
// Everything else is as on any network: a change needs a session, its token, and the page's own Origin and
// Host.

// netID is one time the device's own network is open, and 0 any other way to the page.
type netID int

type netKey struct{}

// netOf is the way a request came.
func netOf(r *http.Request) netID {
	id, _ := r.Context().Value(netKey{}).(netID)
	return id
}

// openOwn serves the page on the device's own network, without asking for the password, until end is called.
func (s *Server) openOwn(ctx context.Context) (end func(), err error) {
	if s.password == "" || !same(s.password, s.Conn.Password) {
		return nil, errors.New("rescue: the network's password is not the page's")
	}
	l, err := listenPage(ctx, apAddress+":80", ap)
	if err != nil {
		return nil, err
	}
	return s.serveOwn(l), nil
}

// serveOwn serves the page on l, which takes connections from the device's own network and no others.
func (s *Server) serveOwn(l net.Listener) (end func()) {
	s.mu.Lock()
	s.nets++
	id := s.nets
	s.own = id
	s.mu.Unlock()
	srv := s.server(id)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("rescue: the page on the device's own network ended", "err", err)
		}
	}()
	return func() {
		s.mu.Lock()
		if s.own == id {
			s.own = 0
		}
		for k, v := range s.sessions {
			if v.net == id {
				delete(s.sessions, k)
			}
		}
		s.mu.Unlock()
		srv.Close()
		<-done
	}
}

// server is the page for requests that come in one way.
func (s *Server) server(id netID) *http.Server {
	return &http.Server{
		Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		BaseContext: func(net.Listener) context.Context { return context.WithValue(context.Background(), netKey{}, id) },
	}
}

// listenPage listens at addr, on one interface only when there is a name of one. Two listeners can have the
// port at once, and the kernel gives a connection to the one that names its interface.
//
// IPv4 only: the Host a request has to name is the address it came in on, and that is the one the ring's owner
// is told.
func listenPage(ctx context.Context, addr, dev string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if cerr := c.Control(func(fd uintptr) {
			err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
			if dev == "" {
				err = nil // the page is up without it as well, and then the other listener is not
			} else if err == nil {
				err = unix.BindToDevice(int(fd), dev)
			}
		}); cerr != nil {
			return cerr
		}
		return err
	}}
	return lc.Listen(ctx, "tcp4", addr)
}
