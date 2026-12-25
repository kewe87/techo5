package addons

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// Add-ons come from sources: catalogs, each signed by whoever keeps it. The original project's is
// compiled in, and this edition's own (editionSource); the owner can add others, on the device or on its setup page, by trusting a source's key
// once. A key speaks for its own source's catalog and nothing else: not for another source, and never
// for the firmware. What an add-on from a source may do is agreed to add-on by add-on, as ever.
//
// A source is a folder on the web with three files in it: source.json (its name and its key),
// catalog-v2.json (the catalog, format 2) and catalog-v2.json.sig. For a GitHub repository that folder
// is its default branch.

// OriginalSource is the id of the original project's catalog. An add-on whose record names no source
// is from it: it was installed before there were others.
const OriginalSource = "original"

// editionSource is this edition's own add-ons, compiled in beside the original's: its own catalog under its
// own key, which is not the key of the firmware. The owner can switch it off.
var editionSource = builtIn("kewe87 add-ons", "kewe87.github.io/techo5-addons", "ksxXiNw+VAqLl4xMXBfVEQ1ELMcU9HpLoeJhqvPQEYM=")

func builtIn(name, address, key string) Source {
	return Source{ID: sourceID(address), Name: name, Address: address, Key: key, BuiltIn: true}
}

// maxSources is how many sources a device has at most, those compiled in included.
const maxSources = 8

// maxDescription is a bound on source.json.
const maxDescription = 4 << 10

// Source is one add-on source.
type Source struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Address is where it is, as it is shown and typed: no scheme, "github.com/owner/repo". A name is
	// whatever its keeper calls it, so the address is shown wherever the name is.
	Address string `json:"address"`
	// Key is the public key its catalog is signed with; the original's is the update package's.
	Key string `json:"key,omitempty"`
	// AddedAt is when the owner trusted it.
	AddedAt time.Time `json:"added_at,omitzero"`

	BuiltIn bool `json:"-"`
	Off     bool `json:"-"` // a built-in one the owner switched off
}

// Fingerprint is the source's key as it is shown and carried in a link: the first half of its SHA-256,
// in hex, or "" for the key compiled in.
func (s Source) Fingerprint() string {
	raw, err := base64.StdEncoding.DecodeString(s.Key)
	if err != nil || len(raw) == 0 {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// source is a source with its catalog.
type source struct {
	Source
	cat *catalogStore
}

// sourcesFile is sources.json: the sources the owner added, and the built-in ones switched off.
type sourcesFile struct {
	Added []Source `json:"added"`
	Off   []string `json:"off,omitempty"`
}

// Errors of adding a source, for the device's and the setup page's words for them.
var (
	ErrSourceAddress = errors.New("addons: that is not the address of an add-on source")
	ErrNoSource      = errors.New("addons: there is no add-on source at that address")
	ErrSourceInvalid = errors.New("addons: the add-on source there does not read")
	ErrSourceKey     = errors.New("addons: the source's key is not the one in the link")
	ErrSourceSigned  = errors.New("addons: the source's catalog is not signed by the source's key")
	ErrSourcesFull   = errors.New("addons: there are as many add-on sources as a device keeps; remove one first")
	ErrSourceHave    = errors.New("addons: that add-on source is there already")
	ErrSourceOffline = errors.New("addons: the add-on source could not be reached")
)

// SourceErrorKey is the key (lib/locale) of what the device says about an error of adding a source, and
// "" for one it has no words for.
func SourceErrorKey(err error) string {
	for _, e := range []struct {
		err error
		key string
	}{
		{ErrSourceAddress, "addonsrc_err_address"}, {ErrNoSource, "addonsrc_err_none"}, {ErrSourceInvalid, "addonsrc_err_invalid"},
		{ErrSourceKey, "addonsrc_err_key"}, {ErrSourceSigned, "addonsrc_err_signed"}, {ErrSourcesFull, "addonsrc_err_full"},
		{ErrSourceHave, "addonsrc_err_have"}, {ErrSourceOffline, "addonsrc_err_offline"},
	} {
		if errors.Is(err, e.err) {
			return e.key
		}
	}
	return ""
}

// SourceLink is the link, for a QR code, that adds the source with its key checked.
func SourceLink(s Source) string {
	return "https://" + s.Address + "#" + catalog.SourceLinkKey + s.Fingerprint()
}

// parseAddress reads what was typed or scanned: the source's address in the one form it is kept in,
// the folder its files are in, and the fingerprint the link carries, if it does.
func parseAddress(text string) (address, base, print string, err error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 500 || strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' || r > '~' }) {
		// Plain ASCII: a host in look-alike letters has to be given as the xn-- name it really is.
		return "", "", "", ErrSourceAddress
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Opaque != "" ||
		!strings.Contains(u.Hostname(), ".") || strings.ContainsAny(u.EscapedPath(), `\%`) {
		return "", "", "", ErrSourceAddress
	}
	if f, ok := strings.CutPrefix(u.Fragment, catalog.SourceLinkKey); ok {
		print = strings.ToLower(f)
		if b, err := hex.DecodeString(print); err != nil || len(b) != 16 {
			return "", "", "", ErrSourceAddress
		}
	}
	host := strings.ToLower(u.Host)
	dir := strings.Trim(path.Clean("/"+strings.TrimSuffix(u.Path, "source.json")), "/")
	if host == "www.github.com" {
		host = "github.com"
	}
	if host == "github.com" {
		// The repository, whichever of its pages was copied. GitHub does not tell its case apart.
		part := strings.Split(strings.ToLower(dir), "/")
		if len(part) < 2 {
			return "", "", "", ErrSourceAddress
		}
		dir = part[0] + "/" + strings.TrimSuffix(part[1], ".git")
		return host + "/" + dir, "https://raw.githubusercontent.com/" + dir + "/HEAD/", print, nil
	}
	address = host
	if dir != "" {
		address += "/" + dir
	}
	return address, "https://" + address + "/", print, nil
}

// sourceID is an added source's id: it names its folder, and an installed add-on's record.
func sourceID(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:8])
}

