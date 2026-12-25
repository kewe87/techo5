//go:build linux

package rescue

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"
)

// maxImage is the largest boot image taken: the size of the partitions.
const maxImage = 16 << 20

// rescueName is how the name field of the rescue system's own image starts.
const rescueName = "TECHO5-RESCUE"

// Image is an Android boot image's header, as far as it is used here.
type Image struct {
	Name                        string
	Kernel, Ramdisk, Second, DT int64
	Page                        int64
	Size                        int64 // the whole image, padding included
	id                          []byte
}

// errNoImage is a file or a partition that does not start with a boot image.
var errNoImage = errors.New("rescue: no Android boot image")

// errBoard is a boot image for another device, or for the rescue partition.
var errBoard = errors.New("rescue: the boot image is not for this device")

// readImage reads the header at the start of r and checks it is one that fits in room.
func readImage(r io.ReaderAt, room int64) (Image, error) {
	h := make([]byte, 608)
	if _, err := r.ReadAt(h, 0); err != nil {
		if errors.Is(err, io.EOF) {
			return Image{}, errNoImage
		}
		return Image{}, err
	}
	if string(h[:8]) != "ANDROID!" {
		return Image{}, errNoImage
	}
	at := func(i int) int64 { return int64(binary.LittleEndian.Uint32(h[i:])) }
	name, _, _ := bytes.Cut(h[48:64], []byte{0})
	im := Image{Name: string(name), Kernel: at(8), Ramdisk: at(16), Second: at(24), Page: at(36), DT: at(40), id: h[576:608]}
	switch im.Page {
	case 2048, 4096, 8192, 16384:
	default:
		return Image{}, fmt.Errorf("%w: a page size of %d", errNoImage, im.Page)
	}
	// The field after the page size is a device tree's size here, or a header version in later images,
	// which this bootloader does not read.
	if im.DT > 0 && im.DT < 16 {
		return Image{}, fmt.Errorf("%w: header version %d", errNoImage, im.DT)
	}
	if im.Kernel == 0 || im.Ramdisk == 0 {
		return Image{}, fmt.Errorf("%w: no kernel or no ramdisk", errNoImage)
	}
	im.Size = im.Page
	for _, n := range []int64{im.Kernel, im.Ramdisk, im.Second, im.DT} {
		im.Size += im.pages(n)
	}
	if im.Size > room || im.Size > maxImage {
		return Image{}, fmt.Errorf("%w: %d bytes, more than the partition's %d", errNoImage, im.Size, min(room, maxImage))
	}
	return im, nil
}

func (im Image) pages(n int64) int64 { return (n + im.Page - 1) / im.Page * im.Page }

// check reads the parts the header names and compares them with the SHA-1 the image was built with, so an
// image cut off halfway is told from a whole one. An image built without one is only as sure as its header.
func (im Image) check(r io.ReaderAt) error {
	if len(bytes.Trim(im.id, "\x00")) == 0 {
		return nil
	}
	h := sha1.New()
	off := im.Page
	part := func(n int64) error {
		if _, err := io.Copy(h, io.NewSectionReader(r, off, n)); err != nil {
			return err
		}
		off += im.pages(n)
		return binary.Write(h, binary.LittleEndian, uint32(n))
	}
	for _, n := range []int64{im.Kernel, im.Ramdisk, im.Second} {
		if err := part(n); err != nil {
			return err
		}
	}
	// Some builders hash an empty device tree as well, some leave it out.
	if im.DT == 0 && bytes.Equal(h.Sum(nil), im.id[:sha1.Size]) {
		return nil
	}
	if err := part(im.DT); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), im.id[:sha1.Size]) {
		return fmt.Errorf("%w: its contents are not what its header says", errNoImage)
	}
	return nil
}

// imageIn is the whole, checked image at the start of a file or a partition, and its sha256.
func imageIn(file string) (Image, string, error) {
	f, err := os.Open(file)
	if err != nil {
		return Image{}, "", err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return Image{}, "", err
	}
	im, err := readImage(f, size)
	if err != nil {
		return Image{}, "", err
	}
	if err := im.check(f); err != nil {
		return Image{}, "", err
	}
	sum, err := sumOf(f, im.Size)
	return im, sum, err
}

// sumOf is the sha256 of the first n bytes of r.
func sumOf(r io.ReaderAt, n int64) (string, error) {
	h := sha256.New()
	got, err := io.Copy(h, io.NewSectionReader(r, 0, n))
	if err == nil && got != n {
		err = io.ErrUnexpectedEOF
	}
	return hexSum(h), err
}

func hexSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// boards are the code names of the Echos a kernel is known for, to tell an image that names another one.
var boards = []string{
	"athena", "biscuit", "brownie", "cannoli", "checkers", "churro", "cronos", "crown", "crumpet", "cupcake",
	"donut", "ganache", "laser", "lidar", "radar", "rook", "skylight", "sparrow", "theia",
}

// knownTrees are device trees that name no board, by their sha256, and whose they are. The 3.18 kernels of
// the two MT8163 Echos call themselves "MT8163" and nothing else, so an Echo Dot 2nd gen's is only told from
// this one's by what is in it. LibreEcho's 6.1 tree of the Echo 2nd gen names no board either, and the rescue
// system may run another kernel than the image it looks at.
var knownTrees = map[string]string{
	"f6dfd53bb3f64fff6a246f481147a8b02926b789d33d965251657bbffa2a4e21": "biscuit",
	"8544e4057aa95be3a91c7979090f316a4c2650903975201efa412b6d53d3462b": "biscuit",
	"ac7db60159dcbd64baf3ade59ecf450e3fc04031c7a083e3e7159686a099b667": "radar", // 3.18, its three
	"f44630ba28f503dd7503bc7cffa2ee96a319acf2f58f1456bb6f5ff23d57dee1": "radar",
	"0a6948eb680f876ccf8c19cdbe59bd4ee5ea3c9d093d1e30e0e58b1fe3aafd69": "radar",
	"bfd48ab2c65027ae53f1a2fba2b0f211ad343632d61c7bc2b117fc075762acc9": "radar", // 6.1
}

