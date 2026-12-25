//go:build linux

package rescue

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"
)

func TestImageIn(t *testing.T) {
	dir := t.TempDir()
	good := testImage("radar", 1, 50000)
	change := func(f func(b []byte) []byte) []byte { return f(bytes.Clone(good)) }
	le := binary.LittleEndian
	for _, c := range []struct {
		name string
		b    []byte
		ok   bool
	}{
		{"good", good, true},
		{"good with the partition's rest behind it", append(bytes.Clone(good), make([]byte, 9000)...), true},
		{"empty", nil, false},
		{"zeros", make([]byte, 4096), false},
		{"cut off", good[:len(good)-5000], false},
		{"a byte of the kernel changed", change(func(b []byte) []byte { b[9000] ^= 1; return b }), false},
		{"a page size of 0", change(func(b []byte) []byte { le.PutUint32(b[36:], 0); return b }), false},
		{"a kernel of 4 GB", change(func(b []byte) []byte { le.PutUint32(b[8:], 0xFFFFFFFF); return b }), false},
		{"no ramdisk", change(func(b []byte) []byte { le.PutUint32(b[16:], 0); return b }), false},
		{"a later header version", change(func(b []byte) []byte { le.PutUint32(b[40:], 2); return b }), false},
		{"no id", change(func(b []byte) []byte { clear(b[576:608]); return b }), true},
	} {
		file := filepath.Join(dir, "image")
		put(t, file, c.b)
		im, got, err := imageIn(file)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if err != nil && !errors.Is(err, errNoImage) {
			t.Errorf("%s: %v is not errNoImage", c.name, err)
		}
		if c.name == "good with the partition's rest behind it" && (got != sum(good) || im.Size != int64(len(good))) {
			t.Errorf("%s: %d bytes, sha256 %s", c.name, im.Size, got)
		}
	}
}

func TestImageFits(t *testing.T) {
	g := device(t)
	file := filepath.Join(t.TempDir(), "image")
	noTree := func() []byte { // the kernel's trees turned into something else
		b := testImage("radar", 1, 50000)
		b = bytes.ReplaceAll(b, []byte{0xd0, 0x0d, 0xfe, 0xed}, []byte{1, 2, 3, 4})
		clear(b[576:608])
		return b
	}()
	// Trees that name no board, like the 3.18 kernels', and are known to be another's.
	knowTree(t, testTree("soc-of-another"), "biscuit")
	both := namedImage("techo5", "soc-of-another", 1, 50000) // one tree known, one not
	both = both[:len(both):len(both)]
	last := bytes.LastIndex(both, []byte("soc-of-another"))
	copy(both[last:], "soc-of-anybody")
	clear(both[576:608])
	fits := func(name string, b []byte) (bool, error) {
		t.Helper()
		put(t, file, b)
		im, _, err := imageIn(file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return g.bootFits(file, im)
	}
	for _, c := range []struct {
		name     string
		b        []byte
		ok, sure bool
	}{
		{"this board", testImage("radar", 1, 50000), true, true},
		{"this board's second hardware version", testImage("radar-evt", 1, 50000), true, true},
		{"trees that name no board", testImage("mt8163", 1, 50000), true, false},
		{"no name and trees that name no board", namedImage("", "mt8163", 1, 50000), true, false},
		{"a word that is like this board", testImage("radarscope", 1, 50000), true, false},
		{"no device tree", noTree, true, false},
		{"one tree of another's, one unknown", both, true, false},
		{"another board by its trees' name", testImage("crumpet", 1, 50000), false, false},
		{"another board by its name", namedImage("techo5-donut", "mt8163", 1, 50000), false, false},
		{"another board by known trees", testImage("soc-of-another", 1, 50000), false, false},
		{"a rescue system's", namedImage(rescueName+"-1", "radar", 1, 50000), false, false},
	} {
		sure, err := fits(c.name, c.b)
		if (err == nil) != c.ok || sure != c.sure || err != nil && !errors.Is(err, errBoard) {
			t.Errorf("%s: %v, %v", c.name, sure, err)
		}
	}

	// A tree that does not name the board is this one's for certain when it is the rescue system's own.
	partition(t, g.p.Rescue, partSize, namedImage(rescueName+"-1", "mt8163", 3, 50000))
	if sure, err := fits("own trees", testImage("mt8163", 1, 50000)); err != nil || !sure {
		t.Errorf("the rescue system's own trees: %v, %v", sure, err)
	}
	// And a kernel to come, with trees unlike the rescue system's, is not refused for that.
	if sure, err := fits("other trees", testImage("mt8163-next", 1, 50000)); err != nil || sure {
		t.Errorf("trees unlike the rescue system's: %v, %v", sure, err)
	}
	// Unless they are known as this board's, as a 3.18 image's are to a rescue system on Linux 6.1.
	knowTree(t, testTree("mt8163-ours"), "radar")
	if sure, err := fits("known trees of this board", testImage("mt8163-ours", 1, 50000)); err != nil || !sure {
		t.Errorf("trees known as this board's: %v, %v", sure, err)
	}
}

// knowTree has a tree known as a board's for a test.
func knowTree(t *testing.T, tree []byte, board string) {
	t.Helper()
	knownTrees[sum(tree)] = board
	t.Cleanup(func() { delete(knownTrees, sum(tree)) })
}

func FuzzImage(f *testing.F) {
	f.Add(testImage("radar", 1, 3000))
	f.Add(testTree("radar"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if im, err := readImage(bytes.NewReader(b), int64(len(b))); err == nil {
			_ = im.check(bytes.NewReader(b))
		}
		names(rootStrings(b), "radar")
	})
}
