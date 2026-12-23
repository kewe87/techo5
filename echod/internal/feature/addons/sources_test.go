package addons

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// web is the sources' files as the internet serves them, by url.
type web map[string][]byte

// testSource is a source on the web, with a key of its own.
type testSource struct {
	r         *rig
	web       web
	name      string
	address   string
	base      string
	pub, seed string
}

func (r *rig) web() web {
	w := web{}
	oldPublic, oldFetch := fetchPublic, fetchSignedBy
	r.t.Cleanup(func() { fetchPublic, fetchSignedBy = oldPublic, oldFetch })
	get := func(url string) ([]byte, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if b, ok := w[url]; ok {
			return b, nil
		}
		return nil, fmt.Errorf("fetching %s: %w", url, update.ErrNotFound)
	}
	fetchPublic = func(_ context.Context, url string, _ int64) ([]byte, error) { return get(url) }
	// As update.FetchCatalogBy is, with its check of the signature.
	fetchSignedBy = func(_ context.Context, url, key string, _ int64) ([]byte, []byte, error) {
		body, err := get(url)
		if err != nil {
			return nil, nil, err
		}
		sig, err := get(url + ".sig")
		if err != nil {
			return nil, nil, errors.New("no signature")
		}
		return body, sig, update.VerifyCatalogBy(key, body, sig)
	}
	// Downloads come from the test server, which is on this machine: the mark is noted, not obeyed.
	r.m.download = func(ctx context.Context, b update.Binary, to string, p func(float32)) error {
		r.mu.Lock()
		w["public-only"] = []byte(fmt.Sprint(update.IsPublicOnly(ctx)))
		r.mu.Unlock()
		return r.assets.download(context.Background(), b, to, p)
	}
	return w
}

func (r *rig) source(w web, name, repo string) *testSource {
	s := &testSource{r: r, web: w, name: name, address: "github.com/" + repo, base: "https://raw.githubusercontent.com/" + repo + "/HEAD/"}
	s.newKey()
	return s
}

func (s *testSource) newKey() {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s.pub, s.seed = base64.StdEncoding.EncodeToString(pub), base64.StdEncoding.EncodeToString(priv.Seed())
	b, _ := json.Marshal(description{Name: s.name, Key: s.pub})
	s.put("source.json", b)
}

func (s *testSource) put(file string, b []byte) {
	s.r.mu.Lock()
	s.web[s.base+file] = b
	s.r.mu.Unlock()
}

func (s *testSource) serve(serial int64, list ...catalog.Addon) {
	b, _ := json.Marshal(catalog.Catalog{Format: 2, Serial: serial, Expires: s.r.clock.Now().Add(30 * 24 * time.Hour), Addons: list})
	sig, err := update.SignCatalogV2(b, s.seed)
	if err != nil {
		s.r.t.Fatal(err)
	}
	s.put("catalog-v2.json", b)
	s.put("catalog-v2.json.sig", []byte(sig))
}

// quiet is a version that opens no ports, so that it can run beside another.
func (r *rig) quiet(id, ver string) catalog.Version {
	v := r.version(id, ver, nil)
	v.Ports = nil
	m := r.assets.put("/"+id+"/"+ver+"/addon.json", manifestFor(id, v))
	v.Manifest = &m
	return v
}

func (s *testSource) id() string { return sourceID(s.address) }

// add looks at the source and trusts it.
func (s *testSource) add() {
	s.r.t.Helper()
	a, err := s.r.m.LookSource(context.Background(), s.address)
	if err != nil {
		s.r.t.Fatal(err)
	}
	if err := s.r.m.TrustSource(context.Background(), a); err != nil {
		s.r.t.Fatal(err)
	}
}

// listing is what a source offers of an add-on.
func (r *rig) listing(source, id string) (Listing, bool) {
	for _, l := range r.m.Available() {
		if l.Source.ID == source && l.Addon.ID == id {
			return l, true
		}
	}
	return Listing{}, false
}

