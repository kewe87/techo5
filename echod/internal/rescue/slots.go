//go:build linux

package rescue

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The slots, in slotctl's format (techo5-dot, tools/linux/rootfs/usr/local/sbin/slotctl): slots/a and
// slots/b are root filesystems, slots/<x>.state says "good", "trial <tries left>" or "bad", and active names
// the one the next boot takes. slotctl itself may be out of reach here, since it is part of what is broken.

const slotTries = 2 // slotctl's TRIES

// slotFiles are what slotctl wants of a tree before it calls it a root filesystem of this device.
var slotFiles = []string{"sbin/init", "usr/local/bin/echod", "etc/techo5/boot.sh", "etc/inittab"}

// Slot is one of the two, as the page shows it.
type Slot struct {
	Name    string
	There   bool
	State   string // "good", "trial 2", "bad", "none"
	Release string
	Active  bool
}

// Slots reads both slots, or ErrNoStore.
func Slots(p Paths) ([]Slot, error) {
	if !exists(filepath.Join(p.Store, storeMarker)) {
		return nil, ErrNoStore
	}
	active := firstLine(filepath.Join(p.Store, "active"))
	var out []Slot
	for _, n := range []string{"a", "b"} {
		dir := filepath.Join(p.Store, "slots", n)
		s := Slot{Name: n, There: exists(dir), State: firstLine(dir + ".state"), Active: n == active}
		if s.State == "" {
			s.State = "none"
		}
		if s.There {
			s.Release = firstLine(filepath.Join(dir, "etc/techo5-release"))
		}
		out = append(out, s)
	}
	return out, nil
}

// firstLine is the first line of a small file, "" when there is none. Not through a link: what is read is
// shown on the page, and a tree's links lead out of it.
func firstLine(file string) string {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 200)
	n, _ := io.ReadFull(f, b)
	line, _, _ := strings.Cut(string(b[:n]), "\n")
	return strings.TrimSpace(line)
}

// spare is the slot a root filesystem is installed into: the active one's other, as slotctl has it, except
// that no slot runs here, so a good one is kept when the other is not.
func spare(slots []Slot) string {
	a, b := slots[0], slots[1]
	switch {
	case a.State == "good" && b.State != "good":
		return "b"
	case b.State == "good" && a.State != "good":
		return "a"
	case a.Active:
		return "b"
	}
	return "a"
}

// Switch makes slot the one the next boot takes, as slotctl switch does: one that is not good goes on trial.
func (g *Guard) Switch(slot string) error {
	unlock, err := g.LockStore()
	if err != nil {
		return err
	}
	defer unlock()
	slots, err := Slots(g.p)
	if err != nil {
		return err
	}
	for _, s := range slots {
		if s.Name != slot {
			continue
		}
		if !s.There {
			return fmt.Errorf("rescue: slot %s is empty", slot)
		}
		if s.State != "good" && !strings.HasPrefix(s.State, "trial") {
			if err := g.putState(slot, slotTries); err != nil {
				return err
			}
		}
		return g.Put("active", []byte(slot+"\n"), 0o644)
	}
	return fmt.Errorf("rescue: no slot %q", slot)
}

func (g *Guard) putState(slot string, tries int) error {
	return g.Put("slots/"+slot+".state", fmt.Appendf(nil, "trial %d\n", tries), 0o644)
}

// slotMargin is what has to stay free in the store beyond the tree.
const slotMargin = 8 << 20

