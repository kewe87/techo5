//go:build linux

package rescue

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The numbers behind the decision. A root filesystem fresh from an update gets two tries of its own before
// slotctl goes back to the good one, and that one then needs a start as well, so TECHO5 gets four returns in
// all. A boot image on trial gets two: nothing on TECHO5's side can put the old one back.
const (
	maxReturns      = 4
	maxTrialReturns = 2
)

// Reason is why the device is in the rescue system, as a key of the page's words.
type Reason string

const (
	ReasonNone      Reason = ""               // it is not: TECHO5 gets another try
	ReasonAsked     Reason = "why_asked"      // TECHO5 asked for it
	ReasonTries     Reason = "why_tries"      // the returns are used up
	ReasonNoSystem  Reason = "why_no_system"  // TECHO5's init found no system it could start
	ReasonNoImage   Reason = "why_no_image"   // TECHO5's partition holds no whole boot image
	ReasonUnread    Reason = "why_unread"     // TECHO5's partition cannot be read
	ReasonNoPrev    Reason = "why_no_prev"    // the image on trial failed and there is none to go back to
	ReasonMisc      Reason = "why_misc"       // misc cannot be read
	ReasonWrite     Reason = "why_write"      // something could not be written, or did not read back
	ReasonTrialBack Reason = "why_trial_back" // not a reason to stay: the previous image is put back
	ReasonFixed     Reason = "why_fixed"      // it was one of these, and something was done about it since
)

// Exit codes of the decide command, for the init.
const (
	ExitReturn = 0  // the message is written: restart into TECHO5
	ExitStay   = 10 // the rescue system
	ExitError  = 20 // something failed: the rescue system as well
)

// state is what the decision is made from.
type state struct {
	misc    Misc
	miscErr error

	// image is TECHO5's boot image, sum its sha256, and imageErr why there is none that can be started.
	image    Image
	sum      string
	imageErr error

	// trial is whether the image is on trial, and trialSum the sha256 written down for it, if any.
	trial    bool
	trialSum string

	// prev is the image kept from before the last change, prevSum its sha256.
	prev    Image
	prevSum string
	prevErr error
}

func look(p Paths) state {
	var s state
	s.misc, s.miscErr = ReadMisc(p.Misc)
	s.image, s.sum, s.imageErr = imageIn(p.Recovery)
	if exists(filepath.Join(p.Store, storeMarker)) {
		b, err := os.ReadFile(filepath.Join(p.Store, trialFile))
		s.trial = err == nil
		s.trialSum = sha256In.FindString(string(b))
	}
	if s.trial {
		s.prev, s.prevSum, s.prevErr = imageIn(filepath.Join(p.Store, prevImage))
	}
	return s
}

var sha256In = regexp.MustCompile(`\b[0-9a-f]{64}\b`)

// onTrial is whether the image in TECHO5's partition is the one on trial. The note of a trial may be left from
// an image that is not there any more: put back, or replaced by hand. The previous image itself is never on
// trial, so putting it back always ends one, even when the note cannot be removed.
func (s state) onTrial() bool {
	if !s.trial || s.imageErr != nil || s.prevErr == nil && s.sum == s.prevSum {
		return false
	}
	return s.trialSum == "" || s.trialSum == s.sum
}

// takenBack is whether the previous image is back in TECHO5's partition and the trial's note is still there.
func (s state) takenBack() bool {
	return s.trial && s.imageErr == nil && s.prevErr == nil && s.sum == s.prevSum && s.trialSum != s.sum
}

// judge is the decision itself: ReasonNone to hand back to TECHO5, ReasonTrialBack to put the previous image
// back and then hand back, anything else to stay.
func judge(s state) Reason {
	switch {
	case s.miscErr != nil:
		return ReasonMisc
	case s.misc.Returns >= returnAsked:
		return ReasonAsked
	case errors.Is(s.imageErr, errNoImage):
		// Half of the image on trial, or half of the previous one when the power went while it was being put
		// back: there is nothing to try, and putting it back (again) is the cure.
		if s.trial && s.prevErr == nil {
			return ReasonTrialBack
		}
		return ReasonNoImage
	case s.imageErr != nil:
		if s.trial && s.prevErr == nil && s.misc.Returns >= maxTrialReturns {
			return ReasonTrialBack
		}
		return ReasonUnread
	case s.misc.Returns == returnNoSystem:
		// A kernel that gets as far as the init but not to the store looks like this too, so a boot image on
		// trial has failed with it.
		if s.onTrial() && s.prevErr == nil {
			return ReasonTrialBack
		}
		return ReasonNoSystem
	case s.onTrial() && s.misc.Returns >= maxTrialReturns:
		if s.prevErr != nil {
			return ReasonNoPrev
		}
		return ReasonTrialBack
	case s.misc.Returns >= maxReturns:
		return ReasonTries
	}
	return ReasonNone
}