func (r *rig) installFrom(source, id string) error {
	l, ok := r.listing(source, id)
	if !ok {
		return errors.New("not offered")
	}
	err := r.m.InstallFrom(context.Background(), source, id, l.Version.Version, l.Shown, true)
	if err == nil {
		r.waitState(id, StateRunning)
	}
	return err
}

func TestWhatIsASourcesAddress(t *testing.T) {
	const print = "00112233445566778899aabbccddeeff"
	for _, c := range []struct{ in, address, base, print string }{
		{"https://github.com/Owner/Repo", "github.com/owner/repo", "https://raw.githubusercontent.com/owner/repo/HEAD/", ""},
		{" github.com/owner/repo/ ", "github.com/owner/repo", "https://raw.githubusercontent.com/owner/repo/HEAD/", ""},
		{"www.github.com/owner/repo.git", "github.com/owner/repo", "https://raw.githubusercontent.com/owner/repo/HEAD/", ""},
		{"https://github.com/owner/repo/tree/main#techo5-addons=" + strings.ToUpper(print), "github.com/owner/repo", "https://raw.githubusercontent.com/owner/repo/HEAD/", print},
		{"https://github.com/owner/repo#readme", "github.com/owner/repo", "https://raw.githubusercontent.com/owner/repo/HEAD/", ""},
		{"https://Example.org/Addons/source.json", "example.org/Addons", "https://example.org/Addons/", ""},
		{"example.org:8443", "example.org:8443", "https://example.org:8443/", ""},
		{"example.org/a/../b", "example.org/b", "https://example.org/b/", ""},
	} {
		address, base, print, err := parseAddress(c.in)
		if err != nil || address != c.address || base != c.base || print != c.print {
			t.Errorf("%q: %q %q %q %v", c.in, address, base, print, err)
		}
		// What is kept reads back as itself.
		if again, base2, _, err := parseAddress(address); err != nil || again != address || base2 != base {
			t.Errorf("%q does not read back: %q %q %v", address, again, base2, err)
		}
	}
	for _, in := range []string{"", "repo", "http://example.org", "ftp://example.org/x", "github.com/owner", "https://github.com",
		"https://me:pw@example.org", "https://example.org/?a=b", "https://ex\u0430mple.org/x", "https://example.org/a b", "localhost/x",
		"https://example.org/%2e%2e/x", "https://example.org/x#techo5-addons=12", "WIFI:S:home;T:WPA;P:secret;;", "javascript:alert(1)",
		"https://example.org/" + strings.Repeat("a", 600)} {
		if address, _, _, err := parseAddress(in); err == nil {
			t.Errorf("%q was taken for %q", in, address)
		}
	}
}

