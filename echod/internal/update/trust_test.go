package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testKey(t *testing.T) (seed, pub string) {
	t.Helper()
	p, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k.Seed()), base64.StdEncoding.EncodeToString(p)
}

func TestSignatureVerifies(t *testing.T) {
	seed, pub := testKey(t)
	manifest := []byte(`{"version":"1.2.3"}`)
	sig, err := Sign(manifest, seed)
	if err != nil {
		t.Fatal(err)
	}
	if err := verify(manifest, []byte(sig), pub); err != nil {
		t.Errorf("a good signature was refused: %v", err)
	}
	if err := verify([]byte(`{"version":"6.6.6"}`), []byte(sig), pub); err == nil {
		t.Error("a changed manifest passed")
	}
	_, other := testKey(t)
	if err := verify(manifest, []byte(sig), other); err == nil {
		t.Error("another key's check passed")
	}
	if err := verify(manifest, []byte("not base64!"), pub); err == nil {
		t.Error("a malformed signature passed")
	}
}

// A manifest is taken from the channel only with its signature, and not at all before the clock is set.
func TestFetchNeedsTheSignatureAndTheClock(t *testing.T) {
	seed, pub := testKey(t)
	body, _ := json.Marshal(Manifest{Version: "9.9.9", Binaries: map[string]Binary{
		arch: {URL: "https://example/echod", SHA256: strings.Repeat("a", 64), Size: 1},
	}})
	good, _ := Sign(body, seed)
	sig := good
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/manifest.json.sig", func(w http.ResponseWriter, _ *http.Request) {
		if sig == "" {
			http.NotFound(w, nil)
			return
		}
		_, _ = w.Write([]byte(sig))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	restoreKey, restoreClock, restoreURL := releaseKey, clockSet, channelURL
	t.Cleanup(func() { releaseKey, clockSet, channelURL = restoreKey, restoreClock, restoreURL })
	releaseKey = pub
	clockSet = func() bool { return true }
	channelURL = func(Channel) string { return srv.URL + "/manifest.json" }

	if m, err := Fetch(context.Background(), Stable); err != nil || m.Version != "9.9.9" {
		t.Fatalf("a signed manifest: %v, %v", m.Version, err)
	}
	sig = ""
	if _, err := Fetch(context.Background(), Stable); err == nil {
		t.Error("an unsigned manifest was taken")
	}
	_, otherPub := testKey(t)
	sig, releaseKey = good, otherPub
	if _, err := Fetch(context.Background(), Stable); err == nil {
		t.Error("a manifest signed by another key was taken")
	}
	releaseKey = pub
	clockSet = func() bool { return false }
	if _, err := Fetch(context.Background(), Stable); !errors.Is(err, ErrClock) {
		t.Errorf("fetched on an unset clock: %v", err)
	}
}

// The add-on catalog is taken only with the release key's signature over its domain and exactly what
// was served, and not before the clock is set; VerifyCatalog checks a kept copy the same way. A
// signature made over the bare bytes, as a firmware manifest's is, does not verify a catalog, and a
// catalog's does not verify as a manifest's.
func TestFetchSignedCatalogNeedsItsOwnSignatureAndTheClock(t *testing.T) {
	seed, pub := testKey(t)
	body := []byte(`{"serial":1}`)
	good, _ := SignCatalog(body, seed)
	sig := good
	mux := http.NewServeMux()
	mux.HandleFunc("/catalog.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/catalog.json.sig", func(w http.ResponseWriter, _ *http.Request) {
		if sig == "" {
			http.NotFound(w, nil)
			return
		}
		_, _ = w.Write([]byte(sig))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	restoreKey, restoreClock := releaseKey, clockSet
	t.Cleanup(func() { releaseKey, clockSet = restoreKey, restoreClock })
	releaseKey = pub
	clockSet = func() bool { return true }

	got, gotSig, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog.json", 1<<10)
	if err != nil || string(got) != string(body) {
		t.Fatalf("a signed catalog: %q, %v", got, err)
	}
	if err := VerifyCatalog(got, gotSig); err != nil {
		t.Errorf("the kept copy does not verify: %v", err)
	}
	if err := VerifyCatalog([]byte(`{"serial":2}`), gotSig); err == nil {
		t.Error("a changed copy verified")
	}
	if err := verify(body, gotSig, pub); err == nil {
		t.Error("a catalog's signature verified as a manifest's")
	}
	sig, _ = Sign(body, seed)
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog.json", 1<<10); err == nil {
		t.Error("a manifest-style signature was taken for a catalog")
	}
	sig = ""
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog.json", 1<<10); err == nil {
		t.Error("an unsigned file was taken")
	} else if errors.Is(err, ErrNotFound) {
		t.Errorf("a missing signature reads as a missing catalog: %v", err)
	}
	sig = good
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog.json", 4); err == nil {
		t.Error("a file over the limit was taken")
	}
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/nothing.json", 1<<10); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing file: %v, want ErrNotFound", err)
	}
	clockSet = func() bool { return false }
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog.json", 1<<10); !errors.Is(err, ErrClock) {
		t.Errorf("fetched on an unset clock: %v", err)
	}
}

