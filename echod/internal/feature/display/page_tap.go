//go:build !dot && !spot

package display

import (
	"image"
	"log/slog"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// ringStartListening is what a tap on the ring does: what the action button does, and what a tap on the
// clock does (the voice's own Action). A variable, so a test can see it.
var ringStartListening = func() { voice.Get().Action() }

// ringListens starts the listening a tap on the small ring asks for.
func (d *Display) ringListens() {
	slog.Info("screen: listening by a tap on the ring")
	d.wake()
	ringStartListening()
}

// ringTapped is whether a tap at p is the small ring's, in the layout "command": it landed on the ring
// the last finished frame drew on the home screen or on a page, or on the dock's ring in its corner (the
// compositor's, while a talk goes on, and the ring is over the page). A screen that cannot hear has
// nothing to start.
func (d *Display) ringTapped(p image.Point) bool {
	if !commandOn() || d.r == nil || !hasMicrophone() {
		return false
	}
	// Nothing is the ring's while something is up that no ring goes over: what the last frame saw of that
	// (the dock's list), and a call or a ring that began since.
	d.mu.Lock()
	out, blocked := d.dock.out, d.dock.blocked
	d.mu.Unlock()
	if blocked || phone.Get().State().Phase != phone.Idle || d.ringing(time.Now()).any() {
		return false
	}
	if seen := d.r.restSeenAt(); !seen.Empty() && p.In(seen) {
		return true
	}
	return out.Overlay && out.K > dockTapAt && p.In(ringFieldFor(d.r.w, d.r.h))
}
