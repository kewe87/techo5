//go:build linux

package rescue

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Guard is the one place in this package that writes. It knows what may be written and refuses the rest:
//
//   - in misc, the bootloader's message (the first 32 bytes) and the two counters' blocks;
//   - TECHO5's boot image partition;
//   - below the store's directory;
//   - the file with the networks on userdata;
//   - what does not outlast a restart: the run directory, the ring, the Wi-Fi driver's switch, the nodes of
//     input devices.
//
// The rescue system's own partition is on no list, and a node that leads to it under another name is refused
// (device). A test holds the rest of the package to this (TestOnlyTheGuardWrites).
type Guard struct {
	p Paths

	// fault stands in for a power cut in tests: it is asked before every write, and with an error the write
	// stops after the bytes it returns.
	fault func(op string, size int) (int, error)

	// afterWrite stands in for a worn partition in tests: it runs once a write is on it, before the write is
	// read back.
	afterWrite func(op string)
}

// NewGuard is the guard for p.
func NewGuard(p Paths) *Guard { return &Guard{p: p} }

// ErrNotAllowed is a write to a place this program has no business in.
var ErrNotAllowed = errors.New("rescue: writing there is not allowed")

// ErrNoStore is a device whose store is not mounted, or is none.
var ErrNoStore = errors.New("rescue: the store is not available")

// ErrReadBack is a partition that does not hold what was just written to it.
var ErrReadBack = errors.New("rescue: what was written does not read back")

// span is a stretch of a partition that may be written.
type span struct{ off, size int64 }

// spans are the stretches of dev that may be written, given its size; none for any other device.
func (g *Guard) spans(dev string, size int64) []span {
	switch dev {
	case g.p.Misc:
		return []span{{0, messageSize}, {triesBlock * blockSize, blockSize}, {returnBlock * blockSize, blockSize}}
	case g.p.Recovery:
		return []span{{0, size}}
	}
	return nil
}

func allowed(in []span, off, n int64) bool {
	for _, s := range in {
		if off >= s.off && n >= 0 && off+n <= s.off+s.size {
			return true
		}
	}
	return false
}

// step does one write, unless a test cuts the power before or during it.
func (g *Guard) step(op string, b []byte, write func([]byte) error) error {
	if g.fault != nil {
		if n, err := g.fault(op, len(b)); err != nil {
			if n > 0 {
				_ = write(b[:n])
			}
			return err
		}
	}
	err := write(b)
	if g.afterWrite != nil {
		g.afterWrite(op)
	}
	return err
}

var partNumber = regexp.MustCompile(`^mmcblk\d+p(\d+)$`)

