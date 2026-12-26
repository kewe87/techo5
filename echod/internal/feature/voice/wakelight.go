package voice

import (
	"log/slog"
	"time"
)

// A wake word Home Assistant's Voice Support is checking shows nothing until it is accepted, as it
// makes no sound until then (holdWakeChime): a device beside a television would otherwise light its
// ring and its screen at every word the check turns down. Only the showing waits. The turn is open,
// records and ducks as any other, and Phase says so.

// holdLook keeps the turn about to open off the ring and the screen until reveal, or for at most
// wakeChimeFallback. The screen's phase from before the turn is read here, so it runs before that
// phase is replaced.
func (c *conversation) holdLook() {
	c.clearLook()
	c.lookHeld = true
	c.screenUp = c.shown.Phase != "" && c.shown.Phase != phaseIdle.String()
	c.lookTimer = time.NewTimer(wakeChimeFallback)
}

// reveal shows a held turn at the step it has reached: Home Assistant accepted the wake word, moved
// the run on, or did not answer in time.
func (c *conversation) reveal(why string) {
	if !c.lookHeld {
		return
	}
	effect := c.heldEffect
	c.clearLook()
	if c.phase == phaseIdle {
		return
	}
	slog.Info("turn shown", "slot", c.slot+1, "why", why)
	c.shown.Unshown = false
	// Whatever draws a turn learns of it from its listening, also when it is past that by now.
	if c.phase != phaseListening {
		first := c.shown
		first.Phase, first.Audio = phaseListening.String(), false
		Changed.Emit(first)
	}
	c.restyle()
	if effect != "" {
		c.showEffect(effect)
	}
	Changed.Emit(c.shown)
}

// clearLook ends the hold without showing anything.
func (c *conversation) clearLook() {
	if c.lookTimer != nil {
		c.lookTimer.Stop()
		c.lookTimer = nil
	}
	c.lookHeld = false
	c.heldEffect = ""
}
