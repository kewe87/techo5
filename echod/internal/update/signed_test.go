package update

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadSigned(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 7
	key := base64.StdEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	b := Binary{URL: "https://example.com/x", SHA256: strings.Repeat("a", 64), Size: 5}
	body, err := json.Marshal(Manifest{
		Version: "v1.2.3", Binaries: map[string]Binary{"arm-dot": b},
		Expires: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := Sign(body, base64.StdEncoding.EncodeToString(seed))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ReadSigned(key, body, []byte(sig))
	if err != nil || m.Version != "v1.2.3" {
		t.Fatalf("ReadSigned = %q, %v", m.Version, err)
	}
	if !m.Expired(time.Now()) {
		t.Error("an expired manifest does not say so")
	}
	if _, err := ReadSigned(ReleaseKey(), body, []byte(sig)); err == nil {
		t.Error("another key's signature was taken for the release key's")
	}
	changed := []byte(strings.Replace(string(body), "v1.2.3", "v1.2.4", 1))
	if _, err := ReadSigned(key, changed, []byte(sig)); err == nil {
		t.Error("a changed manifest was believed")
	}
	if _, err := ReadSigned(key, make([]byte, maxManifest+1), []byte(sig)); err == nil {
		t.Error("an oversized manifest was read")
	}
}

// A build with a custom server asks that one first in Fetch, and believes its key. FetchRelease does neither.
func TestFetchReleaseAsksOnlyTheChannel(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 8
	key := base64.StdEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	b := Binary{URL: "https://example.com/x", SHA256: strings.Repeat("a", 64), Size: 5}
	body, err := json.Marshal(Manifest{Version: "v1.2.3", Binaries: map[string]Binary{"arm-dot": b}})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := Sign(body, base64.StdEncoding.EncodeToString(seed))
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, ".sig") {
			_, _ = w.Write([]byte(sig))
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	url, ck, cu := channelURL, customKey, customURL
	defer func() { channelURL, customKey, customURL = url, ck, cu }()
	channelURL = func(Channel) string { return srv.URL + "/channel/manifest.json" }
	customKey, customURL = key, srv.URL+"/custom"

	if m, err := FetchRelease(t.Context(), key); err != nil || m.Version != "v1.2.3" {
		t.Errorf("FetchRelease = %q, %v", m.Version, err)
	}
	for _, p := range asked {
		if !strings.HasPrefix(p, "/channel/") {
			t.Errorf("asked for %s", p)
		}
	}
	if _, err := FetchRelease(t.Context(), ReleaseKey()); err == nil {
		t.Error("a manifest signed by another key was believed")
	}
}

// LinkTransport connects through what it is given, past any proxy, and believes the image's own roots alone.
func TestLinkTransport(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	files, dirs := publicRootFiles, publicRootDirs
	defer func() { publicRootFiles, publicRootDirs = files, dirs }()
	publicRootDirs = func() []string { return nil }
	root := func(b []byte) {
		f := filepath.Join(t.TempDir(), "roots.crt")
		if err := os.WriteFile(f, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b}), 0o600); err != nil {
			t.Fatal(err)
		}
		publicRootFiles = []string{f}
	}
	get := func() (dialed []string, err error) {
		c := &http.Client{Transport: LinkTransport(func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
		})}
		resp, err := c.Get("https://example.com/")
		if err == nil {
			resp.Body.Close()
		}
		return dialed, err
	}

	root(srv.Certificate().Raw)
	if dialed, err := get(); err != nil || len(dialed) != 1 || dialed[0] != "example.com:443" {
		t.Errorf("a server the image trusts: dialed %q, %v", dialed, err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	root(der)
	var refused *tls.CertificateVerificationError
	if _, err := get(); !errors.As(err, &refused) {
		t.Errorf("a server the image does not trust: %v", err)
	}
}

func TestOlder(t *testing.T) {
	for _, c := range []struct {
		offered, running string
		want             bool
	}{{"v1.0.1", "v1.0.2", true}, {"v1.0.2", "v1.0.2", false}, {"v1.0.3", "v1.0.2", false}, {"v1.0.1", "", false}} {
		if got := Older(c.offered, c.running); got != c.want {
			t.Errorf("Older(%q, %q) = %v", c.offered, c.running, got)
		}
	}
}