// description is source.json.
type description struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (d description) valid() bool {
	if !catalog.ValidSourceName(d.Name) {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(d.Key)
	return err == nil && len(raw) == ed25519.PublicKeySize && base64.StdEncoding.EncodeToString(raw) == d.Key
}

// Asked is a source found at an address, with nothing of it believed yet: what the owner is asked
// whether to trust.
type Asked struct {
	Source
	// Checked is a link that named the key, which is the one the source has.
	Checked bool
	// KeyChanged is a source that is there already, with another key than it has now.
	KeyChanged bool
	// Addons is how many its catalog lists.
	Addons int
}

// fetchPublic is the update package's; a variable for the tests.
var fetchPublic = update.FetchPublic

// LookSource reads the source at an address typed or scanned. Nothing is kept: TrustSource does that,
// once the owner has said yes.
func (m *Manager) LookSource(ctx context.Context, text string) (Asked, error) {
	address, base, print, err := parseAddress(text)
	if err != nil {
		return Asked{}, err
	}
	b, err := fetchPublic(ctx, base+"source.json", maxDescription)
	if err != nil {
		return Asked{}, lookErr(err)
	}
	var d description
	if err := json.Unmarshal(b, &d); err != nil || !d.valid() {
		return Asked{}, ErrSourceInvalid
	}
	a := Asked{Source: Source{ID: sourceID(address), Name: d.Name, Address: address, Key: d.Key}, Checked: print != ""}
	if a.Checked && a.Fingerprint() != print {
		return Asked{}, ErrSourceKey
	}
	body, _, err := fetchSignedBy(ctx, base+"catalog-v2.json", d.Key, maxCatalog)
	if err != nil {
		return Asked{}, lookErr(err)
	}
	c, err := catalog.Parse(body)
	if err != nil || c.Format != catalog.Format {
		return Asked{}, ErrSourceInvalid
	}
	a.Addons = listed(c)
	all := m.allSources()
	if i := slices.IndexFunc(all, func(s *source) bool { return s.ID == a.ID }); i >= 0 {
		if all[i].Key == a.Key || all[i].BuiltIn {
			return a, ErrSourceHave
		}
		a.KeyChanged = true
	} else if len(all) >= maxSources {
		return Asked{}, ErrSourcesFull
	}
	return a, nil
}

// lookErr is why a file of a source was not fetched, as LookSource says it.
func lookErr(err error) error {
	switch {
	case errors.Is(err, update.ErrNotFound):
		return ErrNoSource
	case errors.Is(err, update.ErrOtherKey):
		return ErrSourceSigned
	case errors.Is(err, update.ErrClock):
		return err
	}
	return fmt.Errorf("%w: %v", ErrSourceOffline, err)
}

// listed is how many add-ons a catalog lists.
func listed(c catalog.Catalog) int {
	n := 0
	for _, a := range c.Addons {
		if a.Withdrawn == "" {
			n++
		}
	}
	return n
}

// TrustSource adds a source the owner was asked about and said yes to, or takes its new key, and
// fetches its catalog. Only the device's screen and its setup page call it.
func (m *Manager) TrustSource(ctx context.Context, a Asked) error {
	m.srcOp.Lock()
	defer m.srcOp.Unlock()
	s := a.Source
	if m.comesWith(s.ID) {
		return errors.New("addons: the key of a source " + layout.Product + " came with is not changed here; only an update brings another")
	}
	s.AddedAt, s.BuiltIn, s.Off = m.clock.Now(), false, false
	m.mu.Lock()
	added := slices.Clone(m.added)
	m.mu.Unlock()
	i := slices.IndexFunc(added, func(x *source) bool { return x.ID == s.ID })
	newKey := i >= 0
	switch {
	case i < 0 && len(m.allSources()) >= maxSources:
		return ErrSourcesFull
	case i >= 0 && added[i].Key == s.Key:
		return nil
	case i >= 0:
		// A catalog believed under another key, and its serial, say nothing about this one.
		added[i].cat.end()
	}
	if err := os.RemoveAll(m.sourceDir(s.ID)); err != nil {
		return err
	}
	n := m.newSource(s)
	if newKey {
		added[i] = n
	} else {
		added = append(added, n)
	}
	if err := m.setSources(added, m.switchedOff()); err != nil {
		return err
	}
	slog.Info("addons: a source was added", "name", s.Name, "address", s.Address, "key", s.Fingerprint(), "new_key", newKey)
	_, err := n.cat.refresh(ctx)
	m.changed(false)
	return err
}

// RemoveSource takes a source the owner added away. The add-ons installed from it stay and go on
// running, with no updates until it is added again.
func (m *Manager) RemoveSource(id string) error {
	m.srcOp.Lock()
	defer m.srcOp.Unlock()
	m.mu.Lock()
	added := slices.Clone(m.added)
	m.mu.Unlock()
	i := slices.IndexFunc(added, func(x *source) bool { return x.ID == id })
	if i < 0 {
		return errors.New("addons: that add-on source is not one that can be removed")
	}
	gone := added[i]
	if err := m.setSources(slices.Delete(added, i, i+1), m.switchedOff()); err != nil {
		return err
	}
	gone.cat.end()
	_ = os.RemoveAll(m.sourceDir(id))
	slog.Info("addons: a source was removed", "name", gone.Name, "address", gone.Address)
	m.changed(false)
	return nil
}

// SwitchSource switches a built-in source off or on again. Off, it offers nothing and is not fetched.
func (m *Manager) SwitchSource(id string, on bool) error {
	if !m.comesWith(id) {
		return errors.New("addons: only a source " + layout.Product + " came with is switched off; remove this one instead")
	}
	m.srcOp.Lock()
	defer m.srcOp.Unlock()
	m.mu.Lock()
	added := m.added
	m.mu.Unlock()
	off := slices.DeleteFunc(m.switchedOff(), func(x string) bool { return x == id })
	if !on {
		off = append(off, id)
	}
	if err := m.setSources(added, off); err != nil {
		return err
	}
	slog.Info("addons: a source was switched", "id", id, "on", on)
	m.changed(false)
	return nil
}

// comesWith is whether the id is a source compiled in.
func (m *Manager) comesWith(id string) bool {
	return id == OriginalSource || m.edition != nil && id == m.edition.ID
}

// switchedOff is the ids of the built-in sources switched off, a copy.
func (m *Manager) switchedOff() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.off)
}