// device opens a partition for writing. The node has to be the partition its name says, and not the rescue
// system's own: nodes here are made by hand, from numbers.
func (g *Guard) device(dev string) (*os.File, int64, error) {
	if g.spans(dev, 0) == nil {
		return nil, 0, fmt.Errorf("%w: %s", ErrNotAllowed, dev)
	}
	st, err := os.Stat(dev)
	if err != nil {
		return nil, 0, err
	}
	if own, err := os.Stat(g.p.Rescue); err == nil {
		a, b := own.Sys().(*syscall.Stat_t), st.Sys().(*syscall.Stat_t)
		if os.SameFile(own, st) || st.Mode()&os.ModeDevice != 0 && a.Rdev == b.Rdev {
			return nil, 0, fmt.Errorf("%w: %s is the rescue system's own partition", ErrNotAllowed, dev)
		}
	}
	if m := partNumber.FindStringSubmatch(filepath.Base(dev)); m != nil && st.Mode()&os.ModeDevice != 0 {
		rdev := uint64(st.Sys().(*syscall.Stat_t).Rdev)
		if unix.Major(rdev) == 179 && strconv.FormatUint(uint64(unix.Minor(rdev)), 10) != m[1] {
			return nil, 0, fmt.Errorf("%w: %s is partition %d", ErrNotAllowed, dev, unix.Minor(rdev))
		}
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return nil, 0, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, size, nil
}

// writeAt writes b at off of dev, once that is a stretch that may be written, and reads it back.
func (g *Guard) writeAt(op, dev string, off int64, b []byte) error {
	f, size, err := g.device(dev)
	if err != nil {
		return err
	}
	defer f.Close()
	if !allowed(g.spans(dev, size), off, int64(len(b))) {
		return fmt.Errorf("%w: %d bytes at %d of %s", ErrNotAllowed, len(b), off, dev)
	}
	err = g.step(op, b, func(b []byte) error {
		if _, err := f.WriteAt(b, off); err != nil {
			return err
		}
		return f.Sync()
	})
	if err != nil {
		return err
	}
	dropCache(f)
	back := make([]byte, len(b))
	if _, err := f.ReadAt(back, off); err != nil {
		return err
	}
	if string(back) != string(b) {
		return fmt.Errorf("%w (%s)", ErrReadBack, op)
	}
	return nil
}

// dropCache makes the next read of f come from the flash rather than from what was just written to memory.
func dropCache(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	if st, err := f.Stat(); err == nil && st.Mode()&os.ModeDevice != 0 {
		_ = unix.IoctlSetInt(int(f.Fd()), unix.BLKFLSBUF, 0)
	}
}

// writeChunk is how much of a boot image is written at a time.
const writeChunk = 1 << 20

// writeRecovery writes size bytes of from to the start of TECHO5's boot partition and reads them back: sum is
// their sha256.
func (g *Guard) writeRecovery(from io.ReaderAt, size int64, sum string) error {
	f, room, err := g.device(g.p.Recovery)
	if err != nil {
		return err
	}
	defer f.Close()
	if !allowed(g.spans(g.p.Recovery, room), 0, size) {
		return fmt.Errorf("%w: %d bytes do not fit the %d of the boot partition", ErrNotAllowed, size, room)
	}
	buf := make([]byte, writeChunk)
	for off := int64(0); off < size; {
		n := min(int64(len(buf)), size-off)
		if _, err := from.ReadAt(buf[:n], off); err != nil && !(errors.Is(err, io.EOF) && off+n == size) {
			return fmt.Errorf("rescue: reading the image: %w", err)
		}
		if err := g.step("boot image", buf[:n], func(b []byte) error {
			_, err := f.WriteAt(b, off)
			return err
		}); err != nil {
			return err
		}
		off += n
	}
	if err := f.Sync(); err != nil {
		return err
	}
	dropCache(f)
	got, err := sumOf(f, size)
	if err != nil {
		return err
	}
	if got != sum {
		return fmt.Errorf("%w (the boot image: sha256 %s, want %s)", ErrReadBack, got, sum)
	}
	return nil
}

// --- The store.

// store opens the store's directory: nothing done through it can leave it, whatever a name or a link says.
func (g *Guard) store() (*os.Root, error) {
	if !exists(filepath.Join(g.p.Store, storeMarker)) {
		return nil, ErrNoStore
	}
	return os.OpenRoot(g.p.Store)
}

// Put replaces a small file in the store whole: written beside it, synced, renamed over it.
func (g *Guard) Put(name string, b []byte, mode os.FileMode) error {
	r, err := g.store()
	if err != nil {
		return err
	}
	defer r.Close()
	return g.replace(r, name, b, mode, time.Time{})
}

// replace is Put in any directory the guard has opened. at, when set, is the file's time.
func (g *Guard) replace(r *os.Root, name string, b []byte, mode os.FileMode, at time.Time) error {
	tmp := name + ".tmp"
	if err := g.step("write "+name, b, func(b []byte) error {
		_ = r.Remove(tmp) // one left with other rights, or a link
		f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return errors.Join(err, f.Sync(), f.Close())
	}); err != nil {
		return err
	}
	if !at.IsZero() {
		if err := r.Chtimes(tmp, at, at); err != nil {
			return err
		}
	}
	return g.step("rename "+name, nil, func([]byte) error {
		if err := r.Rename(tmp, name); err != nil {
			return err
		}
		return syncDir(r, path.Dir(name))
	})
}

// Remove takes a file or a tree out of the store. One that is not there is not an error.
func (g *Guard) Remove(name string) error {
	r, err := g.store()
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return g.step("remove "+name, nil, func([]byte) error {
		if err := r.RemoveAll(name); err != nil {
			return err
		}
		return syncDir(r, path.Dir(name))
	})
}

// NewTree makes an empty directory in the store and opens it. What is unpacked through it stays in it.
func (g *Guard) NewTree(name string) (*os.Root, error) {
	r, err := g.store()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := g.step("make "+name, nil, func([]byte) error {
		if err := r.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		return r.Mkdir(name, 0o755)
	}); err != nil {
		return nil, err
	}
	return r.OpenRoot(name)
}

// Rename moves a file of the store to another name in it, over what is there.
func (g *Guard) Rename(from, to string) error {
	r, err := g.store()
	if err != nil {
		return err
	}
	defer r.Close()
	return g.step("rename "+to, nil, func([]byte) error {
		if err := r.Rename(from, to); err != nil {
			return err
		}
		return syncDir(r, path.Dir(to))
	})
}

// LockStore takes the lock every writer of the store takes (slotctl, the daemon's updater), and refuses
// while the store is being moved to another kernel's layout.
func (g *Guard) LockStore() (func(), error) {
	r, err := g.store()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	for _, gate := range []string{"migrating-618", "slot-volumes-618"} {
		if _, err := r.Lstat(gate); err == nil {
			return nil, fmt.Errorf("rescue: the store has %s; its slots are not trees this program can write", gate)
		}
	}
	f, err := r.OpenFile(".update.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("rescue: another program is writing to the store")
	}
	return func() { f.Close() }, nil
}

// --- Files large enough to be collected a piece at a time: an upload, a copy of the boot partition.

// staged is a file being collected: in the store, or in memory once the store does not take it, whatever is
// wrong with it, as long as what is collected is no larger than a boot image. A device whose store is full or
// read-only is one that needs its boot image repaired.
type staged struct {
	g      *Guard
	f      *os.File
	name   string // below the store, or below the run directory
	stored bool   // in the store
	memory bool   // it may go to memory
	n      int64
	since  int64 // written since the room was last looked at, or -1
}

// Stage opens an empty file to collect something in. memory is whether it may be one in memory when the store
// does not take it.
func (g *Guard) Stage(name string, memory bool) (*staged, error) {
	s := &staged{g: g, name: name, stored: true, memory: memory, since: -1}
	r, err := g.store()
	if err == nil {
		err = g.step("stage "+name, nil, func([]byte) error { return s.open(r) })
		r.Close()
	}
	if err != nil && memory {
		err = s.toMemory(err)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// stageInMemory is Stage past the store, because of why.
func (g *Guard) stageInMemory(name string, why error) (*staged, error) {
	s := &staged{g: g, name: name, since: -1}
	if err := s.toMemory(why); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *staged) open(r *os.Root) error {
	if err := r.MkdirAll(path.Dir(s.name), 0o700); err != nil {
		return err
	}
	if err := r.RemoveAll(s.name); err != nil {
		return err
	}
	f, err := r.OpenFile(s.name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		s.f = f
	}
	return err
}

// Path is for reading the file back.
func (s *staged) Path() string {
	if s.stored {
		return filepath.Join(s.g.p.Store, s.name)
	}
	return filepath.Join(s.g.p.Run, s.name)
}

// toMemory goes on in memory with what was collected so far, because of why.
func (s *staged) toMemory(why error) error {
	if !errors.Is(why, ErrNoStore) {
		slog.Warn("rescue: the store does not take a file; it is kept in memory", "file", s.name, "err", why)
	}
	r, err := s.g.run()
	if err != nil {
		return errors.Join(why, err)
	}
	defer r.Close()
	was, old := s.f, s.Path()
	if err := s.open(r); err != nil {
		return errors.Join(why, err)
	}
	s.stored, s.since = false, -1
	if was == nil {
		return nil
	}
	defer func() {
		was.Close()
		s.g.Unstage(old)
	}()
	if n, err := io.Copy(s.f, io.NewSectionReader(was, 0, s.n)); err != nil || n != s.n {
		return errors.Join(why, err)
	}
	return nil
}

func (s *staged) Write(p []byte) (int, error) {
	err := s.put(p)
	if err != nil && s.stored && s.memory && s.n+int64(len(p)) <= maxImage {
		if err = s.toMemory(err); err == nil {
			err = s.put(p)
		}
	}
	if err != nil {
		return 0, err
	}
	s.n += int64(len(p))
	return len(p), nil
}

// put writes one piece, and stops before the filesystem is full.
func (s *staged) put(p []byte) error {
	op := "collect"
	if !s.stored {
		op = "collect in memory"
	}
	return s.g.step(op, p, func(p []byte) error {
		if s.since < 0 || s.since+int64(len(p)) > 4<<20 {
			if freeAt(filepath.Dir(s.Path())) < slotMargin+int64(len(p)) {
				return errRoom
			}
			s.since = 0
		}
		s.since += int64(len(p))
		_, err := s.f.WriteAt(p, s.n)
		return err
	})
}

// Close ends the collecting. The file is on the flash then, or in memory.
func (s *staged) Close() error {
	err := s.f.Sync()
	if err != nil && s.stored && s.memory && s.n <= maxImage {
		err = s.toMemory(err)
	}
	dropCache(s.f)
	return errors.Join(err, s.f.Close())
}

// Handover is the path of a file in the store for a writer that is not this package's (the updater's
// download), once it is one: a name that leads out of the store is refused.
func (g *Guard) Handover(name string) (string, error) {
	r, err := g.store()
	if err != nil {
		return "", err
	}
	defer r.Close()
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("%w: %s", ErrNotAllowed, name)
	}
	dir := path.Dir(name)
	if err := r.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(g.p.Store, dir))
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(g.p.Store)
	if err != nil {
		return "", err
	}
	if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s", ErrNotAllowed, name)
	}
	return filepath.Join(real, path.Base(name)), nil
}

