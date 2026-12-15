package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// What is fetched for an added add-on source comes from the internet and from nowhere else.
func TestOnlyTheInternetIsReachedForAnAddedSource(t *testing.T) {
	for addr, want := range map[string]bool{
		"140.82.121.4": true, "2606:50c0:8000::153": true, "::ffff:140.82.121.4": true,
		"127.0.0.1": false, "::1": false, "0.0.0.0": false, "10.0.0.1": false, "172.16.4.1": false, "192.168.1.10": false,
		"169.254.1.1": false, "100.64.0.10": false, "100.127.1.1": false, "198.18.0.1": false, "224.0.0.251": false,
		"255.255.255.255": false, "fe80::1": false, "fd7a:115c:a1e0::1": false, "fc00::1": false, "ff02::1": false,
		"::ffff:192.168.1.10": false, "2002:c0a8:10a::1": false,
	} {
		if got := onInternet(netip.MustParseAddr(addr)); got != want {
			t.Errorf("onInternet(%s) = %v", addr, got)
		}
	}

	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	if c, err := guardedDialer().DialContext(context.Background(), "tcp", srv.Listener.Addr().String()); err == nil {
		c.Close()
		t.Error("a connection to the device itself was made")
	}
	if clientFor(context.Background()) != client || clientFor(PublicOnly(context.Background())) != publicClient {
		t.Error("the wrong client")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	if err := publicClient.CheckRedirect(req, []*http.Request{req}); err == nil {
		t.Error("a redirect to plain http was followed")
	}
	if hit {
		t.Error("the server was reached")
	}
}

// A source's catalog is believed with its own key and with no other: not with the keys compiled in, and
// its key signs no manifest.
func TestASourcesKeySpeaksOnlyForItsCatalog(t *testing.T) {
	pair := func() (pub, seed string) {
		p, s, _ := ed25519.GenerateKey(rand.Reader)
		return base64.StdEncoding.EncodeToString(p), base64.StdEncoding.EncodeToString(s.Seed())
	}
	mine, mineSeed := pair()
	_, otherSeed := pair()
	release, releaseSeed := pair()
	oldRelease, oldCatalog := releaseKey, catalogKey
	releaseKey, catalogKey = release, release
	defer func() { releaseKey, catalogKey = oldRelease, oldCatalog }()

	body := []byte(`{"format":2}`)
	sign := func(seed string) []byte {
		s, err := SignCatalogV2(body, seed)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(s)
	}
	if err := VerifyCatalogBy(mine, body, sign(mineSeed)); err != nil {
		t.Errorf("its own key: %v", err)
	}
	for name, seed := range map[string]string{"another source's": otherSeed, "the release's": releaseSeed} {
		if err := VerifyCatalogBy(mine, body, sign(seed)); !errors.Is(err, ErrOtherKey) {
			t.Errorf("%s key was believed for this source: %v", name, err)
		}
	}
	if err := VerifyCatalogV2(body, sign(mineSeed)); err == nil {
		t.Error("the source's key was believed for the original's catalog")
	}
	if s, _ := Sign(body, mineSeed); verify(body, []byte(s), releaseKey) == nil || VerifyCatalogBy(mine, body, []byte(s)) == nil {
		t.Error("a signature without the catalog's domain was believed")
	}
	if err := VerifyCatalogBy("", body, sign(mineSeed)); err == nil || strings.Contains(err.Error(), "trusted") {
		t.Errorf("no key at all: %v", err)
	}
}