// setSources writes the list of sources and then goes by it. srcOp is held.
func (m *Manager) setSources(added []*source, off []string) error {
	f := sourcesFile{Added: []Source{}, Off: off}
	for _, s := range added {
		f.Added = append(f.Added, s.Source)
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.sourcesPath()), 0o755); err != nil {
		return err
	}
	if err := writeWhole(m.sourcesPath(), append(b, '\n'), 0o644); err != nil {
		return err
	}
	m.mu.Lock()
	m.added, m.off = added, off
	m.mu.Unlock()
	return nil
}

func (m *Manager) sourcesPath() string        { return filepath.Join(m.root, ".sources", "sources.json") }
func (m *Manager) sourceDir(id string) string { return filepath.Join(m.root, ".sources", id) }

func (m *Manager) newSource(s Source) *source {
	_, base, _, _ := parseAddress(s.Address)
	return &source{Source: s, cat: &catalogStore{dir: m.sourceDir(s.ID), clock: m.clock, url: base + "catalog-v2.json", key: s.Key}}
}

// loadSources reads the sources added, and every source's kept catalog. An entry that does not read as
// one is left out, and said in the log.
func (m *Manager) loadSources() {
	m.cat.load()
	if m.edition != nil {
		m.edition.cat.load()
	}
	b, err := os.ReadFile(m.sourcesPath())
	if err != nil {
		return
	}
	var f sourcesFile
	if err := json.Unmarshal(b, &f); err != nil {
		slog.Warn("addons: the list of add-on sources does not read; only the built-in ones are there", "err", err)
		return
	}
	var added []*source
	for _, s := range f.Added {
		address, _, _, err := parseAddress(s.Address)
		if err != nil || address != s.Address || s.ID != sourceID(address) || !(description{s.Name, s.Key}).valid() ||
			len(added)+1 >= maxSources || slices.ContainsFunc(added, func(x *source) bool { return x.ID == s.ID }) {
			slog.Warn("addons: an add-on source in the list does not read; it is left out", "address", s.Address)
			continue
		}
		if m.comesWith(s.ID) {
			continue // added by its address before the firmware came with it
		}
		n := m.newSource(s)
		n.cat.load()
		added = append(added, n)
	}
	m.mu.Lock()
	m.added = added
	m.off = slices.DeleteFunc(f.Off, func(id string) bool { return !m.comesWith(id) })
	m.mu.Unlock()
}

