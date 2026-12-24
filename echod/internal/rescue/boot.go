//go:build linux

package rescue

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// InstallBoot writes the boot image in file, whose sha256 is sum, to TECHO5's partition: the one there is kept
// as linux-prev.img first, the new one is read back, and one that does not read back right is replaced by
// the old. Then it is on trial (Decide). A power cut on the way needs no care of its own: the bootloader's
// message is empty while this system runs, so the next start is this system again.
//
// memory says that the old image could only be kept until the restart, for want of a store.
func (g *Guard) InstallBoot(file, sum string) (memory bool, err error) {
	im, got, err := imageIn(file)
	if err != nil {
		return false, err
	}
	if got != sum {
		return false, fmt.Errorf("rescue: the image read back with sha256 %s, not %s", got, sum)
	}
	if _, err := g.bootFits(file, im); err != nil {
		return false, err
	}
	noStore := !exists(filepath.Join(g.p.Store, storeMarker))
	old, err := g.keepBoot()
	if err != nil {
		return noStore, fmt.Errorf("rescue: the boot image could not be kept, so nothing was changed: %w", err)
	}
	if !noStore {
		// A trial before this one is over: whatever it was, it is not what is in the partition from here on.
		if err := g.Remove(trialFile); err != nil {
			return noStore, err
		}
	}
	if err := g.recoveryFrom(file, im.Size, sum); err != nil {
		if old == (kept{}) {
			return noStore, fmt.Errorf("%w; there was no boot image to put back", err)
		}
		if back := g.recoveryFrom(old.file, old.size, old.sum); back != nil {
			return noStore, fmt.Errorf("%w; putting the old one back failed as well: %w", err, back)
		}
		return noStore, fmt.Errorf("%w; the old boot image is back", err)
	}
	if noStore {
		return noStore, nil
	}
	return noStore, g.Put(trialFile, []byte(sum+"\n"), 0o644)
}

// bootFits is every check on an image but its contents. sure is whether it says itself that it is for this board.
func (g *Guard) bootFits(file string, im Image) (sure bool, err error) {
	if strings.HasPrefix(im.Name, rescueName) {
		return false, fmt.Errorf("%w: it is a rescue system's", errBoard)
	}
	return im.fits(file, g.p.Board, g.p.Rescue)
}

// CheckImage says whether an image would be taken for TECHO5's partition, its signature aside.
func CheckImage(file string, p Paths) (string, error) {
	im, sum, err := imageIn(file)
	sure := false
	if err == nil {
		sure, err = NewGuard(p).bootFits(file, im)
	}
	if err != nil {
		return err.Error(), err
	}
	text := fmt.Sprintf("a boot image, taken for %s, %q, %d bytes, sha256 %s", p.Board, im.Name, im.Size, sum)
	if !sure {
		text += "; it does not say itself which board it is for"
	}
	return text, nil
}

// kept is the image that was in the partition: a copy of it that has been read back, or nothing.
type kept struct {
	file string
	size int64
	sum  string
}

// keepBoot copies the image in TECHO5's partition aside. One already known to be bad (on trial, failed, or
// not whole) does not take the place of the last good one, which is then what is gone back to.
func (g *Guard) keepBoot() (kept, error) {
	prev := filepath.Join(g.p.Store, prevImage)
	last := func() kept {
		if im, sum, err := imageIn(prev); err == nil {
			return kept{prev, im.Size, sum}
		}
		return kept{}
	}
	im, sum, err := imageIn(g.p.Recovery)
	if err != nil {
		if errors.Is(err, errNoImage) {
			return last(), nil
		}
		return kept{}, err
	}
	have := last()
	if have.sum == sum {
		return have, nil
	}
	if have.sum != "" && (exists(filepath.Join(g.p.Store, trialFile)) || slices.Contains(failedImages(g.p), sum)) {
		return have, nil
	}

	part, err := os.Open(g.p.Recovery)
	if err != nil {
		return kept{}, err
	}
	defer part.Close()
	const tmp = incoming + "/rescue-prev"
	if exists(filepath.Join(g.p.Store, storeMarker)) {
		if have := freeAt(g.p.Store); have < im.Size+slotMargin/2 {
			return kept{}, fmt.Errorf("%w: %d MB free", errRoom, have>>20)
		}
	}
	f, file, err := g.Stage(tmp, true)
	if err != nil {
		return kept{}, err
	}
	defer f.Close()
	if err := g.step("keep boot image", nil, func([]byte) error {
		if _, err := io.Copy(f, io.NewSectionReader(part, 0, im.Size)); err != nil {
			return err
		}
		return f.Sync()
	}); err != nil {
		g.Unstage(file)
		return kept{}, err
	}
	dropCache(f)
	if got, err := sumOf(f, im.Size); err != nil || got != sum {
		g.Unstage(file)
		return kept{}, errors.Join(err, ErrReadBack)
	}
	if !exists(filepath.Join(g.p.Store, storeMarker)) {
		return kept{file, im.Size, sum}, nil
	}
	if err := g.Rename(tmp, prevImage); err != nil {
		return kept{}, err
	}
	return kept{prev, im.Size, sum}, nil
}

// PrevBoot is the boot image kept from before the last change, for the page to offer.
func PrevBoot(p Paths) (Image, string, error) { return imageIn(filepath.Join(p.Store, prevImage)) }

// RestoreBoot puts the previous boot image back into TECHO5's partition. The one it replaces was on trial, or
// is not wanted, and counts as failed only in the first case.
func (g *Guard) RestoreBoot() error {
	prev, sum, err := PrevBoot(g.p)
	if err != nil {
		return err
	}
	s := look(g.p)
	if s.trial {
		s.prev, s.prevSum = prev, sum
		return g.trialBack(s)
	}
	if s.sum == sum {
		return nil
	}
	return g.recoveryFrom(filepath.Join(g.p.Store, prevImage), prev.Size, sum)
}
