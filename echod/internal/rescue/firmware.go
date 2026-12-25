//go:build linux

package rescue

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// Firmware reaches the device in three ways: the person at the page uploads a release's manifest, its
// signature and one of the files it names, or the device fetches them from the address built in, or from a
// link the person gives (link.go). Either way what is taken is a file the signed manifest names, by its hash
// and size. The signature has to be the release key's; for what a person brings it may be that of a key of
// their own instead (ownkey.go).

// releaseKey is the key a manifest is believed with, the updater's own; a variable for the tests.
var releaseKey = update.ReleaseKey()

// What can be wrong with an upload, for the page to say in its own words.
var (
	errManifest = errors.New("rescue: the manifest is not a signed one")
	errFile     = errors.New("rescue: the file is not one the manifest has for this device")
	errRoom     = errors.New("rescue: there is not enough room")
)

// bootAsset is the name a release publishes this board's boot image under, among the manifest's assets.
func bootAsset(board string) string { return "techo5-dot-boot-" + board + ".img" }

// The two kinds of firmware.
const (
	KindSystem = "system" // a root filesystem, for a slot
	KindBoot   = "boot"   // a boot image, for TECHO5's partition
)

// Firmware is a file that has been checked and waits to be installed.
type Firmware struct {
	Kind    string
	Version string
	Sum     string
	Size    int64

	// Older is whether it ranks below a system installed on the device, and Expired whether its manifest is
	// past its date: both are allowed here, and said.
	Older, Expired bool

	// Unsure is a boot image that does not say itself which board it is for; only the release's name for it does.
	Unsure bool

	file string

	// signer is the key of one's own the manifest was signed with, or "" for the release's.
	signer string
}

// wanted are the files of a manifest this device can install, by hash. A boot image is one only under this
// board's name: the image itself often does not say which board it is for (Image.fits).
func wanted(m update.Manifest, board string) map[string]Firmware {
	out := map[string]Firmware{}
	if b, ok := m.Asset(bootAsset(board)); ok {
		out[b.SHA256] = Firmware{Kind: KindBoot, Version: m.Version, Sum: b.SHA256, Size: b.Size}
	}
	if b, ok := m.Rootfs[update.RootfsKey()]; ok && len(b.SHA256) == 64 && b.Size > 0 {
		out[b.SHA256] = Firmware{Kind: KindSystem, Version: m.Version, Sum: b.SHA256, Size: b.Size}
	}
	return out
}

// maxSystem bounds a root filesystem's tarball whatever its manifest says.
const maxSystem = 512 << 20

// most is the largest file of this kind that is taken.
func (fw Firmware) most() int64 {
	if fw.Kind == KindBoot {
		return maxImage
	}
	return maxSystem
}

// stageName is where an upload is collected.
const stageName = incoming + "/rescue-upload"

// Take reads the file a signed manifest covers from r and keeps it to be installed. Nothing of it is in memory
// but the piece being written, and no more is read than the largest file the manifest has for this device.
func (g *Guard) Take(manifest, sig []byte, r io.Reader) (Firmware, error) {
	m, want, err := g.takes(manifest, sig)
	if err != nil {
		return Firmware{}, err
	}
	var most int64
	for _, fw := range want {
		most = max(most, fw.Size)
	}
	h, err := g.hold(r, most)
	if err != nil {
		return Firmware{}, err
	}
	return g.match(h, m, want)
}

// takeHeld is Take for a file that came before its manifest. It is gone when it is refused.
func (g *Guard) takeHeld(manifest, sig []byte, h held) (Firmware, error) {
	m, want, err := g.takes(manifest, sig)
	if err != nil {
		g.Unstage(h.file)
		return Firmware{}, err
	}
	return g.match(h, m, want)
}

// takes is a signed manifest, and the files of it that this device can take now, by their hash.
func (g *Guard) takes(manifest, sig []byte) (update.Manifest, map[string]Firmware, error) {
	m, signer, err := g.signed(manifest, sig)
	if err != nil {
		return m, nil, fmt.Errorf("%w: %w", errManifest, err)
	}
	want := wanted(m, g.p.Board)
	for hash, fw := range want {
		// A system would have nowhere to go without a store; a boot image can wait in memory.
		if fw.Kind == KindSystem && !g.stored() || fw.Size > fw.most() {
			delete(want, hash)
			continue
		}
		fw.signer = signer
		want[hash] = fw
	}
	if len(want) == 0 {
		return m, nil, fmt.Errorf("%w: %s names none this device can take now", errFile, m.Version)
	}
	return m, want, nil
}

func (g *Guard) stored() bool { return exists(filepath.Join(g.p.Store, storeMarker)) }

// held is a file that was received, and nothing more is known of than this.
type held struct {
	file, sum string
	size      int64
	stored    bool // in the store, not in memory
}

// holds is the most that is held of a file nothing is known of yet.
func (g *Guard) holds() int64 {
	if g.stored() {
		return maxSystem
	}
	return maxImage
}