// The two catalog formats are signed under domains of their own: a format 1 catalog's signature never
// verifies as format 2's, nor the other way, and neither as a firmware manifest's. A device asking for
// one file can then never be handed the other's bytes, signed as they are, as it.
func TestTheCatalogFormatsAreSignedApart(t *testing.T) {
	seed, pub := testKey(t)
	restoreKey, restoreClock := releaseKey, clockSet
	t.Cleanup(func() { releaseKey, clockSet = restoreKey, restoreClock })
	releaseKey = pub
	clockSet = func() bool { return true }

	body := []byte(`{"format":2,"serial":1}`)
	v1, _ := SignCatalog(body, seed)
	v2, _ := SignCatalogV2(body, seed)
	if err := VerifyCatalogV2(body, []byte(v2)); err != nil {
		t.Fatalf("a format 2 signature: %v", err)
	}
	if err := VerifyCatalog(body, []byte(v1)); err != nil {
		t.Fatalf("a format 1 signature: %v", err)
	}
	if err := VerifyCatalog(body, []byte(v2)); err == nil {
		t.Error("a format 2 signature verified as format 1's")
	}
	if err := VerifyCatalogV2(body, []byte(v1)); err == nil {
		t.Error("a format 1 signature verified as format 2's")
	}
	if err := verify(body, []byte(v2), pub); err == nil {
		t.Error("a format 2 signature verified as a manifest's")
	}
	manifest, _ := Sign(body, seed)
	if err := VerifyCatalogV2(body, []byte(manifest)); err == nil {
		t.Error("a manifest's signature verified as a format 2 catalog's")
	}

	sig := v2
	mux := http.NewServeMux()
	mux.HandleFunc("/catalog-v2.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/catalog-v2.json.sig", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(sig)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if _, _, err := FetchSignedCatalogV2(context.Background(), srv.URL+"/catalog-v2.json", 1<<10); err != nil {
		t.Errorf("a signed format 2 catalog: %v", err)
	}
	if _, _, err := FetchSignedCatalog(context.Background(), srv.URL+"/catalog-v2.json", 1<<10); err == nil {
		t.Error("a format 2 catalog was fetched as format 1")
	}
	sig = v1
	if _, _, err := FetchSignedCatalogV2(context.Background(), srv.URL+"/catalog-v2.json", 1<<10); err == nil {
		t.Error("a format 1 signature was taken for a format 2 catalog")
	}
	if _, _, err := FetchSignedCatalogV2(context.Background(), srv.URL+"/nothing.json", 1<<10); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing format 2 catalog: %v, want ErrNotFound", err)
	}
}

