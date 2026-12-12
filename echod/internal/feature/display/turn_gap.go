//go:build !dot && !spot

package display

import "time"

// turnGap is how long the voice state must stay as it is before a page asked for (the forecast, the
// calendar) takes the screen from a turn screen. A turn that goes on with a follow-up ends and opens the
// next one in the same step of the conversation (voice: evPlayed, idle, startPending), 30 to 50 ms
// apart in the log, and the idle between them is not the turn being over: the page showed for a frame
// there, once for every follow-up, then the turn screen came back.
//
// A turn that interrupts another waits for the stopped run to close, up to voice.graceStart (750 ms),
// and can still show the page for a moment; only the conversation knows a turn is owed there.
const turnGap = 300 * time.Millisecond

// turnGapLeft is how much of turnGap is still to run at now, counted from the last change of the turn's
// state (viewAt); zero for a page that has waited, and under a cue, which leaves the page up through a
// turn (turn_cue.go), so there is no turn screen for it to wait out.
func turnGapLeft(now, viewAt time.Time) time.Duration {
	if cueOn() {
		return 0
	}
	return max(turnGap-now.Sub(viewAt), 0)
}

// pageOwns is whether a page asked for, up until until, is what the screen shows at now in a frame whose
// turn is in phase (the phases of a turn over: idle, and lingering with the words of its answer), with
// gapLeft of turnGap still to run (turnGapLeft).
func pageOwns(phase string, now, until time.Time, gapLeft time.Duration) bool {
	return (phase == "idle" || phase == "lingering") && now.Before(until) && gapLeft == 0
}