// allSources is every source, the original's first, this edition's and then as they were added, those
// switched off too.
func (m *Manager) allSources() []*source {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := []*source{{Source: Source{ID: OriginalSource, Name: "TECHO5", Address: "github.com/HuskerMinion/techo5",
		BuiltIn: true, Off: slices.Contains(m.off, OriginalSource)}, cat: m.cat}}
	if m.edition != nil {
		own := &source{Source: m.edition.Source, cat: m.edition.cat}
		own.Off = slices.Contains(m.off, own.ID)
		all = append(all, own)
	}
	return append(all, m.added...)
}

// onSources is the sources that offer add-ons.
func (m *Manager) onSources() []*source {
	return slices.DeleteFunc(m.allSources(), func(s *source) bool { return s.Off })
}

// source is the source of an id, "" being the original's, and nil when it is not there or is off.
func (m *Manager) source(id string) *source {
	if id == "" {
		id = OriginalSource
	}
	for _, s := range m.onSources() {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// SourceState is a source as the setup page and the device show it.
type SourceState struct {
	Source
	Fetched time.Time // when its catalog was last fetched
	Problem string    // why the last fetch failed, if it did
	Have    bool      // whether there is a catalog
	Expires time.Time
	Addons  int // how many it lists
	// OtherKey is a source whose catalog is no longer signed by the key trusted: it offers nothing new
	// until it is added again, which asks about the new key.
	OtherKey bool
}

// Sources is every source and how it stands.
func (m *Manager) Sources() []SourceState {
	var out []SourceState
	for _, s := range m.allSources() {
		st := SourceState{Source: s.Source, OtherKey: s.cat.otherKey()}
		st.Fetched, st.Problem = s.cat.state()
		c, have := s.cat.get()
		st.Have, st.Expires, st.Addons = have, c.Expires, listed(c)
		out = append(out, st)
	}
	return out
}

// listedBySource is whether the catalog of any source this device believes, one switched off included,
// has an add-on with this id: an add-on of the owner's own may not take its place (ownAllowed).
func (m *Manager) listedBySource(id string) bool {
	for _, s := range m.allSources() {
		if cat, ok := s.cat.get(); ok {
			if _, found := cat.Find(id); found {
				return true
			}
		}
	}
	return false
}

// keptFrom is the source of what a removal kept of an add-on that is not installed, and whether it kept
// anything. What was kept before there were sources is the original's.
func (m *Manager) keptFrom(id string) (string, bool) {
	if _, err := os.Stat(filepath.Join(m.dir(id), "uid")); err != nil {
		return "", false
	}
	if b, err := os.ReadFile(filepath.Join(m.dir(id), "source")); err == nil {
		return strings.TrimSpace(string(b)), true
	}
	return OriginalSource, true
}

// dropForeign deletes what another source's add-on of the same id left behind when it was removed: its
// state and its settings can hold a login, which is none of this one's business. Its user id is not
// given out again either.
func (m *Manager) dropForeign(id, source string) error {
	from, kept := m.keptFrom(id)
	if !kept || from == source {
		return nil
	}
	slog.Info("addons: deleting what an add-on of the same name from another source left", "id", id, "from", from)
	if err := m.burnUID(id); err != nil {
		return err
	}
	return os.RemoveAll(m.dir(id))
}

// burnUID keeps the user id in an add-on's folder from being given out again once the folder is gone:
// files of its user's elsewhere on the storage must not find a new owner.
func (m *Manager) burnUID(id string) error {
	read := func(p string) uint64 {
		b, _ := os.ReadFile(p)
		n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
		return n
	}
	mark := filepath.Join(m.root, "next-uid")
	n := read(filepath.Join(m.dir(id), "uid"))
	if n < firstUID || n > lastUID || read(mark) > n {
		return nil
	}
	return writeWhole(mark, []byte(strconv.FormatUint(n+1, 10)+"\n"), 0o644)
}

// fetchFor is ctx for the files of a source's add-on: an added source's are fetched from the internet
// only, as its catalog is.
func fetchFor(ctx context.Context, source string) context.Context {
	if source == "" || source == OriginalSource {
		return ctx
	}
	return update.PublicOnly(ctx)
}
