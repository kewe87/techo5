//go:build linux

package rescue

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGuardRefuses(t *testing.T) {
	g := device(t)
	b := make([]byte, blockSize)
	for _, c := range []struct {
		name string
		dev  string
		off  int64
		n    int
	}{
		{"the rescue partition", g.p.Rescue, 0, 32},
		{"another partition", filepath.Join(filepath.Dir(g.p.Misc), "mmcblk0p1"), 0, 32},
		{"past the message", g.p.Misc, 0, 33},
		{"beside the message", g.p.Misc, 32, 16},
		{"the slots' records", g.p.Misc, 2048, 32},
		{"a block below", g.p.Misc, 13 * blockSize, blockSize},
		{"over a block's end", g.p.Misc, returnBlock*blockSize + 1, blockSize},
		{"a block above", g.p.Misc, 16 * blockSize, blockSize},
		{"past the partition", g.p.Recovery, partSize - 100, 101},
		{"before it", g.p.Recovery, -1, 10},
	} {
		partition(t, filepath.Join(filepath.Dir(g.p.Misc), "mmcblk0p1"), 1<<20, nil)
		if err := g.writeAt("test", c.dev, c.off, b[:min(c.n, len(b))]); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	for _, off := range []int64{0, triesBlock * blockSize, returnBlock * blockSize} {
		if err := g.writeAt("test", g.p.Misc, off, make([]byte, messageSize)); err != nil {
			t.Errorf("at %d: %v", off, err)
		}
	}
	if err := g.PutRing("uevent", "x"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("another attribute of the ring: %v", err)
	}
}

// Nodes are made by hand here. One that leads to the rescue system's own partition is refused by any name.
func TestGuardRefusesTheRescuePartitionUnderAnotherName(t *testing.T) {
	g := device(t)
	if err := os.Remove(g.p.Recovery); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(g.p.Rescue, g.p.Recovery); err != nil {
		t.Fatal(err)
	}
	before := inRecovery(t, g.p)
	put(t, filepath.Join(g.p.Store, prevImage), oldImage)
	if err := g.recoveryFrom(filepath.Join(g.p.Store, prevImage), int64(len(oldImage)), sum(oldImage)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("err = %v", err)
	}
	if inRecovery(t, g.p) != before {
		t.Error("the rescue system's own partition was written")
	}
}

func TestGuardKeepsToTheStore(t *testing.T) {
	g := device(t)
	outside := filepath.Join(filepath.Dir(g.p.Store), "outside")
	put(t, filepath.Join(outside, "file"), []byte("mine"))
	if err := os.Symlink(outside, filepath.Join(g.p.Store, "way")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside/file", "way/file", "/etc/passwd"} {
		if err := g.Put(name, []byte("x"), 0o644); err == nil {
			t.Errorf("Put(%q) went through", name)
		}
		if err := g.Remove(name); err == nil && !strings.HasPrefix(name, "/") {
			t.Errorf("Remove(%q) went through", name)
		}
		if path, err := g.Handover(name); err == nil {
			t.Errorf("Handover(%q) = %s", name, path)
		}
		if _, err := g.NewTree(name + "/tree"); err == nil {
			t.Errorf("NewTree(%q) went through", name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "file")); string(b) != "mine" {
		t.Error("a file outside the store changed")
	}

	if err := os.Remove(filepath.Join(g.p.Store, storeMarker)); err != nil {
		t.Fatal(err)
	}
	if err := g.Put("active", []byte("b\n"), 0o644); !errors.Is(err, ErrNoStore) {
		t.Errorf("a directory that is no store was written: %v", err)
	}
}

func TestPutWifiOnlyWhereItBelongs(t *testing.T) {
	g := device(t)
	at := time.Unix(1_800_000_000, 0)
	if err := g.PutWifi([]byte("x"), at); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(g.p.Data, dataWifi))
	if err != nil || st.Mode().Perm() != 0o600 || !st.ModTime().Equal(at) {
		t.Errorf("%v, %v", st, err)
	}
	if err := os.RemoveAll(g.p.Data); err != nil {
		t.Fatal(err)
	}
	if err := g.PutWifi([]byte("x"), at); err == nil || exists(g.p.Data) {
		t.Error("userdata was made where there is none")
	}
}

// A partition that takes a write and gives back something else is noticed, a counter's block and a boot image
// alike. The fault stands in for one by changing what was written right after.
func TestReadBack(t *testing.T) {
	g := device(t)
	spoil := func(dev string, off int64) {
		f, err := os.OpenFile(dev, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteAt([]byte{0xEE}, off); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(g.p.Store, prevImage)
	put(t, file, newImage)
	g.afterWrite = func(op string) {
		if op == "boot image" {
			spoil(g.p.Recovery, 5000)
		} else {
			spoil(g.p.Misc, returnBlock*blockSize+20)
		}
	}
	if err := g.recoveryFrom(file, int64(len(newImage)), sum(newImage)); !errors.Is(err, ErrReadBack) {
		t.Errorf("a boot image: %v", err)
	}
	if err := g.PutReturns(1); !errors.Is(err, ErrReadBack) {
		t.Errorf("a counter: %v", err)
	}
	if code, why, _ := Decide(g); code == ExitReturn {
		t.Errorf("Decide = %d %q with a partition that does not keep what is written", code, why)
	}
}

// TestOnlyTheGuardWrites reads this package's own source: whatever changes a file or a device is in guard.go,
// where the list of places is.
func TestOnlyTheGuardWrites(t *testing.T) {
	writers := map[string]map[string]bool{
		"os": {"WriteFile": true, "Create": true, "OpenFile": true, "Rename": true, "Remove": true, "RemoveAll": true,
			"Mkdir": true, "MkdirAll": true, "MkdirTemp": true, "CreateTemp": true, "OpenRoot": true, "Symlink": true,
			"Link": true, "Truncate": true, "Chmod": true, "Chown": true, "Lchown": true, "Chtimes": true, "OpenInRoot": true,
			"CopyFS": true},
		"syscall": {"Open": true, "Write": true, "Pwrite": true, "Mount": true, "Unlink": true, "Rename": true, "Mknod": true},
		"unix":    {"Open": true, "Openat": true, "Write": true, "Pwrite": true, "Mount": true, "Unlink": true, "Rename": true, "Mknod": true},
		"ioutil":  {"WriteFile": true, "TempFile": true, "TempDir": true},
	}
	// firstLine opens for reading, with a flag os.Open does not take.
	reading := map[string]string{"slots.go": "OpenFile"}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 10 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	found := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := s.X.(*ast.Ident)
			if !ok || !writers[pkg.Name][s.Sel.Name] {
				return true
			}
			if file == "guard.go" {
				found++
				return true
			}
			if reading[file] == s.Sel.Name {
				delete(reading, file) // once
				return true
			}
			t.Errorf("%s uses %s.%s; writing belongs in guard.go", file, pkg.Name, s.Sel.Name)
			return true
		})
	}
	if found == 0 {
		t.Error("guard.go writes nothing: this test looks for the wrong names")
	}
}
