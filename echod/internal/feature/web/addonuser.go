package web

import (
	"log/slog"
	"net"
	"net/http"
	"path"
	"runtime"
	"strings"

	"github.com/HuskerMinion/techo5/echod/internal/lib/peeruid"
)

// Add-ons run each as a user of its own (feature/addons), and one that may play media is let through
// the firewall to this port for the DLNA renderer. The rest of the port is not an add-on's: the setup
// page, the camera, the screen and the calls between rooms take whoever reaches them for somebody on
// the house's network. So a connection made by a program on the device itself is looked up in the
// kernel's socket tables (lib/peeruid), and an add-on's user gets the renderer's pages and no others.
//
// A connection from the device itself whose user cannot be told is refused the same way: a program
// that closed its sending side at once after asking is listed with no user, and would otherwise pass
// for anybody. Root and the daemon's own programs keep their connection open while they wait for the
// answer, so they are always told. A connection from the network is not looked up at all.

const (
	addonUIDFirst, addonUIDLast = 30000, 30999 // feature/addons' range

	// addonPages is what an add-on's user may ask for.
	addonPages = "/dlna/"
)

var (
	// userOf is the user at the other end of a connection the device made with itself; a variable,
	// for tests.
	userOf = peeruid.Of

	// ownAddrs are the device's addresses; a variable, for tests.
	ownAddrs = net.InterfaceAddrs

	// usersApart is whether add-ons run as users of their own here. Not in the Panel's Android app,
	// where they run inside the daemon, and where an app may not read the socket tables. A variable,
	// for tests.
	usersApart = func() bool { return runtime.GOOS != "android" }
)

// addonGate turns an add-on's user away from everything but addonPages.
func addonGate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !addonMay(r) {
			Refuse(w, "403 not for an add-on", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// addonMay is whether the request may go on: anybody's but an add-on's, and an add-on's for the
// renderer's pages.
func addonMay(r *http.Request) bool {
	// The path as it arrived and as it resolves: /dlna/../setup is not the renderer's.
	if strings.HasPrefix(r.URL.Path, addonPages) && strings.HasPrefix(path.Clean(r.URL.Path)+"/", addonPages) {
		return true
	}
	if !usersApart() {
		return true
	}
	local := ""
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		local = a.String()
	}
	remote, local := noZone(r.RemoteAddr), noZone(local)
	if !fromItself(remote, local) {
		return true
	}
	uid, err := userOf(remote, local)
	if err != nil {
		slog.Debug("web port: refused a program on this device whose user cannot be told", "err", err)
		return false
	}
	return uid < addonUIDFirst || uid > addonUIDLast
}

// fromItself is whether a connection was made by the device to itself: from loopback, or from an
// address of its own, which a program on it reaches the port by just as well.
func fromItself(remote, local string) bool {
	host, _, err := net.SplitHostPort(remote)
	ip := net.ParseIP(host)
	if err != nil || ip == nil {
		return true // not known: looked up, and refused when that fails too
	}
	if ip.IsLoopback() {
		return true
	}
	if to, _, err := net.SplitHostPort(local); err == nil && ip.Equal(net.ParseIP(to)) {
		return true
	}
	addrs, err := ownAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// noZone is an address without its IPv6 zone, which the socket tables do not write.
func noZone(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	host, _, _ = strings.Cut(host, "%")
	return net.JoinHostPort(host, port)
}
