//go:build linux

package rescue

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/netguard"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// A release can also come from an address the person types. The address gives no trust: the manifest found
// there is held to the same key as every other, before anything it names is asked for. What the rules here
// are for is that the device cannot be led to itself, or to plain http, by an address or a redirect.

const (
	maxLink      = 2048
	maxRedirects = 5
	maxManifest  = 64 << 10 // the updater's own limit
	maxSignature = 1 << 10
	smallTimeout = 30 * time.Second // for the manifest, and for its signature
)

// What can be wrong with a link, for the page to say in its own words.
var (
	errLink      = errors.New("rescue: this is not a link to a release")
	errRedirect  = errors.New("rescue: it leads on to an address that is not taken")
	errAddress   = errors.New("rescue: the address is the device's own or on its own network")
	errReach     = errors.New("rescue: the server cannot be reached")
	errCert      = errors.New("rescue: the server's certificate is not trusted")
	errCertTime  = errors.New("rescue: the server's certificate is not valid at this device's time")
	errNoRelease = errors.New("rescue: there is no release at this address")
	errNoneHere  = errors.New("rescue: the release has nothing for this device")
)

// Variables for the tests, whose servers are on loopback and have a certificate of their own.
var (
	linkRoots   *x509.CertPool // nil is the image's own
	linkRefused = netguard.Refused
	linkHost    = func(addr string) string { return addr }
)

// ownNet is the network of this system's access point.
var ownNet = func() *net.IPNet {
	mask := net.IPMask(net.ParseIP(apMask).To4())
	return &net.IPNet{IP: net.ParseIP(apAddress).To4().Mask(mask), Mask: mask}
}()

// offLimits is whether an address may not be connected to: the device's own, a link-local one, or one on the
// network it opens itself.
func offLimits(ip net.IP) bool { return linkRefused(ip) || ownNet.Contains(ip) }

// linkClient is for one release: https at every step, few redirects, no proxy, and no connection to the
// device itself or its own network, whatever a name resolves to. The rest of the home network may be asked:
// a release can lie on a computer there.
func linkClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 15 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil || offLimits(net.ParseIP(host)) {
				// ErrOwnRefused has the updater not try it again.
				return fmt.Errorf("%w: %s: %w", errAddress, host, update.ErrOwnRefused)
			}
			return nil
		},
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, linkHost(addr))
			},
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: linkRoots},
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: smallTimeout,
			DisableCompression:    true, // a size is that of the file
			ForceAttemptHTTP2:     true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			req.Header.Del("Referer") // the link may have a token in it
			why := ""
			switch {
			case !strings.EqualFold(req.URL.Scheme, "https"):
				why = "it is not https"
			case req.URL.User != nil:
				why = "it has a login in it"
			case len(via) > maxRedirects:
				why = "it is one too many"
			default:
				return nil
			}
			return fmt.Errorf("%w: %s: %w", errRedirect, why, update.ErrOwnRefused)
		},
	}
}

// manifestAt is where the manifest of the release a link leads to is, and its signature: beside the file the
// link names, or where GitHub keeps the files of the release whose page it is. Its error does not repeat the
// link, which may have a login in it.
func manifestAt(link string) (manifest, sig *url.URL, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || len(link) > maxLink || !usable(u) {
		return nil, nil, errLink
	}
	u.Fragment, u.RawFragment = "", ""
	if host := strings.ToLower(u.Host); host == "github.com" || host == "www.github.com" {
		u.RawQuery = ""
		p := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
		page := ""
		switch {
		case len(p) == 4 && p[2] == "releases" && p[3] == "latest":
			page = "/" + p[0] + "/" + p[1] + "/releases/latest/download/"
		case len(p) == 5 && p[2] == "releases" && p[3] == "tag":
			page = "/" + p[0] + "/" + p[1] + "/releases/download/" + p[4] + "/"
		}
		if page != "" {
			if u, err = u.Parse(page); err != nil {
				return nil, nil, errLink
			}
		}
	}
	beside := func(name string) *url.URL { return u.ResolveReference(&url.URL{Path: name, RawQuery: u.RawQuery}) }
	return beside("manifest.json"), beside("manifest.json.sig"), nil
}