// InstallRootfs unpacks the tarball in file, whose sha256 is sum, into the spare slot, puts that on trial and
// makes it the active one. It returns the slot. A power cut on the way leaves the slot without a state,
// which nothing boots.
func (g *Guard) InstallRootfs(ctx context.Context, file, sum string) (string, error) {
	unlock, err := g.LockStore()
	if err != nil {
		return "", err
	}
	defer unlock()
	if exists(filepath.Join(g.p.Store, "inplace.pending")) {
		return "", errors.New("rescue: an in-place update is staged and would replace this at the next boot")
	}
	slots, err := Slots(g.p)
	if err != nil {
		return "", err
	}
	slot := spare(slots)
	tree := "slots/" + slot

	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	need, err := unpackedSize(f)
	if err != nil {
		return "", err
	}
	need += need/10 + slotMargin
	if have := freeAt(g.p.Store) + treeSize(filepath.Join(g.p.Store, tree)); have < need {
		return "", fmt.Errorf("%w: slot %s has room for %d MB, the system needs %d MB", errRoom, slot, have>>20, need>>20)
	}

	// The daemon's note of what the old tree took on the store goes with it.
	for _, name := range []string{tree + ".flash", tree + ".state", tree} {
		if err := g.Remove(name); err != nil {
			return "", err
		}
	}
	err = g.fillSlot(ctx, tree, f, sum)
	if err != nil {
		return "", errors.Join(err, g.Remove(tree))
	}
	if err := g.putState(slot, slotTries); err != nil {
		return "", err
	}
	return slot, g.Put("active", []byte(slot+"\n"), 0o644)
}

func (g *Guard) fillSlot(ctx context.Context, tree string, f *os.File, sum string) error {
	root, err := g.NewTree(tree)
	if err != nil {
		return err
	}
	defer root.Close()
	// Hashed again as it is unpacked: what goes into the slot is what was checked, whatever the flash made
	// of it in between.
	h := sha256.New()
	from := io.TeeReader(&ctxReader{ctx, f}, h)
	if err := g.step("unpack", nil, func([]byte) error { return unpack(root, from) }); err != nil {
		return fmt.Errorf("rescue: unpacking: %w", err)
	}
	if _, err := io.Copy(io.Discard, from); err != nil {
		return err
	}
	if got := hexSum(h); got != sum {
		return fmt.Errorf("rescue: the system read back from the store with sha256 %s, not %s", got, sum)
	}
	for _, name := range slotFiles {
		if _, err := root.Lstat(name); err != nil {
			return fmt.Errorf("rescue: this is not a system for this device: %s is missing", name)
		}
	}
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return unix.Syncfs(int(d.Fd()))
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// unpack writes a gzipped tarball into root, an empty directory of its own.
//
// It takes what a release's tarball has (techo5-dot, mkrootfs.py): directories, files, links and hard links to
// a file before them, each name once. Device nodes, which the boot makes, are refused, and so is a name that
// is absolute or leads upwards. The links are made last, as busybox's tar does for slotctl, so while files
// are written there is no link in the tree for a name to pass through; and root does not let one out anyway.
func unpack(root *os.Root, from io.Reader) error {
	z, err := gzip.NewReader(from)
	if err != nil {
		return err
	}
	type link struct {
		h    *tar.Header
		name string
	}
	var links []link
	type stamp struct {
		name string
		mode fs.FileMode
		at   time.Time
	}
	var dirs []stamp
	kind := map[string]byte{".": tar.TypeDir}
	owner := os.Geteuid() == 0 // only root can give files away
	own := func(name string, h *tar.Header) error {
		if owner {
			return root.Lchown(name, h.Uid, h.Gid)
		}
		return nil
	}
	// parents makes the directories above name that the tarball did not name before it.
	var parents func(name string) error
	parents = func(name string) error {
		dir := path.Dir(name)
		switch k, there := kind[dir]; {
		case there && k == tar.TypeDir:
			return nil
		case there:
			return fmt.Errorf("%q is below %q, which is not a directory", name, dir)
		}
		if err := parents(dir); err != nil {
			return err
		}
		kind[dir] = tar.TypeDir
		return root.Mkdir(dir, 0o755)
	}

	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name, err := inTree(h.Name)
		if err != nil {
			return err
		}
		mode := h.FileInfo().Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if had, there := kind[name]; there && (h.Typeflag != tar.TypeDir || had != tar.TypeDir) {
			return fmt.Errorf("%q is in the tarball twice", name)
		}
		if err := parents(name); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if _, there := kind[name]; !there {
				if err := root.Mkdir(name, 0o700); err != nil {
					return err
				}
			}
			if err := own(name, h); err != nil {
				return err
			}
			dirs = append(dirs, stamp{name, mode, h.ModTime})
		case tar.TypeReg:
			w, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(w, t); err != nil {
				w.Close()
				return err
			}
			if err := w.Close(); err != nil {
				return err
			}
			// The mode after the owner: a change of owner takes setuid away.
			if err := errors.Join(own(name, h), root.Chmod(name, mode), root.Chtimes(name, h.ModTime, h.ModTime)); err != nil {
				return err
			}
		case tar.TypeLink:
			to, err := inTree(h.Linkname)
			if err != nil {
				return err
			}
			if kind[to] != tar.TypeReg {
				return fmt.Errorf("%q is a hard link to %q, which is not a file before it", name, to)
			}
			if err := root.Link(to, name); err != nil {
				return err
			}
			kind[name] = tar.TypeReg
			continue
		case tar.TypeSymlink:
			if h.Linkname == "" || strings.ContainsRune(h.Linkname, 0) {
				return fmt.Errorf("%q links to nothing", name)
			}
			links = append(links, link{h, name})
		default:
			return fmt.Errorf("%q is of a kind (%q) no release has", name, h.Typeflag)
		}
		kind[name] = h.Typeflag
	}
	for _, l := range links {
		if err := root.Symlink(l.h.Linkname, l.name); err != nil {
			return err
		}
		if err := own(l.name, l.h); err != nil {
			return err
		}
	}
	// Last, the deepest first: writing into a directory changes its time, and its mode may forbid it.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := errors.Join(root.Chmod(dirs[i].name, dirs[i].mode), root.Chtimes(dirs[i].name, dirs[i].at, dirs[i].at)); err != nil {
			return err
		}
	}
	return nil
}

