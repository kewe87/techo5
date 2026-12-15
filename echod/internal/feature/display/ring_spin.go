//go:build !dot && !spot

package display

import (
	"image"
	"math/rand/v2"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The small ring's turn: now and then the ring at rest in the corner (page_ring.go) turns once around, and is
// back where the minute has it. The GPU draws it, with the program of the talk's ring (jarvis_gpu.go), over the
// page: the page is drawn once without the ring, and again only with the second (its clock goes on), and what
// goes to the helper in between is the ring's numbers. The first and the last picture are the CPU's ring exactly,
// so nothing jumps. Where the GPU does not draw the panel, the ring stays still as it was.
//
// It is for a page where nothing else moves: not at night, in a talk, under a card, a call or an alarm, and not
// while an animation, rain or the rain map's loop runs.

const (
	// ringSpinTime is how long a turn takes.
	ringSpinTime = 3 * time.Second
	// ringSpinMin and ringSpinMore: the next turn begins after the first and up to the second more.
	ringSpinMin  = 2 * time.Minute
	ringSpinMore = 3 * time.Minute
	// ringSpinQuiet is how long the page has to have been one the ring turns on.
	ringSpinQuiet = 20 * time.Second
	// ringSpinLift is how much more of the ring's light is there in the middle of the turn (dockOut.F).
	ringSpinLift = 0.25
)

// ringSpin is when the ring turns. Only the frame touches it.
type ringSpin struct {
	next  time.Time // the next turn, zero before the first frame
	began time.Time // the turn that is on, zero for none
	whole int64     // the second the page was last drawn in the turn that is on
}

// spinView is what a frame's scene says of the turn: whether it is on, how long, and whether the page in the
// canvas is kept.
type spinView struct {
	on, keep bool
	t        time.Duration
}

// step is the turn at now, where the page is one the ring may turn on or not. woken is that something has
// happened since the last frame: the page is drawn again.
func (p *ringSpin) step(now time.Time, may, woken bool) spinView {
	if p.next.IsZero() {
		p.later(now)
	}
	if !may {
		if !p.began.IsZero() {
			p.later(now)
		}
		p.began = time.Time{}
		if q := now.Add(ringSpinQuiet); p.next.Before(q) {
			p.next = q
		}
		return spinView{}
	}
	if p.began.IsZero() {
		// A turn is over within the minute it began in: the minute moves the ring's stance.
		if now.Before(p.next) || now.Second() >= 59-int(ringSpinTime/time.Second) {
			return spinView{}
		}
		p.began, p.whole = now, 0
	}
	t := now.Sub(p.began)
	if t < 0 || t >= ringSpinTime {
		p.began = time.Time{}
		p.later(now)
		return spinView{}
	}
	keep := p.whole == now.Unix() && !woken
	p.whole = now.Unix()
	return spinView{on: true, keep: keep, t: t}
}

func (p *ringSpin) later(now time.Time) {
	p.next = now.Add(ringSpinMin + rand.N(ringSpinMore))
}

// ringSpinAt is how far around the ring is at t, 0 to 1, and how fast it goes, in turns a second: slowly off,
// slowly on to its place.
func ringSpinAt(t time.Duration) (turn, speed float64) {
	u := min(max(float64(t)/float64(ringSpinTime), 0), 1)
	return u * u * (3 - 2*u), 6 * u * (1 - u) / ringSpinTime.Seconds()
}

// ringSpinMay is whether the ring may turn in the frame of s: it was drawn at rest in the last one, and
// nothing moves on the page or is over it.
func (d *Display) ringSpinMay(s *scene, on, night bool, now time.Time) bool {
	switch {
	case d.r == nil || !commandOn() || d.r.restSeenAt().Empty() || animBlocked(*s, on, night):
		return false
	case !fxOverlayReady() || !restSpins(now):
		return false
	case d.r.artDrawn || s.showWeather && s.sky != fxNone || s.showRadar && len(s.radar.Frames) > 1:
		return false
	case (s.slideshow != nil || s.slideshowScreensaver != nil) && home.Get().SlideshowTransitioning():
		return false
	}
	return d.anim == nil || !d.anim.running()
}

// restSpins is whether what rests in the corner turns: the ring where it glows, a look's still where it says so.
func restSpins(now time.Time) bool {
	l := restLookNow()
	if l.pack != nil {
		return l.pack.pack.Dock.Spin
	}
	return l.ring && dockGlows(now)
}

// running is whether an animation is on a page.
func (a *animator) running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state != animOff
}

// spinRest has the GPU draw what rests in the field, as far around as the turn is.
func (r *renderer) spinRest(field image.Rectangle, now time.Time, v spinView) {
	if l := restLookNow(); l.pack != nil {
		r.spinStill(l.pack, field, v)
		return
	}
	r.spinRing(field, now, v)
}

// spinRing has the GPU draw the ring in the field, as far around as the turn is, over the page in the canvas.
func (r *renderer) spinRing(field image.Rectangle, now time.Time, v spinView) {
	line, hot, _, gain := jarvisColors(false, 0, walnut)
	turn, speed := ringSpinAt(v.t)
	f := dockRestF * (1 + ringSpinLift*4*turn*(1-turn))
	at := func(x float64) dockSpringParams { return dockSpringParams{Target: x, X0: x, Omega: dockOmega} }
	R := restScale(field)
	o := jarvisGPUOverlay(jarvisOverlayIn{
		cx: (field.Min.X + field.Max.X) / 2, cy: (field.Min.Y + field.Max.Y) / 2, R: R, corner: field, cornerR: R,
		v: &eqView{phase: "lingering"}, line: line, hot: hot, gain: gain, ground: walnut, now: now,
		springs: [3]dockSpringParams{at(1), at(f), at(1)}, layer: true, keep: v.keep, rest: 1,
		tag: dockTag(dockStanding, "lingering"),
	})
	// The numbers are the ring at rest's; it turns from there, the inner coils and the outer segments against
	// each other, the sweep with the outer ones, and the GPU goes on at that speed until the next request.
	p := o.Params
	for i, dir := range [4]float64{1, -1, 0, 1} {
		p[1][i] = float32(frac(float64(p[1][i]) + dir*turn))
		p[5][i] = float32(dir * speed)
	}
	fxOverlaySet(o)
}