// HandoverSmall is Handover for a file no larger than a boot image, which may lie in memory when the store has
// no room for size bytes or takes no files at all.
func (g *Guard) HandoverSmall(name string, size int64) (string, error) {
	if freeAt(g.p.Store) >= size+slotMargin {
		s, err := g.Stage(name, true) // whether a file can be written there shows only by writing one
		if err != nil {
			return "", err
		}
		defer g.Unstage(s.Path())
		return s.Path(), s.Close()
	}
	why := errRoom
	if !g.stored() {
		why = ErrNoStore
	}
	s, err := g.stageInMemory(name, why)
	if err != nil {
		return "", err
	}
	defer g.Unstage(s.Path())
	return s.Path(), s.Close()
}

// Unstage removes a file Stage or Handover named, by its path.
func (g *Guard) Unstage(file string) {
	for _, dir := range []string{g.p.Store, g.p.Run} {
		name, err := filepath.Rel(dir, file)
		if err != nil || !filepath.IsLocal(name) {
			continue
		}
		if r, err := os.OpenRoot(dir); err == nil {
			_ = r.Remove(name)
			r.Close()
		}
	}
}

// --- Userdata: the networks, and nothing else.

// PutWifi replaces the networks TECHO5 joins. at is the file's time: techo5-net takes the newer of two files,
// and this system's clock may be in 1970.
func (g *Guard) PutWifi(b []byte, at time.Time) error {
	dir, name := path.Split(dataWifi)
	r, err := os.OpenRoot(filepath.Join(g.p.Data, dir))
	if err != nil {
		return err
	}
	defer r.Close()
	return g.replace(r, name, b, 0o600, at)
}

