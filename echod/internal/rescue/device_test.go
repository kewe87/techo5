//go:build linux

package rescue

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// A device made of files: partitions of the real sizes, a store with two systems, userdata.

const partSize = 16 << 20

func put(t *testing.T, file string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// partition makes a file of size bytes that starts with b.
func partition(t *testing.T, file string, size int64, b []byte) {
	t.Helper()
	put(t, file, b)
	if err := os.Truncate(file, size); err != nil {
		t.Fatal(err)
	}
}

func device(t *testing.T) *Guard {
	t.Helper()
	p := DefaultPaths(t.TempDir())
	// misc is full of what must not be touched.
	misc := bytes.Repeat([]byte{0xA5}, 512<<10)
	copy(misc, make([]byte, messageSize))
	clear(misc[triesBlock*blockSize : (returnBlock+1)*blockSize])
	put(t, p.Misc, misc)
	partition(t, p.Recovery, partSize, testImage("radar", 1, 300<<10))
	partition(t, p.Rescue, partSize, namedImage(rescueName+"-1", "radar", 9, 100<<10))
	put(t, filepath.Join(p.Store, storeMarker), nil)
	for _, s := range []string{"a", "b"} {
		dir := filepath.Join(p.Store, "slots", s)
		for _, f := range slotFiles {
			put(t, filepath.Join(dir, f), []byte("old "+s+"\n"))
		}
		put(t, filepath.Join(dir, "etc/techo5-release"), []byte("techo5 v1.0.10 radar\n"))
		put(t, dir+".state", []byte("good\n"))
	}
	put(t, filepath.Join(p.Store, "active"), []byte("a\n"))
	put(t, filepath.Join(p.Data, "techo5-linux", "keep"), nil)
	return NewGuard(p)
}

func setMisc(t *testing.T, p Paths, returns int, message string) {
	t.Helper()
	f, err := os.OpenFile(p.Misc, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	msg := make([]byte, messageSize)
	copy(msg, message)
	block := make([]byte, blockSize)
	copy(block, fmt.Sprintf("%s %d\n", returnTag, returns))
	if _, err := f.WriteAt(msg, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(block, returnBlock*blockSize); err != nil {
		t.Fatal(err)
	}
}

func readMisc(t *testing.T, p Paths) Misc {
	t.Helper()
	m, err := ReadMisc(p.Misc)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// noise is n bytes that differ by seed.
func noise(seed, n int) []byte {
	out := make([]byte, 0, n+32)
	for i := 0; len(out) < n; i++ {
		s := sha256.Sum256(fmt.Appendf(nil, "%d %d", seed, i))
		out = append(out, s[:]...)
	}
	return out[:n]
}

// testTree is a flattened device tree whose root is compatible with an Echo of the given name.
func testTree(board string) []byte {
	be := binary.BigEndian
	strs := []byte("compatible\x00model\x00")
	var s []byte
	word := func(v uint32) { s = be.AppendUint32(s, v) }
	prop := func(name uint32, v string) {
		word(3)
		word(uint32(len(v)))
		word(name)
		s = append(s, v...)
		for len(s)%4 != 0 {
			s = append(s, 0)
		}
	}
	word(1)
	word(0)
	prop(11, "Test board\x00")
	prop(0, "amazon,"+board+"\x00vendor,soc\x00")
	word(1)
	s = append(s, "cpu\x00"...)
	word(2)
	word(2)
	word(9)
	const head = 56 // the header and an empty list of reserved memory
	h := make([]byte, head)
	be.PutUint32(h, treeMagic)
	for i, v := range []int{head + len(s) + len(strs), head, head + len(s), 40, 17, 16, 0, len(strs), len(s)} {
		be.PutUint32(h[4*i+4:], uint32(v))
	}
	return append(append(h, s...), strs...)
}

func testImage(board string, seed, kernel int) []byte {
	return namedImage("techo5", board, seed, kernel)
}

// namedImage is a boot image as mkimage.py lays one out, its kernel followed by two device trees.
func namedImage(name, board string, seed, kernel int) []byte {
	k := noise(seed, kernel)
	k = append(append(k, testTree(board)...), testTree(board)...)
	r := noise(seed+1000, 40000)
	const page = 2048
	h := make([]byte, page)
	copy(h, "ANDROID!")
	le := binary.LittleEndian
	le.PutUint32(h[8:], uint32(len(k)))
	le.PutUint32(h[16:], uint32(len(r)))
	le.PutUint32(h[36:], page)
	copy(h[48:64], name)
	id := sha1.New()
	for _, b := range [][]byte{k, r, nil, nil} {
		id.Write(b)
		_ = binary.Write(id, le, uint32(len(b)))
	}
	copy(h[576:], id.Sum(nil))
	out := h
	for _, b := range [][]byte{k, r} {
		out = append(out, b...)
		out = append(out, make([]byte, (page-len(b)%page)%page)...)
	}
	return out
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// signer is a release key of the test's own, put in the place of the real one.
type signer struct{ seed string }

func testSigner(t *testing.T) signer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	was := releaseKey
	t.Cleanup(func() { releaseKey = was })
	releaseKey = base64.StdEncoding.EncodeToString(pub)
	return signer{base64.StdEncoding.EncodeToString(priv.Seed())}
}

// release is a signed manifest for a system and a boot image; either may be nil.
func (s signer) release(t *testing.T, version string, system, boot []byte) (manifest, sig []byte) {
	t.Helper()
	return s.releaseFor(t, "radar", version, system, boot)
}

// releaseFor is release with the boot image under another board's name.
func (s signer) releaseFor(t *testing.T, board, version string, system, boot []byte) (manifest, sig []byte) {
	t.Helper()
	b := func(x []byte) update.Binary {
		return update.Binary{URL: "https://example.com/x", SHA256: sum(x), Size: int64(len(x))}
	}
	m := update.Manifest{Version: version, Binaries: map[string]update.Binary{"arm-dot": b([]byte("echod"))}, Expires: time.Now().Add(time.Hour)}
	if system != nil {
		m.Rootfs = map[string]update.Binary{update.RootfsKey(): b(system)}
	}
	if boot != nil {
		m.Assets = map[string]update.Binary{bootAsset(board): b(boot)}
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	text, err := update.Sign(manifest, s.seed)
	if err != nil {
		t.Fatal(err)
	}
	return manifest, []byte(text)
}

// entry is one thing in a test's tarball.
type entry struct {
	name, body, link string
	kind             byte
	mode             int64
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, e := range entries {
		if e.kind == 0 {
			e.kind = tar.TypeReg
		}
		if e.mode == 0 {
			e.mode = 0o755
		}
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body)),
			ModTime: time.Unix(1_700_000_000, 0), Uid: os.Getuid(), Gid: os.Getgid()}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// system is a whole root filesystem, and what else a test wants in it.
func system(t *testing.T, more ...entry) []byte {
	t.Helper()
	dir := func(n string) entry { return entry{name: "./" + n, kind: tar.TypeDir} }
	e := []entry{
		dir(""), dir("etc/"), dir("etc/techo5/"), dir("sbin/"), dir("usr/"), dir("usr/local/"), dir("usr/local/bin/"),
		{name: "./usr/local/bin/echod", body: "new echod"},
		{name: "./usr/local/bin/setuid", body: "x", mode: 0o4755},
		{name: "./etc/techo5/boot.sh", body: "boot"},
		{name: "./etc/inittab", body: "tab", mode: 0o644},
		{name: "./etc/techo5-release", body: "techo5 v1.0.20 radar\n", mode: 0o644},
		{name: "./sbin/init", kind: tar.TypeSymlink, link: "/bin/busybox"},
		{name: "./usr/local/bin/again", kind: tar.TypeLink, link: "./usr/local/bin/echod"},
	}
	return tarball(t, append(e, more...)...)
}
