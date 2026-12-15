//go:build !dot && !spot

package display

import (
	"image/color"
	"time"
)

// dockCompose gives the GPU the screen over the page the dock holds in the canvas (scene.dock): the
// header and the ring over it, with the springs the machine says, the page's layer faded in by them. It
// is drawn after everything the frame drew (render.go defers it) or, in a frame that does not draw
// because the canvas is kept, in its place. Where the GPU cannot, the ring of the turn screen is drawn
// over the page on the cores, full.
func (r *renderer) dockCompose(s scene) {
	dk := s.dock
	if !dk.out.Overlay || dk.ring == nil || !dk.layer || turnLightBlocked(s) || s.redClockFace() {
		return
	}
	v := dk.ring
	c := composeIn{springs: dk.out.Springs, layer: true, keep: dk.keep, tag: dockTag(dk.out.State, v.phase), canvas: dk.out.Page}
	if p := addonTurnPack(v.style); packDocks(p) {
		r.packDockCompose(s, p, c)
		return
	}
	ground := dockGround(v)
	band := r.jarvisBand("")
	if !r.jarvisCompose(s, v, band, ground, c) {
		drawJarvis(r.dst, band, v, false, s.now, ground)
	}
}

// dockGround is the ground the ring's colors are made against: the turn screen's.
func dockGround(v *eqView) color.RGBA {
	if skin() != skinNone && !v.night {
		return walnut
	}
	return eqGround
}

// dockGlows is whether the Jarvis ring glows on the ground the turn screen has now: on a light one it is
// ink with no glow, which the GPU's program does not draw, and the dock is not offered there (the page
// would stand in the canvas with nothing to fade it in).
func dockGlows(now time.Time) bool {
	night := nightNow(now)
	ground := eqGround
	if skin() != skinNone && !night {
		ground = walnut
	}
	_, _, glows, _ := jarvisColors(night, 0, ground)
	return glows
}
