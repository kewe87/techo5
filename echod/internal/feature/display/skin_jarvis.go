//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"time"
)

// The Jarvis skin's backdrop behind the home clock: a heads-up display's faint grid, brackets in the
// corners, and the Jarvis turn screen's ring (turn_jarvis.go) at rest behind a clock in the middle, so
// a voice turn rises out of the clock's own look. Beside a dial or a list the ring would sit under the
// words, so there it is small, at the top right where the HAL 9000 skin keeps its eye.
//
// As the other backdrops, it changes at most once a minute and has no frames of its own: its segments
// stand a little further around each minute, and the faint sweep with them, so the ring turns as the
// clock does, with nothing drawn in between.

// jarvisBackdropGain is how strong the ring is behind the clock: dim enough that the time over it
// keeps its contrast.
const jarvisBackdropGain = 0.25

// jarvisBackdrop draws the skin's backdrop for the home clock in s.
func (r *renderer) jarvisBackdrop(s scene) { r.restBackdrop(s, jarvisCyan, restLookNow()) }

// restBackdrop draws the grid in line, with the look l at rest behind the clock or beside it.
func (r *renderer) restBackdrop(s scene, line color.RGBA, l restLook) {
	if s.slideshow != nil {
		return
	}
	if l.none() {
		r.gridBackdrop(line, 0, 0, 0)
		return
	}
	cx, cy, R, gain := 0, 0, 0.0, jarvisBackdropGain
	var plan *restPlan
	switch s.style.style() {
	case styleClassic, styleBig, styleFlip, styleLED, styleGlow, styleNixie, styleStack:
		cx, cy, R = r.w/2, r.h/2, float64(r.h)*0.36
	default:
		if commandOn() {
			// The ring's field is the bottom left, or the bottom right where the page has the first: the
			// page is drawn first, and the ring comes at the end of the frame (restHome).
			if r.jarvisCornerFree(s) && !restBlocked(s) {
				plan = r.restPlanBegin(s)
			}
		} else if b := r.jarvisCornerAt(s); !b.Empty() {
			cx, cy = (b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2
			R, gain = float64(b.Dx())/2/jarvisReach, 0.8
		}
	}
	r.gridBackdrop(line, cx, cy, int(R*jarvisReach))
	if plan != nil {
		r.restPlanGrid(plan)
	}
	r.restPend = plan
	switch {
	case R > 0 && l.pack != nil:
		half := int(math.Round(R * jarvisReach))
		r.stillAt(l.pack, image.Rect(cx-half, cy-half, cx+half, cy+half), gain/jarvisRestGain)
	case R > 0:
		jarvisAtRest(r, s.now, cx, cy, R, gain)
	}
}

// restPlanPlain is the plan for what the turn screen rests with on a home screen with no grid, in the layout that
// keeps a corner for it: nil where nothing rests, or behind a clock that fills the middle.
func (r *renderer) restPlanPlain(s scene) *restPlan {
	if !commandOn() || restLookNow().none() || !r.jarvisCornerFree(s) || restBlocked(s) {
		return nil
	}
	switch s.style.style() {
	case styleClassic, styleBig, styleFlip, styleLED, styleGlow, styleNixie, styleStack:
		return nil
	}
	plan := r.restPlanBegin(s)
	r.restPlanGrid(plan)
	return plan
}

// jarvisAtRest draws the ring at rest around cx, cy at scale R, turned to where the minute of now puts
// it.
func jarvisAtRest(r *renderer, now time.Time, cx, cy int, R, gain float64) {
	R = math.Round(max(R, 8))
	line, hot, glows, _ := jarvisColors(false, 0, walnut) // walnut: the ground in force (theme.go)
	j := restRingOf(restStanceAt(now), R)
	j.prepare()
	j.paint(r.dst, jarvisGridFor(int(R)), cx, cy, line, hot, glows, gain)
}

// jarvisCornerAt is where the small ring goes beside a clock that is not in the middle: the HAL 9000
// skin's eye's place (halEyeAt), with the same exceptions.
func (r *renderer) jarvisCornerAt(s scene) image.Rectangle {
	if !r.jarvisCornerFree(s) {
		return image.Rectangle{}
	}
	return r.ringCorner()
}

// jarvisCornerFree is whether the ring may be on the home screen at all, with the eye's exceptions.
func (r *renderer) jarvisCornerFree(s scene) bool {
	return len(s.alerts.Here) == 0 && s.style.style() != styleOverlap
}

// gridBackdrop is a heads-up display's faint grid in line over the screen, a little brighter where its lines cross,
// stopping short of the ring reach pixels around cx, cy (none for a reach of 0), and a bracket in each
// corner.
func (r *renderer) gridBackdrop(line color.RGBA, cx, cy, reach int) {
	step := r.s(64)
	off := func(x, y int) bool {
		dx, dy := x-cx, y-cy
		return reach == 0 || dx*dx+dy*dy > reach*reach
	}
	for x := step / 2; x < r.w; x += step {
		for y := 0; y < r.h; y++ {
			if off(x, y) {
				r.blendAt(x, y, line, 0.045)
			}
		}
	}
	for y := step / 2; y < r.h; y += step {
		for x := 0; x < r.w; x++ {
			if off(x, y) {
				r.blendAt(x, y, line, 0.045)
			}
		}
	}
	for x := step / 2; x < r.w; x += step {
		for y := step / 2; y < r.h; y += step {
			for d := -2; d <= 2; d++ {
				if d != 0 && off(x+d, y) && off(x, y+d) {
					r.blendAt(x+d, y, line, 0.1)
					r.blendAt(x, y+d, line, 0.1)
				}
			}
		}
	}
	in, n, w := r.s(10), r.s(26), max(1, r.s(2))
	for _, c := range [][2]int{{in, in}, {r.w - in - 1, in}, {in, r.h - in - 1}, {r.w - in - 1, r.h - in - 1}} {
		dx, dy := 1, 1
		if c[0] > r.w/2 {
			dx = -1
		}
		if c[1] > r.h/2 {
			dy = -1
		}
		for i := range n {
			for t := range w {
				r.blendAt(c[0]+dx*i, c[1]+dy*t, line, 0.6)
				r.blendAt(c[0]+dx*t, c[1]+dy*i, line, 0.6)
			}
		}
	}
}
