package update

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/netguard"
)

// What is fetched for an add-on source the owner added (feature/addons) is fetched from addresses its
// operator chose, so it is held to the internet: https only, and no connection to the device itself or
// to anything on the home network, whatever a name resolves to and after any redirect. The addresses
// compiled into the firmware go on through client, which may use a proxy at home.

type publicOnlyKey struct{}

// PublicOnly marks ctx so that Fetch, Download and the catalogs fetched with it reach only the internet:
// they go through publicClient (clientOf finds it in ctx, as it finds ownClient for an add-on of the
// owner's own).
func PublicOnly(ctx context.Context) context.Context {
	return context.WithValue(withClient(ctx, publicClient), publicOnlyKey{}, true)
}

// IsPublicOnly is whether PublicOnly marked ctx.
func IsPublicOnly(ctx context.Context) bool { return ctx.Value(publicOnlyKey{}) != nil }

// publicClient is client with guardedDialer, and no proxy: the address checked is then the one the
// file comes from.
var publicClient = &http.Client{
	Transport: &publicTransport{dial: guardedDialer().DialContext},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("update: refusing a redirect to %s", req.URL.Scheme)
		}
		return client.CheckRedirect(req, via)
	},
}

// guardedDialer refuses, as each connection is made, any address that is not on the internet.
func guardedDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: 15 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if a, err := netip.ParseAddrPort(address); err != nil || !onInternet(a.Addr()) {
				return fmt.Errorf("update: %s is not an address on the internet", address)
			}
			return nil
		},
	}
}

// notInternet are the ranges netip has no name for: shared address space (a tailnet's, among others),
// "this network", benchmarking, and the IPv6 prefixes that carry an IPv4 address inside.
var notInternet = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

// onInternet is whether a is an address out on the internet.
func onInternet(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Zone() != "" || netguard.Refused(net.IP(a.AsSlice())) {
		return false
	}
	for _, p := range notInternet {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
