//go:build linux

package shaderguard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
)

// The file: JSON, owner-only, written whole through a temporary file that is flushed, then renamed over it,
// then the directory flushed (the reasoning is config's, store.go: what it has to survive is power cut, and a
// rename can reach the disk before the data behind it). It is bounded: the number of entries and the length of
// each field are, so that it cannot grow without end, and a bigger one is not read.
const (
	// FileName is the file's name in Options.Dir.
	FileName = "shaderguard.json"

	// MaxEntries is the most shaders it keeps; the oldest of those not in use go first, those that are not
	// banned before the banned.
	MaxEntries = 256
	// MaxFileBytes is the biggest file that is read: MaxEntries of the longest entries are 110 KiB.
	MaxFileBytes = 256 << 10

	formatName    = "techo5-shaderguard"
	formatVersion = 1

	maxAddon, maxGPU, maxVersion = 64, 128, 64
)

type fileEntry struct {
	Addon   string `json:"addon"`
	Source  string `json:"source"`
	GPU     string `json:"gpu"`
	Version string `json:"version"`
	State   State  `json:"state"`
	Reason  Reason `json:"reason,omitempty"`
	Fails   int    `json:"fails,omitempty"`
	At      int64  `json:"at,omitempty"`
}

type fileDoc struct {
	Format  string      `json:"format"`
	V       int         `json:"v"`
	Entries []fileEntry `json:"entries"`
}

// SourceHash is the hash of a source that Key.Source is: SHA-256, in hex.
func SourceHash(src string) string {
	h := sha256.Sum256([]byte(src))
	return hex.EncodeToString(h[:])
}

func (k Key) valid() bool {
	if k.Addon == "" || len(k.Addon) > maxAddon || k.GPU == "" || len(k.GPU) > maxGPU || k.Version == "" || len(k.Version) > maxVersion {
		return false
	}
	if len(k.Source) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(k.Source)
	return err == nil
}

func validState(s State, r Reason) bool {
	switch s {
	case Trying, OK:
		return r == ""
	case Banned:
		return r.Permanent()
	}
	return false
}

// load reads the file into g.items (before g is shared). Whatever is wrong with it, the guard starts over
// from what it could take, and says so in g.loadNote: a file that was never written, nothing; one that is
// unreadable, too big, not ours, from a newer format or not JSON, nothing taken; an entry that is not right,
// that one dropped.
//
// A shader whose marker is still there was started and did not finish: that is one more failed attempt, and the
// second in a row is a ban. It is counted here in memory only, and written with the next marker, so that
// starting twice with the shader unused does not count twice.
func (g *Guard) load() {
	path := filepath.Join(g.dir, FileName)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		g.loadNote = "unreadable: " + err.Error()
		slog.Warn("shaderguard: the file cannot be read, starting over", "err", err)
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	switch {
	case err != nil:
		g.loadNote = "unreadable: " + err.Error()
	case len(b) > MaxFileBytes:
		g.loadNote = "too big"
	default:
		var doc fileDoc
		if err := json.Unmarshal(b, &doc); err != nil {
			g.loadNote = "not readable: " + err.Error()
		} else if doc.Format != formatName || doc.V != formatVersion {
			g.loadNote = fmt.Sprintf("not ours or not this version (%q, %d)", doc.Format, doc.V)
		} else {
			g.take(doc.Entries)
			return
		}
	}
	slog.Warn("shaderguard: the file is not usable, starting over", "why", g.loadNote)
}

func (g *Guard) take(entries []fileEntry) {
	dropped := 0
	for _, e := range entries {
		k := Key{Addon: e.Addon, Source: e.Source, GPU: e.GPU, Version: e.Version}
		if !k.valid() || !validState(e.State, e.Reason) || e.Fails < 0 || e.Fails > StrikesToBan || len(g.items) >= MaxEntries {
			dropped++
			continue
		}
		it := &item{state: e.State, reason: e.Reason, fails: e.Fails, at: e.At}
		if it.state == Trying {
			if it.fails++; it.fails >= StrikesToBan {
				it.state, it.reason = Banned, Unfinished
				slog.Warn("shaderguard: shader banned, two starts in a row did not finish", "key", k)
			}
		}
		g.items[k] = it
	}
	if dropped > 0 {
		g.loadNote = fmt.Sprintf("%d entries dropped", dropped)
		slog.Warn("shaderguard: entries of the file were not right, dropped", "n", dropped)
	}
}

// save writes the file from the items that have a state (mu held, or g not yet shared). A failure is kept in
// g.storeErr until a write goes well.
func (g *Guard) save() error {
	g.evict()
	doc := fileDoc{Format: formatName, V: formatVersion, Entries: []fileEntry{}}
	for k, it := range g.items {
		if it.state == "" {
			continue
		}
		doc.Entries = append(doc.Entries, fileEntry{Addon: k.Addon, Source: k.Source, GPU: k.GPU, Version: k.Version,
			State: it.state, Reason: it.reason, Fails: it.fails, At: it.at})
	}
	sort.Slice(doc.Entries, func(i, j int) bool {
		a, b := doc.Entries[i], doc.Entries[j]
		return a.Addon+a.Source+a.GPU+a.Version < b.Addon+b.Source+b.GPU+b.Version
	})
	b, err := json.Marshal(doc)
	if err == nil && len(b) > MaxFileBytes {
		err = fmt.Errorf("shaderguard: the file would be %d bytes", len(b))
	}
	if err == nil {
		err = g.write(filepath.Join(g.dir, FileName), append(b, '\n'))
	}
	g.storeErr = err
	return err
}

// evict keeps the entries to MaxEntries: first those that are not in use and not banned, oldest first, then
// the banned ones, oldest first. An entry that is in use stays.
func (g *Guard) evict() {
	n := 0
	for _, it := range g.items {
		if it.state != "" {
			n++
		}
	}
	if n <= MaxEntries {
		return
	}
	type cand struct {
		k  Key
		it *item
	}
	var cs []cand
	for k, it := range g.items {
		if it.state != "" && !it.active && !it.marked {
			cs = append(cs, cand{k, it})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		a, b := cs[i].it, cs[j].it
		if (a.state == Banned) != (b.state == Banned) {
			return b.state == Banned
		}
		if a.at != b.at {
			return a.at < b.at
		}
		return cs[i].k.String() < cs[j].k.String()
	})
	for _, c := range cs {
		if n <= MaxEntries {
			break
		}
		delete(g.items, c.k)
		n--
	}
}

// writeAtomic replaces the file at path with data, which is on the disk (and the directory entry too) when it
// returns nil. Owner-only, and the directory too if it had to be made.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// One left from an older build, or made by another, keeps the mode it was made with.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
