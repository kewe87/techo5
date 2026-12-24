//go:build linux

package rescue

import (
	"errors"
	"fmt"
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
	ReasonNoImage   Reason = "why_no_image"   // TECHO5's partition holds no whole boot image
	ReasonUnread    Reason = "why_unread"     // TECHO5's partition cannot be read
	ReasonNoPrev    Reason = "why_no_prev"    // the image on trial failed and there is none to go back to
	ReasonMisc      Reason = "why_misc"       // misc cannot be read
	ReasonWrite     Reason = "why_write"      // something could not be written, or did not read back
	ReasonTrialBack Reason = "why_trial_back" // not a reason to stay: the previous image is put back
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

// judge is the decision itself: ReasonNone to hand back to TECHO5, ReasonTrialBack to put the previous image
// back and then hand back, anything else to stay.
func judge(s state) Reason {
	switch {
	case s.miscErr != nil:
		return ReasonMisc
	case s.misc.Returns >= returnAsked:
		return ReasonAsked
	case s.trial && s.misc.Returns >= maxTrialReturns:
		// Before TECHO5's partition is looked at: a power cut while the previous image was being put back
		// leaves half of one there, and putting it back again is the cure.
		if s.prevErr != nil {
			return ReasonNoPrev
		}
		return ReasonTrialBack
	case errors.Is(s.imageErr, errNoImage):
		return ReasonNoImage
	case s.imageErr != nil:
		return ReasonUnread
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
	s := look(g.p)
	why = judge(s)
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

// trialBack ends a failed trial: the image is written down as failed, so nothing installs it by itself
// again, the previous one is put back, and the count starts over.
func (g *Guard) trialBack(s state) error {
	failed := s.trialSum
	if failed == "" && s.sum != s.prevSum {
		failed = s.sum // the trial's file names none: what is in the partition is it, unless it went back already
	}
	if failed != "" && failed != s.prevSum {
		if err := g.markFailed(failed); err != nil {
			return err
		}
	}
	if s.sum != s.prevSum {
		if err := g.recoveryFrom(filepath.Join(g.p.Store, prevImage), s.prev.Size, s.prevSum); err != nil {
			return err
		}
	}
	if err := g.Remove(trialFile); err != nil {
		return err
	}
	return g.PutReturns(0)
}

// markFailed adds an image's sha256 to those that failed their trial.
func (g *Guard) markFailed(sum string) error {
	have := failedImages(g.p)
	if slices.Contains(have, sum) {
		return nil
	}
	return g.Put(failedFile, []byte(strings.Join(append(have, sum), "\n")+"\n"), 0o644)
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
	if err := g.PutTries(0); err != nil {
		return err
	}
	if err := g.PutReturns(0); err != nil {
		return err
	}
	return g.PutMessage()
}
