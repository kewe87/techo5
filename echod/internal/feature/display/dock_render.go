//go:build !dot && !spot

package display

import "image"

// dockRing draws the Jarvis ring over the page the dock holds (scene.dock.ring), as big and where the
// turn screen has it: the microphones are open, and the ring says so whatever page the answer has
// brought. It is the ring of the turn screen, not yet the small one in the corner: it is drawn after
// everything the frame drew (render.go defers it), and without the turn screen's ground and header.
func (r *renderer) dockRing(s scene) {
	if s.dock.ring == nil || turnLightBlocked(s) || s.redClockFace() {
		return
	}
	v := s.dock.ring
	ground := eqGround
	if skin() != skinNone && !v.night {
		ground = walnut
	}
	top, bottom := r.s(headerH)+r.s(8), r.h-r.s(14)
	high := min(r.h*jarvisTurnPct/100, bottom-top)
	mid := r.h / 2
	band := image.Rect(r.s(40), mid-high/2, r.w-r.s(40), mid-high/2+high)
	if !drawJarvisGPU(r.dst, band, v, s.failed != "", s.now, ground) {
		drawJarvis(r.dst, band, v, s.failed != "", s.now, ground)
	}
}