// The add-on catalog is the original's, signed with its maintainer's key, so a catalog is believed with
// this build's release key or catalogKey; a firmware manifest, which is installed as root, only with the
// release key. Each key's catalog verifies under its own domain only.
func TestCatalogIsBelievedWithTheCatalogKeyAndTheManifestIsNot(t *testing.T) {
	forkSeed, forkPub := testKey(t)
	upSeed, upPub := testKey(t)
	foreignSeed, _ := testKey(t)
	restoreRel, restoreCat, restoreClock := releaseKey, catalogKey, clockSet
	t.Cleanup(func() { releaseKey, catalogKey, clockSet = restoreRel, restoreCat, restoreClock })
	releaseKey, catalogKey = forkPub, upPub
	clockSet = func() bool { return true }

	body := []byte(`{"format":2,"serial":7}`)
	sign := func(f func([]byte, string) (string, error), seed string) []byte {
		s, err := f(body, seed)
		if err != nil {
			t.Fatal(err)
		}
		return []byte(s)
	}
	for _, c := range []struct {
		name   string
		verify func(body, sig []byte) error
		sign   func([]byte, string) (string, error)
		other  func([]byte, string) (string, error)
	}{
		{"format 1", VerifyCatalog, SignCatalog, SignCatalogV2},
		{"format 2", VerifyCatalogV2, SignCatalogV2, SignCatalog},
	} {
		if err := c.verify(body, sign(c.sign, forkSeed)); err != nil {
			t.Errorf("%s: a catalog signed with the fork's key: %v", c.name, err)
		}
		if err := c.verify(body, sign(c.sign, upSeed)); err != nil {
			t.Errorf("%s: a catalog signed with the original's key: %v", c.name, err)
		}
		if err := c.verify(body, sign(c.sign, foreignSeed)); err == nil {
			t.Errorf("%s: a catalog signed with another key was believed", c.name)
		}
		if err := c.verify([]byte(`{"format":2,"serial":8}`), sign(c.sign, upSeed)); err == nil {
			t.Errorf("%s: a changed catalog was believed", c.name)
		}
		// The other format's domain, and a manifest's (no domain), never verify a catalog, with either key.
		for _, seed := range []string{forkSeed, upSeed} {
			if err := c.verify(body, sign(c.other, seed)); err == nil {
				t.Errorf("%s: the other format's signature was believed", c.name)
			}
			if err := c.verify(body, sign(Sign, seed)); err == nil {
				t.Errorf("%s: a manifest's signature was believed as a catalog's", c.name)
			}
		}
	}

	// A firmware manifest is believed with the release key alone: the original's key, which signs
	// catalogs here, does not sign what is installed as root, however it signed it.
	if err := verify(body, sign(Sign, forkSeed), releaseKey); err != nil {
		t.Errorf("a manifest signed with the fork's key: %v", err)
	}
	if err := verify(body, sign(Sign, upSeed), releaseKey); err == nil {
		t.Error("a manifest signed with the original's key was believed")
	}
	if err := verify(body, sign(SignCatalogV2, upSeed), releaseKey); err == nil {
		t.Error("a catalog signed with the original's key was believed as a manifest")
	}

	mbody, _ := json.Marshal(Manifest{Version: "9.9.9", Binaries: map[string]Binary{
		arch: {URL: "https://example/echod", SHA256: strings.Repeat("a", 64), Size: 1},
	}})
	sig := ""
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(mbody) })
	mux.HandleFunc("/manifest.json.sig", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(sig)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	restoreURL := channelURL
	t.Cleanup(func() { channelURL = restoreURL })
	channelURL = func(Channel) string { return srv.URL + "/manifest.json" }
	sig, _ = Sign(mbody, upSeed)
	if _, err := Fetch(context.Background(), Stable); err == nil {
		t.Error("a manifest signed with the original's key was fetched")
	}
	sig, _ = Sign(mbody, forkSeed)
	if m, err := Fetch(context.Background(), Stable); err != nil || m.Version != "9.9.9" {
		t.Errorf("a manifest signed with the fork's key: %v, %v", m.Version, err)
	}
}

// The compiled-in keys are two different usable keys.
func TestTheBuiltInKeysAreTwo(t *testing.T) {
	for name, k := range map[string]string{"releaseKey": releaseKey, "catalogKey": catalogKey} {
		if b, err := base64.StdEncoding.DecodeString(k); err != nil || len(b) != ed25519.PublicKeySize {
			t.Errorf("%s is not a base64 ed25519 public key", name)
		}
	}
	if releaseKey == catalogKey {
		t.Error("the catalog key is the release key: nothing is added")
	}
}