// The whole of it: a source looked at by its link, trusted, its add-on installed, updated from there and
// nowhere else, and still running once the source is gone.
func TestAnAddedSource(t *testing.T) {
	r := newRig(t)
	r.serve(catalog.Catalog{Format: 2, Serial: 1, Addons: []catalog.Addon{entry("techo5-plex", r.version("techo5-plex", "0.1.0", nil))}})
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	s.serve(1, entry("garden", r.quiet("garden", "1.0.0")))
	r.run()
	ctx := context.Background()

	a, err := r.m.LookSource(ctx, SourceLink(Source{Address: s.address, Key: s.pub}))
	if err != nil || a.Name != s.name || a.Address != s.address || a.Addons != 1 || !a.Checked || a.KeyChanged {
		t.Fatalf("looked at the source: %+v, %v", a, err)
	}
	if len(r.m.Sources()) != 1 || exists(r.m.sourceDir(a.ID)) {
		t.Error("looking at a source kept it")
	}
	if err := r.m.TrustSource(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.LookSource(ctx, s.address); !errors.Is(err, ErrSourceHave) {
		t.Errorf("looked at again: %v", err)
	}
	if st := r.m.Sources(); len(st) != 2 || !st[0].BuiltIn || st[1].Name != s.name || st[1].Addons != 1 || !st[1].Have || st[1].Problem != "" {
		t.Errorf("sources: %+v", st)
	}

	// The original's Install does not reach into it, and it installs only as itself.
	l, ok := r.listing(s.id(), "garden")
	if !ok || l.Source.Name != s.name {
		t.Fatalf("what the source lists: %+v", r.m.Available())
	}
	if err := r.m.Install(ctx, "garden", "1.0.0", l.Shown, true); err == nil {
		t.Fatal("an added source's add-on was installed as the original's")
	}
	if err := r.installFrom(s.id(), "garden"); err != nil {
		t.Fatal(err)
	}
	if string(w["public-only"]) != "true" {
		t.Error("its files were not held to the internet")
	}
	if st := r.state("garden"); st.Source.Name != s.name || st.Version != "1.0.0" {
		t.Errorf("installed: %+v", st)
	}
	if err := r.installFrom(OriginalSource, "techo5-plex"); err != nil {
		t.Fatal(err)
	}
	if string(w["public-only"]) != "false" || r.state("techo5-plex").Source.ID != OriginalSource {
		t.Error("the original's add-on was not installed as it was before")
	}

	// A newer version of it in the original's catalog is none of its business; one in its own is.
	r.serve(catalog.Catalog{Format: 2, Serial: 2, Addons: []catalog.Addon{entry("garden", r.version("garden", "9.0.0", nil))}})
	if err := r.m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if u := r.state("garden").Update; u != nil {
		t.Fatalf("an update from another source: %+v", u)
	}
	s.serve(2, entry("garden", r.quiet("garden", "1.1.0")))
	if err := r.m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if u := r.state("garden").Update; u == nil || u.Version != "1.1.0" {
		t.Fatalf("no update from its own source: %+v", u)
	}

	// It is all there after a restart.
	m := newManager(r.m.root, r.clock, r.tables.run)
	m.device = r.m.device
	m.load()
	if st := m.Sources(); len(st) != 2 || st[1].Key != s.pub || !st[1].Have {
		t.Errorf("after a restart: %+v", st)
	}

	if err := r.m.RemoveSource(s.id()); err != nil {
		t.Fatal(err)
	}
	st := r.state("garden")
	if st.Version != "1.0.0" || !st.Enabled || st.Update != nil || st.Source.Name != "" {
		t.Errorf("with its source gone: %+v", st)
	}
	if err := r.m.Update(ctx, "garden", "", true, false); !errors.Is(err, ErrSourceGone) {
		t.Errorf("updated with its source gone: %v", err)
	}
	if exists(r.m.sourceDir(s.id())) || len(r.m.Sources()) != 1 {
		t.Error("something of the source stayed")
	}
}

// What is wrong with a source is found before the owner is asked anything.
func TestASourceThatIsNotRightIsNotAskedAbout(t *testing.T) {
	r := newRig(t)
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	look := func(text string) error {
		_, err := r.m.LookSource(context.Background(), text)
		return err
	}
	if err := look("github.com/owner/nothing"); !errors.Is(err, ErrNoSource) {
		t.Errorf("nothing there: %v", err)
	}
	if err := look(s.address); !errors.Is(err, ErrNoSource) {
		t.Errorf("no catalog: %v", err)
	}
	s.serve(1)
	if err := look(s.address); err != nil {
		t.Errorf("an empty catalog: %v", err)
	}
	other := r.source(w, "Other", "owner/other")
	if err := look(SourceLink(Source{Address: s.address, Key: other.pub})); !errors.Is(err, ErrSourceKey) {
		t.Errorf("a link with another key: %v", err)
	}
	s.newKey() // the description has a key the catalog is not signed with
	if err := look(s.address); !errors.Is(err, ErrSourceSigned) {
		t.Errorf("a catalog signed by another key: %v", err)
	}
	for name, d := range map[string]string{
		"no key": `{"name":"Garden"}`, "a short key": `{"name":"Garden","key":"AAAA"}`, "not json": `<html>`,
		"no name":         `{"name":" ","key":"` + s.pub + `"}`,
		"a turned name":   `{"name":"Garden\u202eeno","key":"` + s.pub + `"}`,
		"a two-line name": `{"name":"Garden\nTrusted","key":"` + s.pub + `"}`,
		"a long name":     `{"name":"` + strings.Repeat("a", 41) + `","key":"` + s.pub + `"}`,
	} {
		s.put("source.json", []byte(d))
		if err := look(s.address); !errors.Is(err, ErrSourceInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(r.m.Sources()) != 1 {
		t.Error("one of them was kept")
	}
}

// A source whose key changed offers nothing new until the owner is asked again, and an older catalog of
// its own is not taken either.
func TestASourceWithAnotherKeyWaitsForTheOwner(t *testing.T) {
	r := newRig(t)
	r.serve(catalog.Catalog{Format: 2, Serial: 1})
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	s.serve(5, entry("garden", r.quiet("garden", "1.0.0")))
	r.run()
	s.add()
	if err := r.installFrom(s.id(), "garden"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	s.serve(4, entry("garden", r.version("garden", "1.2.0", nil)))
	if err := r.m.Refresh(ctx); !errors.Is(err, errOlder) {
		t.Errorf("an older catalog: %v", err)
	}
	s.newKey()
	s.serve(1, entry("garden", r.version("garden", "2.0.0", nil)))
	if err := r.m.Refresh(ctx); !errors.Is(err, update.ErrOtherKey) {
		t.Errorf("a catalog under a new key: %v", err)
	}
	st := r.m.Sources()[1]
	if !st.OtherKey || st.Problem == "" || r.state("garden").Update != nil || r.state("garden").Version != "1.0.0" {
		t.Errorf("the source: %+v, its add-on: %+v", st, r.state("garden"))
	}

	a, err := r.m.LookSource(ctx, s.address)
	if err != nil || !a.KeyChanged {
		t.Fatalf("looked at with its new key: %+v, %v", a, err)
	}
	if err := r.m.TrustSource(ctx, a); err != nil {
		t.Fatal(err)
	}
	if st := r.m.Sources(); len(st) != 2 || st[1].OtherKey || st[1].Key != s.pub {
		t.Errorf("sources: %+v", st)
	}
	if u := r.state("garden").Update; u == nil || u.Version != "2.0.0" {
		t.Errorf("the update under the key trusted now: %+v", u)
	}
}

// One source's failure, or its going, is not the others'; and the original's can be switched off.
func TestSourcesStandApart(t *testing.T) {
	r := newRig(t)
	r.serve(catalog.Catalog{Format: 2, Serial: 1, Addons: []catalog.Addon{entry("techo5-plex", r.version("techo5-plex", "0.1.0", nil))}})
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	s.serve(7, entry("garden", r.quiet("garden", "1.0.0")))
	r.run()
	s.add()
	if n := r.m.cat.highestSeen(); n != 1 {
		t.Errorf("the source's serial reached the original's: %d", n)
	}
	s.put("catalog-v2.json", []byte("{}"))
	r.serve(catalog.Catalog{Format: 2, Serial: 2, Addons: []catalog.Addon{entry("techo5-plex", r.version("techo5-plex", "0.2.0", nil))}})
	if err := r.m.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), s.name) {
		t.Errorf("the failure does not say whose it is: %v", err)
	}
	if l, _ := r.listing(OriginalSource, "techo5-plex"); l.Version.Version != "0.2.0" {
		t.Errorf("the original's was held up: %+v", l)
	}
	if _, ok := r.listing(s.id(), "garden"); !ok {
		t.Error("the catalog believed before is gone")
	}

	if err := r.installFrom(OriginalSource, "techo5-plex"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SwitchSource(OriginalSource, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.listing(OriginalSource, "techo5-plex"); ok || !r.m.Sources()[0].Off || r.state("techo5-plex").State == "" {
		t.Error("switched off, it still offers, or took its add-on along")
	}
	m := newManager(r.m.root, r.clock, r.tables.run)
	m.load()
	if !m.Sources()[0].Off {
		t.Error("switched on again by a restart")
	}
	if r.m.SwitchSource(s.id(), false) == nil || r.m.RemoveSource(OriginalSource) == nil {
		t.Error("an added source was switched off, or the original's removed")
	}
}

// Two sources with an add-on of the same id: both are shown, one is installed, and what it leaves when it
// is removed with its state kept is not handed to the other's.
func TestTheSameAddonInTwoSources(t *testing.T) {
	r := newRig(t)
	r.serve(catalog.Catalog{Format: 2, Serial: 1, Addons: []catalog.Addon{entry("garden", r.quiet("garden", "1.0.0"))}})
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	s.serve(1, entry("garden", r.quiet("garden", "1.0.0")))
	r.run()
	s.add()
	if a, _ := r.listing(OriginalSource, "garden"); a.Elsewhere != s.name {
		t.Errorf("the original's: %+v", a)
	}
	if b, _ := r.listing(s.id(), "garden"); b.Elsewhere != "TECHO5" || b.DropsKept {
		t.Errorf("the source's: %+v", b)
	}
	if err := r.installFrom(OriginalSource, "garden"); err != nil {
		t.Fatal(err)
	}
	if err := r.installFrom(s.id(), "garden"); err == nil {
		t.Fatal("both were installed")
	}
	before := r.procs.last().spec.Cred
	secret := filepath.Join(r.dir("garden"), "state", "login")
	if err := os.WriteFile(secret, []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	// As a build from before there were sources left it.
	if err := os.Remove(filepath.Join(r.dir("garden"), "source")); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Remove("garden", true); err != nil {
		t.Fatal(err)
	}
	if a, _ := r.listing(OriginalSource, "garden"); a.DropsKept {
		t.Error("the original's would lose its own state")
	}
	if b, _ := r.listing(s.id(), "garden"); !b.DropsKept {
		t.Error("the card does not say that what was kept goes")
	}
	if err := r.installFrom(s.id(), "garden"); err != nil {
		t.Fatal(err)
	}
	if exists(secret) {
		t.Error("the other source's add-on was handed the login")
	}
	// The Panel has no per-add-on user: the module runs inside the daemon.
	if now := r.procs.last().spec.Cred; !wasmHost && now.UID == before.UID {
		t.Error("it runs as the same user as the one before")
	}

	// Its own state it gets back.
	if err := os.WriteFile(secret, []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Remove("garden", true); err != nil {
		t.Fatal(err)
	}
	if err := r.installFrom(s.id(), "garden"); err != nil || !exists(secret) {
		t.Errorf("installed again from the same source: %v, state kept %v", err, exists(secret))
	}
}

// A device that had add-ons before there were sources goes on as it was: they are the original's.
func TestAddonsInstalledBeforeThereWereSources(t *testing.T) {
	r, _ := plexRig(t)
	if err := r.m.Install(context.Background(), "techo5-plex", "0.1.0", r.shown("techo5-plex", "0.1.0"), true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(r.dir("techo5-plex"), "installed.json"))
	if err != nil || strings.Contains(string(b), `"source"`) {
		t.Errorf("the original's add-on names a source, which an older build does not know: %s %v", b, err)
	}
	if exists(filepath.Join(r.m.root, ".sources")) {
		t.Error("a device with only the original's source keeps a list")
	}
	if s := r.state("techo5-plex"); s.Source.ID != OriginalSource || !s.Source.BuiltIn {
		t.Errorf("its source: %+v", s.Source)
	}
}

func TestThereIsALimitToSources(t *testing.T) {
	r := newRig(t)
	w := r.web()
	var asked Asked
	for i := range maxSources {
		s := r.source(w, "Source", fmt.Sprintf("owner/repo%d", i))
		s.serve(1)
		if i < maxSources-2 {
			s.add()
		} else if i == maxSources-2 {
			asked, _ = r.m.LookSource(context.Background(), s.address)
			s.add()
		} else if _, err := r.m.LookSource(context.Background(), s.address); !errors.Is(err, ErrSourcesFull) {
			t.Errorf("one too many: %v", err)
		}
	}
	asked.ID, asked.Address = sourceID("example.org"), "example.org"
	if err := r.m.TrustSource(context.Background(), asked); !errors.Is(err, ErrSourcesFull) || len(r.m.Sources()) != maxSources {
		t.Errorf("one asked about before the list filled: %v", err)
	}
}

// Every error of adding a source has words, on the device and the setup page both.
func TestSourceErrorsHaveWords(t *testing.T) {
	for _, err := range []error{ErrSourceAddress, ErrNoSource, ErrSourceInvalid, ErrSourceKey, ErrSourceSigned, ErrSourcesFull, ErrSourceHave,
		fmt.Errorf("%w: timeout", ErrSourceOffline)} {
		if key := SourceErrorKey(err); key == "" || !slices.Contains(locale.Keys("addonsrc_err_"), key) {
			t.Errorf("%v: no words (%q)", err, key)
		}
	}
}

// This edition's own source is there from the start beside the original's, under its own key: it offers and
// installs, can be switched off and not removed, and its address typed again adds nothing.
func TestTheEditionsOwnSource(t *testing.T) {
	r := newRig(t)
	r.serve(catalog.Catalog{Format: 2, Serial: 1, Addons: []catalog.Addon{entry("techo5-plex", r.quiet("techo5-plex", "0.1.0"))}})
	w := r.web()
	s := r.source(w, "Our add-ons", "owner/ours")
	s.serve(1, entry("garden", r.quiet("garden", "1.0.0")))
	// Added by its address before the firmware came with it: not there twice afterwards.
	s.add()
	start := func() *Manager {
		m := newManager(r.m.root, r.clock, r.tables.run)
		m.edition = m.newSource(builtIn(s.name, s.address, s.pub))
		m.device, m.download = r.m.device, r.m.download
		m.load()
		return m
	}
	r.m = start()
	if err := r.m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := r.m.Sources(); len(st) != 2 || st[1].ID != s.id() || !st[1].BuiltIn || st[1].Addons != 1 {
		t.Fatalf("the sources: %+v", st)
	}
	if _, ok := r.listing(s.id(), "garden"); !ok {
		t.Error("it offers nothing")
	}
	if _, err := r.m.LookSource(context.Background(), s.address); !errors.Is(err, ErrSourceHave) {
		t.Errorf("its address typed again: %v", err)
	}
	if r.m.RemoveSource(s.id()) == nil {
		t.Error("it was removed")
	}
	if r.m.TrustSource(context.Background(), Asked{Source: Source{ID: s.id(), Name: s.name, Address: s.address, Key: s.pub}}) == nil {
		t.Error("its key was set by hand")
	}
	for _, id := range []string{s.id(), OriginalSource} {
		if err := r.m.SwitchSource(id, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.m.SwitchSource(OriginalSource, true); err != nil {
		t.Fatal(err)
	}
	r.m = start()
	if st := r.m.Sources(); st[0].Off || !st[1].Off {
		t.Errorf("after a restart: %+v", st)
	}
	if _, ok := r.listing(s.id(), "garden"); ok {
		t.Error("switched off, it offers")
	}
}

// The source compiled in reads as one that is added does.
func TestTheEditionsSourceReads(t *testing.T) {
	address, _, _, err := parseAddress(editionSource.Address)
	if err != nil || address != editionSource.Address || !(description{editionSource.Name, editionSource.Key}).valid() {
		t.Errorf("%+v: %v", editionSource, err)
	}
}
