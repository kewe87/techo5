//go:build !dot && !spot

package display

import (
	"image"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// ringStartListening is what a tap on the ring does: what the action button does, and what a tap on the
// clock does (the voice's own Action). A variable, so a test can see it.
var ringStartListening = func() { voice.Get().Action() }

// ringTapped is whether a tap at p is the small ring's, in the layout "command": it landed on the ring
// the last finished frame drew on the home screen or on a page, or on the dock's ring in its corner (the
// compositor's, while a talk goes on, and the ring is over the page). A screen that cannot hear has
// nothing to start.
func (d *Display) ringTapped(p image.Point) bool {
	if !commandOn() || d.r == nil || !hasMicrophone() {
		return false
	}
	if seen := restSeenAt(); !seen.Empty() && p.In(seen) {
		return true
	}
	d.mu.Lock()
	out := d.dock.out
	d.mu.Unlock()
	return out.Overlay && out.K > dockTapAt && p.In(ringFieldFor(d.r.w, d.r.h))
}
