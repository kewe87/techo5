//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"sync"
	"time"
)

// The compositor's side of the frame: what the Jarvis screen asks of the GPU (jarvis_gpu.go) and how the
// canvas under it is kept.

// jarvisHUDTexture is whether the header and the rules go to the GPU as a texture and numbers, so that
// they fade with the dock. It is the one place that decides: set to false, the cores draw them into the
// canvas as they did (jarvisBar, jarvisRules), which holds for a ring in the middle of a plain turn
// screen and is gone with the page's layer; the ring is the GPU's either way. It is what to turn if the
// texture path does not work on a device (it has not run on one before the dock).
var jarvisHUDTexture = true

// dockCorner is the square the small ring takes in the corner, whatever page is up: the one the Jarvis
// skin's ring at rest has (ringCorner), with no exceptions.
func (r *renderer) dockCorner() image.Rectangle { return r.ringCorner() }

// settledSprings are the springs of the ring in the middle with all of it there and nothing docking.
func settledSprings() [3]dockSpringParams {
	return [3]dockSpringParams{
		{Target: 0, Omega: dockOmega},
		{Target: 1, X0: 1, Omega: dockOmega},
		{Target: 1, X0: 1, Omega: dockOmegaPage},
	}
}

// dockCanvasRec is what the canvas holds, as the last frame that gave the GPU the compositor left it: the
// page of the answer (or "" for the ground), when that frame was, and when the page was last drawn into
// it.
var dockCanvasRec struct {
	mu        sync.Mutex
	page      string
	at, drawn time.Time
}

func dockCanvasSet(page string, now time.Time, drew bool) {
	c := &dockCanvasRec
	c.mu.Lock()
	if drew || c.page != page {
		c.drawn = now
	}
	c.page, c.at = page, now
	c.mu.Unlock()
}

// dockCanvasWas is what the canvas held as the frame at `at` left it, and when its page was last drawn:
// nothing known (empty) when the frame at `at` was not one of the compositor's.
func dockCanvasWas(at time.Time) (page string, drawn time.Time, ok bool) {
	c := &dockCanvasRec
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || !c.at.Equal(at) {
		return "", time.Time{}, false
	}
	return c.page, c.drawn, true
}

// composeIn is what a frame gives the GPU: the dock's springs, whether the canvas is a page's layer and
// whether it is kept, and what the frames are counted under.
type composeIn struct {
	springs     [3]dockSpringParams
	layer, keep bool
	tag         uint32
	// canvas is the page the canvas holds when the frame is done ("" for the ground), for the next frame's
	// dock to know the page is there.
	canvas string
}

// jarvisBand is where the ring's band is on the page: in the middle, or above a line for a request that
// failed.
func (r *renderer) jarvisBand(line string) image.Rectangle {
	top, bottom := r.s(headerH)+r.s(8), r.h-r.s(14)
	if line != "" {
		bottom -= r.s(72)
	}
	// The ring's scale is a share of the screen's height (jarvisBandOf of the band), so it is the same
	// size whether or not a line goes under it.
	high := min(r.h*jarvisTurnPct/100, bottom-top)
	mid := r.h / 2 // in the middle of the screen, unless a line has to go under it
	if line != "" {
		mid = (top + bottom) / 2
	}
	return image.Rect(r.s(40), mid-high/2, r.w-r.s(40), mid-high/2+high)
}

// jarvisCompose asks the GPU for the screen over the canvas; false where it cannot, or the ground is light
// (the lines are ink there, with no glow), and the caller draws the ring on the cores.
func (r *renderer) jarvisCompose(s scene, v *eqView, band image.Rectangle, ground color.RGBA, c composeIn) bool {
	failed := s.failed != ""
	_, _, glows, _ := jarvisColors(v.night, jarvisState.look.warn, ground)
	if !glows || !fxOverlayReady() {
		return false
	}
	t := float64(s.now.UnixMilli()%(1<<40)) / 1000
	jarvisNow(jarvisFor(v.phase, failed), v.phase, s.now, t)
	st := &jarvisState
	// How far the ring is on its way to the ring at rest, or from it (dockOut.Rest): 0 for a ring that is not.
	rest := 0.0
	if s.dock.out.Overlay {
		rest = s.dock.out.Rest
	}
	line, hot, glows, gain := jarvisColors(v.night, st.look.warn*(1-rest), ground)
	R := max(math.Round(float64(keptBand(band).Dy())*jarvisBandOf), 8)
	cx, cy := (band.Min.X+band.Max.X)/2, (band.Min.Y+band.Max.Y)/2
	in := jarvisOverlayIn{
		cx: cx, cy: cy, R: R, corner: r.dockCorner(), v: v, line: line, hot: hot, gain: gain, ground: ground,
		failed: failed, now: s.now, springs: c.springs, layer: c.layer, keep: c.keep, band: band, tag: c.tag,
		rest: rest,
	}
	if commandOn() {
		in.cornerR = restScale(in.corner) // the ring at rest has a whole pixel's scale
	}
	if jarvisHUDTexture {
		in.strip = r.jarvisStripFor(jarvisWord(v.phase, failed, s.now), glows)
	} else if !c.layer {
		jarvisRules(r.dst, band, cx, cy, R, line, glows, gain)
	}
	fxOverlaySet(jarvisGPUOverlay(in))
	dockCanvasSet(c.canvas, s.now, !c.keep)
	return true
}

// dockSprings are the springs a scene has for the compositor: the machine's, or those of a ring at rest.
func (v dockView) springs() [3]dockSpringParams {
	if v.out.Overlay {
		return v.out.Springs
	}
	return settledSprings()
}

// dockTag is what the GPU counts a frame under: the machine's state, and the turn's phase above it.
func dockTag(state, phase string) uint32 {
	n := uint32(7)
	switch state {
	case dockFull:
		n = 1
	case dockDocking:
		n = 2
	case dockDocked:
		n = 3
	case dockFading:
		n = 4
	case dockUndocking:
		n = 5
	case dockStanding:
		n = 6
	}
	return fxStatsTag(n, phase)
}