// fits looks for a sign that the image in file is for another board: its name, or a device tree of its kernel,
// says so, or all its trees are known as another's. That is an error. Most kernels say nothing either way, and
// then where the image came from has to do: a signed release has one under this board's name (bootAsset), and
// one put back was on the device before. sure is false for such an image, for the page to say. It is true for one
// that names this board, or whose trees are all known as its own, or the rescue system's own.
func (im Image) fits(file, board, own string) (sure bool, err error) {
	if other := otherBoard(board, im.Name); other != "" {
		return false, fmt.Errorf("%w (%s) but for %s, by its name", errBoard, board, other)
	}
	trees, err := treesOf(file, im)
	if err != nil {
		return false, err
	}
	named, known, strange, ours := "", "", 0, 0
	for _, t := range trees {
		root := rootStrings(t)
		if names(root, board) {
			return true, nil // it may carry others' as well: the bootloader takes the one that fits
		}
		if other := otherBoard(board, root...); other != "" {
			named = other
		}
		sum := sha256.Sum256(t)
		switch b := knownTrees[hex.EncodeToString(sum[:])]; b {
		case "":
		case board:
			ours++
		default:
			known = b
			strange++
		}
	}
	if named != "" {
		return false, fmt.Errorf("%w (%s) but for %s, by its device tree", errBoard, board, named)
	}
	if strange > 0 && strange == len(trees) {
		return false, fmt.Errorf("%w (%s): its device trees are those of %s", errBoard, board, known)
	}
	if ours > 0 && ours == len(trees) {
		return true, nil
	}
	// The rescue system's own kernel was built for this board.
	if mine, _, err := imageIn(own); err == nil && len(trees) > 0 {
		if have, err := treesOf(own, mine); err == nil && slices.EqualFunc(have, trees, bytes.Equal) {
			return true, nil
		}
	}
	return false, nil
}

// otherBoard is a board the texts name when they do not name this one, or "".
func otherBoard(board string, texts ...string) string {
	if names(texts, board) {
		return ""
	}
	for _, b := range boards {
		if names(texts, b) {
			return b
		}
	}
	return ""
}

// treesOf are the device trees appended to the kernel of the image in file.
func treesOf(file string, im Image) ([][]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return trees(io.NewSectionReader(f, im.Page, im.Kernel))
}

const (
	treeMagic = 0xd00dfeed
	maxTree   = 1 << 20
)

// trees finds the flattened device trees in a kernel. They follow the compressed kernel one after another,
// but not every build says where that ends, so the kernel is looked through a piece at a time and what looks
// like a tree has to hold together as one.
func trees(kernel *io.SectionReader) ([][]byte, error) {
	var out [][]byte
	magic := binary.BigEndian.AppendUint32(nil, treeMagic)
	buf := make([]byte, 256<<10)
	for off := int64(0); off < kernel.Size(); {
		n, err := kernel.ReadAt(buf, off)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		i := bytes.Index(buf[:n], magic)
		if i < 0 {
			off += int64(max(n-len(magic)+1, 1))
			continue
		}
		off += int64(i)
		if t := treeAt(kernel, off); t != nil {
			out = append(out, t)
			off += int64(len(t))
		} else {
			off += int64(len(magic))
		}
	}
	return out, nil
}

// treeAt is the device tree at off, or nil when what is there is not one.
func treeAt(r *io.SectionReader, off int64) []byte {
	h := make([]byte, 40)
	if _, err := r.ReadAt(h, off); err != nil {
		return nil
	}
	be := func(i int) int64 { return int64(binary.BigEndian.Uint32(h[i:])) }
	total, structs, strs, version := be(4), be(8), be(12), be(20)
	if version < 16 || version > 17 || total < 40 || total > maxTree || structs < 40 || structs >= total || strs < 40 || strs >= total {
		return nil
	}
	t := make([]byte, total)
	if n, _ := r.ReadAt(t, off); int64(n) != total {
		return nil
	}
	return t
}

// names is whether one of the texts has board as a word of its own.
func names(texts []string, board string) bool {
	for _, v := range texts {
		words := strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		for _, w := range words {
			if w == board {
				return true
			}
		}
	}
	return false
}

// rootStrings are the root node's model and compatible strings.
func rootStrings(t []byte) []string {
	const beginNode, endNode, prop, nop = 1, 2, 3, 4
	word := func(i int) int {
		if i < 0 || i+4 > len(t) {
			return -1
		}
		return int(binary.BigEndian.Uint32(t[i:]))
	}
	at, strs := word(8), word(12)
	if word(at) != beginNode {
		return nil
	}
	at += 8 // the token and the root's empty name
	var out []string
	for {
		switch word(at) {
		case nop:
			at += 4
		case prop:
			size, name := word(at+4), word(at+8)
			from := at + 12
			if size < 0 || name < 0 || size > len(t)-from || name >= len(t)-strs {
				return out
			}
			key, _, _ := bytes.Cut(t[strs+name:], []byte{0})
			if k := string(key); k == "model" || k == "compatible" {
				out = append(out, strings.Split(strings.Trim(string(t[from:from+size]), "\x00"), "\x00")...)
			}
			at = from + (size+3)&^3
		default: // the first node below the root, or its end: a root's own properties come first
			return out
		}
	}
}
