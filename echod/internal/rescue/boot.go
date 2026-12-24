//go:build linux

package rescue

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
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
// The counts start over before anything else changes. They are the old image's, and with them the next start
// could take the new one back before it had a try of its own.
//
// memory says that there is no earlier image to go back to beyond the restart, or that the trial could not be
// noted. That is no reason to refuse: a device whose store does not work is one that needs this.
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
	old, err := g.keepBoot(look(g.p))
	if err != nil {
		return false, fmt.Errorf("rescue: the boot image could not be kept, so nothing was changed: %w", err)
	}
	defer g.drop(old)
	if err := g.clearCounts(); err != nil {
		return false, err
	}
	if g.stored() {
		// A trial before this one is over: whatever it was, it is not what is in the partition from here on.
		if err := g.Remove(trialFile); err != nil {
			slog.Warn("rescue: the note of the trial before could not be removed", "err", err)
		}
	}
	if err := g.replaceBoot(file, im.Size, sum, old); err != nil {
		return false, err
	}
	if !g.stored() {
		return true, nil
	}
	// It is given a new chance, so an earlier trial of the same image does not count any more.
	if err = g.unmarkFailed(sum); err == nil {
		err = g.Put(trialFile, []byte(sum+"\n"), 0o644)
	}
	if err != nil {
		slog.Warn("rescue: the boot image's trial could not be noted", "err", err)
	}
	return err != nil || !old.stays, nil
}

// replaceBoot writes an image to TECHO5's partition, and what was there back when that fails.
func (g *Guard) replaceBoot(file string, size int64, sum string, old kept) error {
	err := g.recoveryFrom(file, size, sum)
	if err == nil {
		return nil
	}
	if old.file == "" {
		return fmt.Errorf("%w; there was no boot image to put back", err)
	}
	if back := g.recoveryFrom(old.file, old.size, old.sum); back != nil {
		return fmt.Errorf("%w; putting the old one back failed as well: %w", err, back)
	}
	return fmt.Errorf("%w; the old boot image is back", err)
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

// kept is a copy of a boot image that has been read back, or nothing.
type kept struct {
	file string
	size int64
	sum  string

	// stays is whether it is linux-prev.img, which a restart does not take away. Any other is dropped after use.
	stays bool
}

func (g *Guard) drop(k kept) {
	if k.file != "" && !k.stays {
		g.Unstage(k.file)
	}
}

// bad is whether the image in the partition is known to be one that does not start: on trial still, or failed.
func (g *Guard) bad(s state) bool {
	return s.onTrial() || slices.Contains(failedImages(g.p), s.sum)
}

// keepBoot copies the image in TECHO5's partition aside, as the previous one from here on. One known to be bad
// never becomes that: the last good one stays, and without one there is only a copy for as long as the
// partition is being written.
func (g *Guard) keepBoot(s state) (kept, error) {
	var last kept
	if im, sum, err := PrevBoot(g.p); err == nil {
		last = kept{filepath.Join(g.p.Store, prevImage), im.Size, sum, true}
	}
	bad := g.bad(s)
	switch {
	case errors.Is(s.imageErr, errNoImage):
		return last, nil
	case s.imageErr != nil:
		return kept{}, s.imageErr
	case last.sum == s.sum, bad && last.stays:
		return last, nil
	}
	c, err := g.copyBoot(s)
	if err != nil || bad {
		return c, err
	}
	return g.asPrevious(c), nil
}

// asPrevious makes a copy of a boot image the previous one, when it is in the store and that takes it.
func (g *Guard) asPrevious(c kept) kept {
	name, err := filepath.Rel(g.p.Store, c.file)
	if err != nil || !filepath.IsLocal(name) {
		return c // in memory
	}
	if err := g.Rename(name, prevImage); err != nil {
		slog.Warn("rescue: the boot image could not be kept as the previous one", "err", err)
		return c
	}
	c.file, c.stays = filepath.Join(g.p.Store, prevImage), true
	return c
}

// copyBoot copies the image in TECHO5's partition: to the store, or to memory when that does not take it, or
// does not give back what was written.
func (g *Guard) copyBoot(s state) (kept, error) {
	const name = incoming + "/rescue-prev"
	part, err := os.Open(g.p.Recovery)
	if err != nil {
		return kept{}, err
	}
	defer part.Close()
	f, err := g.Stage(name, true)
	for err == nil {
		_, err = io.CopyBuffer(f, io.NewSectionReader(part, 0, s.image.Size), make([]byte, writeChunk))
		if err = errors.Join(err, f.Close()); err != nil {
			break
		}
		if _, sum, bad := imageIn(f.Path()); bad == nil && sum == s.sum {
			return kept{f.Path(), s.image.Size, s.sum, false}, nil
		}
		if !f.stored {
			err = ErrReadBack
			break
		}
		g.Unstage(f.Path())
		f, err = g.stageInMemory(name, ErrReadBack)
	}
	if f != nil {
		g.Unstage(f.Path())
	}
	return kept{}, err
}

// PrevBoot is the boot image kept from before the last change, for the page to offer.
func PrevBoot(p Paths) (Image, string, error) { return imageIn(filepath.Join(p.Store, prevImage)) }

// RestoreBoot puts the previous boot image back into TECHO5's partition. What it replaces becomes the previous
// one in its turn, so this can be undone, unless it is known to be bad; on trial, it counts as failed. The
// partition gets it back when the other cannot be written.
func (g *Guard) RestoreBoot() error {
	prev, sum, err := PrevBoot(g.p)
	if err != nil {
		return err
	}
	s := look(g.p)
	if s.imageErr == nil && s.sum == sum {
		return nil
	}
	var old kept
	if s.imageErr == nil {
		if old, err = g.copyBoot(s); err != nil {
			return fmt.Errorf("rescue: the boot image could not be kept, so nothing was changed: %w", err)
		}
	}
	defer func() { g.drop(old) }()
	if err := g.clearCounts(); err != nil {
		return err
	}
	if err := g.replaceBoot(filepath.Join(g.p.Store, prevImage), prev.Size, sum, old); err != nil {
		return err
	}
	if old.file != "" && !g.bad(s) {
		old = g.asPrevious(old)
	}
	if !s.trial {
		return nil
	}
	if s.onTrial() {
		s.trialSum = s.sum
	} else {
		s.trialSum = "" // the note is from another image
	}
	if err := g.endTrial(s); err != nil {
		slog.Warn("rescue: the end of the trial could not be noted", "err", err)
	}
	return nil
}