// hold writes a file away as it arrives, and at most one byte more than it may have.
func (g *Guard) hold(r io.Reader, most int64) (held, error) {
	s, err := g.Stage(stageName, true)
	if err != nil {
		return held{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(s, h), io.LimitReader(r, most+1))
	if err = errors.Join(err, s.Close()); err != nil {
		g.Unstage(s.Path())
		return held{}, fmt.Errorf("rescue: receiving the file: %w", err)
	}
	return held{s.Path(), hexSum(h), n, s.stored}, nil
}

// match is the file a manifest names with what was received.
func (g *Guard) match(h held, m update.Manifest, want map[string]Firmware) (Firmware, error) {
	fw, ok := want[h.sum]
	if !ok || h.size != fw.Size {
		g.Unstage(h.file)
		return Firmware{}, fmt.Errorf("%w: %s names no file with its contents", errFile, m.Version)
	}
	if fw.Kind == KindSystem && !h.stored {
		g.Unstage(h.file)
		return Firmware{}, fmt.Errorf("%w: it takes no files", ErrNoStore)
	}
	fw.file = h.file
	return g.ready(fw, m)
}

// ready is the last look at a file whose hash is right: a boot image has to be one for this board, and what
// the page has to say of the release is found out.
func (g *Guard) ready(fw Firmware, m update.Manifest) (Firmware, error) {
	if fw.Kind == KindBoot {
		im, _, err := imageIn(fw.file)
		sure := false
		if err == nil {
			sure, err = g.bootFits(fw.file, im)
		}
		if err == nil && im.Size != fw.Size {
			err = fmt.Errorf("%w: it is %d bytes long and says %d", errNoImage, fw.Size, im.Size)
		}
		if err != nil {
			g.Unstage(fw.file)
			return Firmware{}, err
		}
		if fw.Unsure = !sure; fw.Unsure {
			slog.Warn("rescue: the boot image does not say which board it is for; the release has it as this one's", "board", g.p.Board, "sha256", fw.Sum)
		}
	}
	fw.Expired = m.Expired(time.Now())
	if slots, err := Slots(g.p); err == nil {
		for _, s := range slots {
			if v := versionIn(s.Release); v != "" && s.State == "good" && update.Older(fw.Version, v) {
				fw.Older = true
			}
		}
	}
	return fw, nil
}

var versionRE = regexp.MustCompile(`v?\d+\.\d+\.\d+(\.\d+)?(-[0-9A-Za-z.]+)?(_[0-9A-Za-z.-]+)?`)

// versionIn is the version in a system's release line.
func versionIn(release string) string { return versionRE.FindString(release) }

// fetchRelease is a variable so a test needs no release address.
var fetchRelease = update.FetchRelease

// Fetch gets the newest release's file of a kind from the address built in, through the updater: its client,
// its checks, its resumed downloads.
func (g *Guard) Fetch(ctx context.Context, kind string, progress func(float32)) (Firmware, error) {
	m, err := fetchRelease(ctx, releaseKey)
	if err != nil {
		return Firmware{}, fault(err)
	}
	fw, err := g.load(ctx, m, "", kind, func(raw string) (string, error) { return raw, nil }, progress)
	return fw, fault(err)
}

// load downloads a signed manifest's file of a kind, its address put through at first, and looks at it.
// signer is whose signature the manifest has, as in Firmware.
func (g *Guard) load(ctx context.Context, m update.Manifest, signer, kind string, at func(string) (string, error), progress func(float32)) (Firmware, error) {
	b, ok := m.Rootfs[update.RootfsKey()]
	if kind == KindBoot {
		b, ok = m.Asset(bootAsset(g.p.Board))
	}
	if !ok {
		return Firmware{}, fmt.Errorf("%w: %s has no %s", errNoneHere, m.Version, kind)
	}
	fw, ok := wanted(m, g.p.Board)[b.SHA256]
	if !ok || fw.Size > fw.most() {
		return Firmware{}, fmt.Errorf("rescue: %s's %s is not usable", m.Version, kind)
	}
	var err error
	if b.URL, err = at(b.URL); err != nil {
		return Firmware{}, err
	}
	to := ""
	if kind == KindBoot {
		to, err = g.HandoverSmall(incoming+"/rescue-"+kind, fw.Size)
	} else {
		if have := freeAt(g.p.Store); have < fw.Size+slotMargin {
			return Firmware{}, fmt.Errorf("%w: %d MB free, the download needs %d", errRoom, have>>20, (fw.Size+slotMargin)>>20)
		}
		to, err = g.Handover(incoming + "/rescue-" + kind)
	}
	if err != nil {
		return Firmware{}, err
	}
	if err := update.Download(ctx, b, to, progress); err != nil {
		return Firmware{}, err
	}
	fw.file, fw.signer = to, signer
	return g.ready(fw, m)
}

// Install puts firmware that Take or Fetch checked in its place, and says what was done as a key of the
// page's words. The file is gone once that worked; until then it can be tried again.
func (g *Guard) Install(ctx context.Context, fw Firmware) (done string, err error) {
	defer func() {
		if err == nil {
			g.Unstage(fw.file)
		}
	}()
	// Looked at here, the last thing before anything is written: the key may be gone since it was checked.
	if !g.stands(fw.signer) {
		return "", errKeyGone
	}
	if fw.Kind == KindSystem {
		if _, err := g.InstallRootfs(ctx, fw.file, fw.Sum); err != nil {
			return "", err
		}
		return "done_system", nil
	}
	memory, err := g.InstallBoot(fw.file, fw.Sum)
	if err != nil {
		return "", err
	}
	if memory {
		return "done_boot_memory", nil
	}
	return "done_boot", nil
}

// Sweep removes what an earlier run left: a file half received, or one that was checked and that nothing knows
// of any more. A download's own unfinished file has a longer name (update.Download).
func (g *Guard) Sweep() {
	for _, dir := range []string{filepath.Join(g.p.Store, incoming), filepath.Join(g.p.Run, incoming)} {
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			for _, name := range []string{path.Base(stageName), "rescue-prev", "rescue-" + KindSystem, "rescue-" + KindBoot} {
				if n := f.Name(); n == name || strings.HasPrefix(n, name+".") {
					g.Unstage(filepath.Join(dir, n))
				}
			}
		}
	}
}

// short is a hash as people compare it.
func short(sum string) string { return strings.ToUpper(sum[:min(len(sum), 8)]) }