// --- What a restart forgets.

func (g *Guard) run() (*os.Root, error) {
	if err := os.MkdirAll(g.p.Run, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(g.p.Run)
}

// PutRun writes a file in the run directory, and RunDir makes a directory there. Both are root's alone.
func (g *Guard) PutRun(name string, b []byte, mode os.FileMode) (string, error) {
	r, err := g.run()
	if err != nil {
		return "", err
	}
	defer r.Close()
	_ = r.Remove(name)
	f, err := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	return filepath.Join(g.p.Run, name), errors.Join(err, f.Close())
}

func (g *Guard) RunDir(name string) (string, error) {
	r, err := g.run()
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err := r.MkdirAll(name, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(g.p.Run, name), nil
}

// PutRing writes one of the ring driver's attributes.
func (g *Guard) PutRing(attr, v string) error {
	switch attr {
	case "frame", "boot_animation", "led_current":
		return overwrite(filepath.Join(g.p.Ring, attr), v)
	}
	return fmt.Errorf("%w: %s", ErrNotAllowed, attr)
}

var eventNode = regexp.MustCompile(`^event\d+$`)

// inputMajor is the input layer's device number.
const inputMajor = 13

// InputNode makes the node of an input device where there is none: a character device of the input layer's,
// and nothing else.
func (g *Guard) InputNode(name string, major, minor uint32) error {
	if !eventNode.MatchString(name) || major != inputMajor {
		return fmt.Errorf("%w: %s as %d:%d", ErrNotAllowed, name, major, minor)
	}
	node := filepath.Join(g.p.Input, name)
	if exists(node) {
		return nil
	}
	if err := os.MkdirAll(g.p.Input, 0o755); err != nil {
		return err
	}
	return unix.Mknod(node, unix.S_IFCHR|0o600, int(unix.Mkdev(major, minor)))
}

// WakeAP tells the MT8163's Wi-Fi driver to offer an access point interface beside the station's.
func (g *Guard) WakeAP() error { return overwrite(g.p.WmtWifi, "S\n") }

// overwrite writes to a file that is there already: an attribute or a device's node.
func overwrite(file, v string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(v)
	return errors.Join(err, f.Close())
}

// syncDir puts a directory's own changes, a rename or a removal, on the flash.
func syncDir(r *os.Root, dir string) error {
	d, err := r.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}