// usable is whether an address may be asked at all.
func usable(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, "https") && u.Hostname() != "" && u.User == nil
}

// Offer is a release a link led to: its manifest, signed and checked, and what it has for this device.
type Offer struct {
	Version string
	Sum     string // the manifest's sha256, for a form to say which release it means
	Kinds   []string

	m    update.Manifest
	from *url.URL
}

// Look gets the release a link leads to: its manifest and the signature, and nothing else.
func (g *Guard) Look(ctx context.Context, link string) (Offer, error) {
	at, sigAt, err := manifestAt(link)
	if err != nil {
		return Offer{}, err
	}
	slog.Info("rescue: looking for a release", "at", update.MaskAddress(at.String()))
	c := linkClient()
	defer c.CloseIdleConnections()
	body, err := small(ctx, c, at, maxManifest)
	if err != nil {
		return Offer{}, err
	}
	sig, err := small(ctx, c, sigAt, maxSignature)
	if err != nil {
		return Offer{}, fmt.Errorf("the manifest's signature: %w", err)
	}
	m, err := update.ReadSigned(releaseKey, body, sig)
	if err != nil {
		if !json.Valid(body) { // a page that says so in its own way
			return Offer{}, fmt.Errorf("%w: what is there is no manifest", errNoRelease)
		}
		return Offer{}, fmt.Errorf("%w: %w", errManifest, err)
	}
	hash := sha256.Sum256(body)
	o := Offer{Version: m.Version, Sum: hex.EncodeToString(hash[:]), m: m, from: at}
	for _, fw := range wanted(m, g.p.Board) {
		if fw.Size <= fw.most() {
			o.Kinds = append(o.Kinds, fw.Kind)
		}
	}
	if len(o.Kinds) == 0 {
		return Offer{}, fmt.Errorf("%w: %s", errNoneHere, m.Version)
	}
	slices.Sort(o.Kinds)
	slices.Reverse(o.Kinds) // the system first
	return o, nil
}

// TakeOffer downloads what an offer has of a kind, from where its signed manifest says it is.
func (g *Guard) TakeOffer(ctx context.Context, o Offer, kind string, progress func(float32)) (Firmware, error) {
	c := linkClient()
	defer c.CloseIdleConnections()
	fw, err := g.load(update.Through(ctx, c), o.m, kind, func(raw string) (string, error) {
		u, err := o.from.Parse(raw)
		if err != nil || !usable(u) {
			return "", fmt.Errorf("%w: the manifest has the file at one without https, or with a login", errRedirect)
		}
		return u.String(), nil
	}, progress)
	return fw, fault(err)
}

// small gets a file that is kept in memory.
func small(ctx context.Context, c *http.Client, at *url.URL, most int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return nil, errLink
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			ue.URL = update.MaskAddress(ue.URL)
		}
		return nil, fault(err)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 500 || code == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w: %s", errReach, resp.Status)
	case code != http.StatusOK:
		return nil, fmt.Errorf("%w: %s", errNoRelease, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, fault(err)
	}
	if int64(len(b)) > most {
		return nil, fmt.Errorf("%w: what is there is larger than %d bytes", errNoRelease, most)
	}
	return b, nil
}

// fault adds to a connection's error which of the page's sentences it is.
func fault(err error) error {
	var invalid x509.CertificateInvalidError
	var cert *tls.CertificateVerificationError
	// Not net.Error: a full disk's error is one as well.
	var request *url.Error
	var network *net.OpError
	var kind error
	switch {
	case err == nil, errors.Is(err, errAddress), errors.Is(err, errRedirect), errors.Is(err, errLink):
		return err
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired: // or not valid yet
		kind = errCertTime
	case errors.As(err, &cert):
		kind = errCert
	case errors.As(err, &request), errors.As(err, &network), errors.Is(err, context.DeadlineExceeded), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		kind = errReach
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}