// Decide looks at how the device got here and does what follows: count and hand back to TECHO5, put the boot
// image from before a failed trial back and hand back, or stay. The code is the command's exit code, and
// the reason why it stays.
//
// Every step may be the last before the power goes. The message is written at the very end, so until then
// the next start comes back here, and each step leaves something the next run can go on from.
func Decide(g *Guard) (code int, why Reason, err error) {
	defer func() {
		if code != ExitReturn {
			g.keepReason(why) // for the page, which is another process
		}
	}()
	s := look(g.p)
	if n := s.misc.Returns; s.miscErr == nil && s.takenBack() && n >= maxTrialReturns && n < returnAsked {
		// The previous image was put back, and the power went before the rest, or the store took nothing. It
		// gets its tries once the note is gone, and not before: with a note that stays, the count would start
		// over for ever.
		if g.endTrial(s) == nil {
			if err := g.clearCounts(); err != nil {
				return ExitError, ReasonWrite, err
			}
			s = look(g.p)
		}
	}
	why = judge(s)
	if s.miscErr == nil && s.misc.Returns == returnNoSystem && why != ReasonTrialBack {
		// It stays, and only this once: the next time the device is switched on it starts normally again, and
		// its systems get all their tries. The store may have been out of reach for a moment only.
		if err := g.clearCounts(); err != nil {
			return ExitError, why, err
		}
	}
	switch why {
	case ReasonNone:
		err = g.PutReturns(s.misc.Returns + 1)
	case ReasonTrialBack:
		err = g.trialBack(s)
	case ReasonMisc:
		return ExitError, why, s.miscErr
	case ReasonUnread:
		return ExitStay, why, s.imageErr
	default:
		return ExitStay, why, nil
	}
	if err == nil {
		err = g.PutMessage()
	}
	if err != nil {
		return ExitError, ReasonWrite, err
	}
	return ExitReturn, why, nil
}

// Verdict is a decision as a line for the kernel's log.
func Verdict(code int, why Reason, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("staying (%s): %v", why, err)
	case code != ExitReturn:
		return fmt.Sprintf("staying (%s)", why)
	case why == ReasonTrialBack:
		return "the new boot image did not start; the previous one is back, and TECHO5 gets another try"
	}
	return "TECHO5 gets another try"
}

// trialBack ends a failed trial: the previous image is put back, the one that was on trial is written down as
// failed, so nothing installs it by itself again, and the counts start over. The partition comes first: with
// a store that takes nothing the rest is left undone, and the device starts all the same.
func (g *Guard) trialBack(s state) error {
	if s.misc.Returns == returnNoSystem {
		// That was the image on trial. From here on it is a failed trial like any other, so the previous image is
		// not taken for the one that found no system when the power goes before the counts are cleared.
		if err := g.PutReturns(maxTrialReturns); err != nil {
			return err
		}
	}
	if err := g.recoveryFrom(filepath.Join(g.p.Store, prevImage), s.prev.Size, s.prevSum); err != nil {
		return err
	}
	if s.trialSum == "" {
		s.trialSum = s.sum // the note names none: what was in the partition is it
	}
	if s.imageErr != nil && s.misc.Returns < maxTrialReturns {
		s.trialSum = "" // it was never whole, so it was never tried
	}
	if err := g.endTrial(s); err != nil {
		slog.Warn("rescue: the end of the trial could not be noted", "err", err)
	}
	return g.clearCounts()
}

// endTrial writes the image that was on trial down as failed and removes the trial's note. Its error is that the
// note is still there.
func (g *Guard) endTrial(s state) error {
	if s.trialSum != "" && s.trialSum != s.prevSum {
		if err := g.markFailed(s.trialSum); err != nil {
			slog.Warn("rescue: the failed boot image could not be noted", "sha256", s.trialSum, "err", err)
		}
	}
	return g.Remove(trialFile)
}

// clearCounts gives what is in TECHO5's partition all its tries, those of its systems included.
func (g *Guard) clearCounts() error {
	if err := g.PutTries(0); err != nil {
		return err
	}
	return g.PutReturns(0)
}

// markFailed adds an image's sha256 to those that failed their trial, and unmarkFailed takes it out.
func (g *Guard) markFailed(sum string) error {
	have := failedImages(g.p)
	if slices.Contains(have, sum) {
		return nil
	}
	return g.putFailed(append(have, sum))
}

func (g *Guard) unmarkFailed(sum string) error {
	have := failedImages(g.p)
	if !slices.Contains(have, sum) {
		return nil
	}
	return g.putFailed(slices.DeleteFunc(have, func(s string) bool { return s == sum }))
}

func (g *Guard) putFailed(sums []string) error {
	return g.Put(failedFile, []byte(strings.Join(sums, "\n")+"\n"), 0o644)
}

// failedImages are the sha256 of the images that failed their trial.
func failedImages(p Paths) []string {
	b, _ := os.ReadFile(filepath.Join(p.Store, failedFile))
	return sha256In.FindAllString(string(b), -1)
}

// recoveryFrom writes the image in file to TECHO5's partition.
func (g *Guard) recoveryFrom(file string, size int64, sum string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	return g.writeRecovery(f, size, sum)
}

// Again hands the device back to TECHO5 with every count at zero, as after a healthy boot. It refuses while
// there is no boot image to start.
func (g *Guard) Again() error {
	if _, _, err := imageIn(g.p.Recovery); err != nil {
		return fmt.Errorf("rescue: a normal start is not possible: %w", err)
	}
	if err := g.clearCounts(); err != nil {
		return err
	}
	return g.PutMessage()
}
