//go:build !dot && !spot

package display

import (
	"image"
	"sync"
)

// The layout a skin pack names (page_pack.go) and what follows from it for the small Jarvis ring: where
// its field is, and what the pages leave to it. "classic" is the screen as it has always been, with the
// ring in the top right corner and gone after a talk. "command" is the Jarvis skin's: the ring at the
// bottom left, where it stays after a talk, on the home screen and on every page that is up.
//
// There is no look at the skin's name anywhere: the pack says, and the Show 8 is the one panel it is
// laid out for.

// skinLayout is the layout of the skin in force: the one its built-in pack names, classic for every other
// (an add-on's skin has none: the format is not open to it).
func skinLayout() string {
	if l, ok := skinLayouts[skin()]; ok {
		return l
	}
	return layoutClassic
}

// commandOn is whether the screen is laid out as "command": the skin in force names it, and this is a
// Show 8 (show8Clock is the package's one seam for that).
func commandOn() bool { return show8Clock() && skinLayout() == layoutCommand }

// ringFieldFor is the ring's field on a w by h panel in the layout "command": the square the small ring
// takes at the bottom left. From the margin along, its lower edge as far from the foot as the ring has
// always been from the top. Nothing is drawn into it and no finger is the page's there, but the ring's.
func ringFieldFor(w, h int) image.Rectangle {
	p := &paint{sNum: w, sDen: drawnFor}
	d, m := 2*p.s(44), p.s(40)
	bottom := h - p.s(20)
	return image.Rect(m, bottom-d, m+d, bottom)
}

// ringFieldAltFor is the field the ring gives way to on the home screen where the first is in use: the
// same square at the bottom right.
func ringFieldAltFor(w, h int) image.Rectangle {
	f := ringFieldFor(w, h)
	return f.Add(image.Pt(w-2*f.Min.X-f.Dx(), 0))
}

// ringCorner is the square the small ring takes, the one place both the dock's ring (dockCorner) and the
// home screen's (jarvisCornerAt) have it: the bottom left in the layout "command", else from the margin
// along the right and the top.
func (r *renderer) ringCorner() image.Rectangle {
	if commandOn() {
		return ringFieldFor(r.w, r.h)
	}
	d, right := 2*r.s(44), r.w-r.margin
	return image.Rect(right-d, r.s(20), right, r.s(20)+d)
}

// footStart is where the lines along the foot begin: the margin, or in the layout "command" right of the
// ring's field.
func (r *renderer) footStart() int {
	if commandOn() {
		return ringFieldFor(r.w, r.h).Max.X + r.s(16)
	}
	return r.margin
}

// footStartFor is footStart for a panel of w by h, for the strips that are laid out without a renderer.
func footStartFor(w, h int) int {
	if commandOn() {
		return ringFieldFor(w, h).Max.X + (&paint{sNum: w, sDen: drawnFor}).s(16)
	}
	return 0
}

// restSeen is the small ring as the renderer's last finished frame drew it (the CPU's, not the dock's):
// where, for a finger and for the dock, which grows the ring from there. It is the renderer's own, so a
// preview's renderer never changes what the screen's finger and dock find.
type restSeen struct {
	mu sync.Mutex
	at image.Rectangle
}

func (r *renderer) restSeenSet(b image.Rectangle) {
	r.seen.mu.Lock()
	r.seen.at = b
	r.seen.mu.Unlock()
}

// restSeenAt is the square the renderer's last finished frame drew the small ring in, empty if it drew none.
func (r *renderer) restSeenAt() image.Rectangle {
	if r == nil {
		return image.Rectangle{}
	}
	r.seen.mu.Lock()
	defer r.seen.mu.Unlock()
	return r.seen.at
}

// restBlocked is whether something is up that no ring goes over (turnLightBlocked: a call, an alarm, the
// settings, a camera and the rest): the ring at rest is not drawn, and a finger on its place is not its.
func restBlocked(s scene) bool { return turnLightBlocked(s) || s.redClockFace() }
