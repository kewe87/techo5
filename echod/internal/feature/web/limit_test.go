package web

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

// hold asks for the stream on a connection of its own and reads the answer's first line, so the server
// has the connection counted; it stays open until closed. ok is false for a connection turned away.
func hold(t *testing.T, dial func() (net.Conn, error)) (c net.Conn, ok bool) {
	t.Helper()
	c, err := dial()
	if err != nil {
		return nil, false
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "GET /stream HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		return c, false
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	return c, err == nil && line == "HTTP/1.1 200 OK\r\n"
}

// limited is a feature serving one long stream, holding two connections from an address.
func limited() (*Feature, *http.ServeMux, func()) {
	end := make(chan struct{})
	stream := func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "frame\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-end:
		}
	}
	f := &Feature{poke: make(chan struct{}, 1), pages: []page{{path: "/stream", open: func() bool { return true }, h: stream}}}
	f.conns.most, f.conns.fromOne = 8, 2
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", stream)
	return f, mux, func() { close(end) }
}

// holdsTwo is that the port takes two connections from an address and turns the next away, and takes
// one again once one of the two has gone.
func holdsTwo(t *testing.T, dial func() (net.Conn, error)) {
	t.Helper()
	first, ok := hold(t, dial)
	for deadline := time.Now().Add(5 * time.Second); !ok && time.Now().Before(deadline); first, ok = hold(t, dial) {
		time.Sleep(10 * time.Millisecond) // the port is still opening
	}
	if !ok {
		t.Fatal("the first connection was not served")
	}
	if _, ok := hold(t, dial); !ok {
		t.Fatal("the second connection was not served")
	}
	if _, ok := hold(t, dial); ok {
		t.Fatal("a third connection from the same address was served")
	}
	_ = first.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := hold(t, dial); ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the place of a connection that closed was not given out again")
		}
	}
}

func TestTheWebPortHoldsOnlySoManyConnections(t *testing.T) {
	f, _, end := limited()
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
		end()
		cancel()
		<-ended
	})
	holdsTwo(t, func() (net.Conn, error) { return net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second) })
}

func TestTheTLSPortHoldsOnlySoManyConnections(t *testing.T) {
	c, pool := leafFor(t, "kitchen.example.test")
	withCert(t, c)
	f, mux, end := limited()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.listenTLS = func() (net.Listener, error) { return ln, nil }
	f.serveTLS(true, mux, f.tlsListener)
	t.Cleanup(f.closeTLS)
	t.Cleanup(end)
	holdsTwo(t, func() (net.Conn, error) {
		return tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", ln.Addr().String(),
			&tls.Config{RootCAs: pool, ServerName: "kitchen.example.test"})
	})
}

// fromAddr is a connection that is only an address.
type fromAddr struct {
	net.Conn
	addr string
}

func (c *fromAddr) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.addr))
}

// One address cannot take every place, all of them together cannot take more than the port holds, and
// a connection turned away gives nothing back when it goes.
func TestTheLimitsAreByAddressAndInAll(t *testing.T) {
	l := &connLimit{most: 3, fromOne: 2}
	conn := func(addr string) *fromAddr { return &fromAddr{addr: addr} }
	a1, a2, a3 := conn("192.0.2.1:1"), conn("192.0.2.1:2"), conn("192.0.2.1:3")
	b1, b2 := conn("192.0.2.2:1"), conn("192.0.2.2:2")
	if !l.take(a1) || !l.take(a2) {
		t.Fatal("within the limits, turned away")
	}
	if l.take(a3) {
		t.Error("over one address's share, taken")
	}
	if !l.take(b1) {
		t.Fatal("another address was locked out by the first")
	}
	if l.take(b2) {
		t.Error("over the port's limit, taken")
	}
	l.release(a3) // it was turned away
	if l.take(b2) {
		t.Error("a connection turned away gave a place back")
	}
	l.release(a1)
	l.release(a1)
	if !l.take(b2) {
		t.Error("the place given back was not given out")
	}
	if l.take(conn("192.0.2.3:1")) {
		t.Error("a connection released twice gave two places back")
	}
	if got := Source("[2001:db8:1:2:3:4:5:6]:80"); got != "2001:db8:1:2::/64" {
		t.Errorf("a global IPv6 address counts as %s", got)
	}
}
