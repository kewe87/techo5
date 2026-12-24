package update

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// An install ends with the new version in place and a restart left to do: the other slot is active, an
// in-place install is staged, or the binary is replaced. Such a pending switch is found here and nowhere
// else restarts into it: Install ends here, and a daemon that starts, or is asked to install, with one
// still pending only restarts. It installs nothing a second time.

// ErrSwitchPending refuses what would undo or overwrite a version that is waiting for its restart.
var ErrSwitchPending = errors.New("update: an installed update is waiting for its restart; press Install to restart into it first")

// swapped is set once this process has replaced its own binary.
var swapped atomic.Bool

// PendingSwitch is whether a version is in place that only a restart takes.
func PendingSwitch() bool {
	if slotSystem() {
		return slotPending()
	}
	return swapped.Load()
}

// restartIntoSwitch counts down and restarts into the version just put in place or found pending. An
// install started by itself (WithHold) waits here while it is held, with no lock taken, so that a
// rollback, a cancel or somebody pressing Install get through.
func restartIntoSwitch(ctx context.Context, phase func(string)) error {
	pending := PendingSwitch()
	for {
		if held(ctx) {
			report(phase, WaitingStep)
			if err := waitUntilFree(ctx); err != nil {
				return err
			}
		}
		done, err := countDownAndRestart(ctx, pending, phase)
		if done || err != nil {
			return err
		}
	}
}

// countDownAndRestart reports false when the restart is still to come: the device came into use during
// the countdown, or something else holds the install lock.
func countDownAndRestart(ctx context.Context, pending bool, phase func(string)) (bool, error) {
	// The install lock is held through the countdown, so a second press in this window is refused. It also
	// gives whoever is standing at the device a visible three seconds before it goes away.
	if !installing.TryLock() {
		if HoldIn(ctx) == nil {
			return false, ErrInstalling
		}
		select {
		case <-ctx.Done():
			HoldIn(ctx).putOff.Store(true)
			return false, ErrPutOff
		case <-time.After(holdPoll):
			return false, nil
		}
	}
	defer installing.Unlock()

	// A slot device reboots; a binary swap only has this process replaced.
	reboot := slotSystem()
	if reboot && !imageMode() {
		release, err := lockStore()
		if err != nil {
			return false, err
		}
		defer release()
	}
	// Taken back meanwhile (a cancel, slotctl by hand): there is nothing to restart into.
	if pending && !PendingSwitch() {
		return true, nil
	}

	last := restartStep(reboot)
	for seconds := 3; seconds >= 1; seconds-- {
		report(phase, fmt.Sprintf("%s-in-%d", last, seconds))
		time.Sleep(countdownTick)
	}
	if held(ctx) {
		return false, nil
	}
	report(phase, last)

	if reboot {
		return true, installReboot()
	}
	Restart("update")
	return true, nil
}