// inTree is a tarball's name without its "./" and a directory's last slash. One that is absolute, has "..",
// or would have to be tidied in any other way is refused.
func inTree(name string) (string, error) {
	n := strings.TrimSuffix(name, "/")
	if n != "." {
		n = strings.TrimPrefix(n, "./")
	}
	if n == "" || path.Clean(n) != n || !filepath.IsLocal(n) || strings.ContainsAny(n, "\n\x00") {
		return "", fmt.Errorf("the name %q is not taken", name)
	}
	return n, nil
}

// unpackedSize is a gzip file's size unpacked, from its last four bytes, as slotctl reads it.
func unpackedSize(f *os.File) (int64, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	b := make([]byte, 4)
	if st.Size() < 18 {
		return 0, errors.New("rescue: the system is not a gzip file")
	}
	if _, err := f.ReadAt(b, st.Size()-4); err != nil {
		return 0, err
	}
	n := int64(binary.LittleEndian.Uint32(b))
	if n < st.Size()/2 { // more than one stream, or none
		return 0, errors.New("rescue: the system's size unpacked cannot be told")
	}
	return n, nil
}

// freeAt is the room left on the filesystem at dir.
func freeAt(dir string) int64 {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// treeSize is what emptying dir gives back: its files, less those with a name outside it (a slot built by a
// delta update shares files with the other).
func treeSize(dir string) int64 {
	type file struct {
		size        int64
		names, seen uint64
	}
	files := map[uint64]*file{}
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				f := files[st.Ino]
				if f == nil {
					f = &file{size: fi.Size(), names: uint64(st.Nlink)}
					files[st.Ino] = f
				}
				f.seen++
			}
		}
		return nil
	})
	var sum int64
	for _, f := range files {
		if f.seen >= f.names {
			sum += f.size
		}
	}
	return sum
}
