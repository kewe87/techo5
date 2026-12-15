//go:build !dot && !spot

package display

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The turn comes some minutes after the last, only on a page it may be on, whole within a minute, and draws
// the page again with each second and whenever something happened.
func TestRingSpinComesNowAndThen(t *testing.T) {
	var p ringSpin
	now := time.Date(2026, 12, 14, 14, 7, 0, 0, time.UTC)
	const step = 50 * time.Millisecond
	var starts []time.Time
	on, whole := false, 0
	for end := now.Add(time.Hour); now.Before(end); now = now.Add(step) {
		v := p.step(now, true, false)
		if v.on && !on {
			starts = append(starts, now)
			whole = 0
			if v.keep {
				t.Fatal("the first frame of a turn keeps a page that has the ring in it")
			}
			if now.Second() >= 56 {
				t.Errorf("a turn began at %v, and the minute ends in it", now)
			}
		}
		if v.on && !v.keep {
			whole++
		}
		if on && !v.on {
			if d := now.Sub(starts[len(starts)-1]); d != ringSpinTime {
				t.Errorf("a turn took %v", d)
			}
			if whole > 4 {
				t.Errorf("the page was drawn %d times in a turn", whole)
			}
		}
		on = v.on
	}
	if n := len(starts); n < 10 || n > 30 {
		t.Errorf("%d turns in an hour", n)
	}
	for i := 1; i < len(starts); i++ {
		if d := starts[i].Sub(starts[i-1]); d < ringSpinMin || d > ringSpinMin+ringSpinMore+ringSpinTime+10*time.Second {
			t.Errorf("%v between two turns", d)
		}
	}

	// Something on the page: the turn ends, and another does not begin at once when it has gone.
	p = ringSpin{next: now}
	now = now.Truncate(time.Minute)
	p.next = now
	if !p.step(now, true, false).on || !p.step(now.Add(step), true, false).keep {
		t.Fatal("no turn")
	}
	if v := p.step(now.Add(2*step), true, true); !v.on || v.keep {
		t.Errorf("something happened, and the page is not drawn again: %+v", v)
	}
	if p.step(now.Add(3*step), false, false).on || p.step(now.Add(4*step), true, false).on {
		t.Error("the turn goes on where it may not be")
	}
	p = ringSpin{next: now}
	p.step(now, false, false)
	if p.step(now.Add(ringSpinQuiet-time.Second), true, false).on || !p.step(now.Add(ringSpinQuiet), true, false).on {
		t.Error("a turn does not wait until the page has been quiet")
	}
}

// spinAsk is the request of a turn at t over the canvas of r.
func spinAsk(t *testing.T, r *renderer, field image.Rectangle, at time.Duration, keep bool) *gpu.Overlay {
	t.Helper()
	fxOverlayBegin(true)
	r.spinRing(field, pageTestTime, spinView{on: true, keep: keep, t: at})
	o := fxOverlayTake()
	if o == nil {
		t.Fatal("no request")
	}
	if o.Kept != keep {
		t.Errorf("kept %v, want %v", o.Kept, keep)
	}
	return o
}

// The turn begins and ends as the CPU's ring, in both fields, and goes once around without a jump: what the GPU
// makes of one request until the next is where the next begins.
func TestRingSpinBeginsAndEndsAsTheRingAtRest(t *testing.T) {
	useCommand(t)
	t.Cleanup(func() { fxOverlayBegin(false) })
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	for _, field := range []image.Rectangle{ringFieldFor(show8Wide, show8High), ringFieldAltFor(show8Wide, show8High)} {
		want := cpuNumbers(field, pageTestTime)
		for _, at := range []time.Duration{0, ringSpinTime} {
			if why := numbersOf(spinAsk(t, r, field, at, true)).near(want, 1e-4); why != "" {
				t.Errorf("%v at %v: the %s is not the CPU ring's", field, at, why)
			}
		}
		const frame = 50 * time.Millisecond
		around := 0.0
		last := spinAsk(t, r, field, 0, false)
		for at := frame; at <= ringSpinTime; at += frame {
			o := spinAsk(t, r, field, at, true)
			for i := range 4 {
				went := float64(last.Params[1][i]) + frame.Seconds()*float64(last.Params[5][i])
				if d := turnDiff(went, float64(o.Params[1][i])); d > 0.005 {
					t.Errorf("at %v part %d jumps by %.4f of a turn", at, i, d)
				}
			}
			around += restWrap(float64(last.Params[1][0]), float64(o.Params[1][0]))
			if n := numbersOf(o); n.light < jarvisRestGain-1e-4 || n.light > jarvisRestGain*(1+ringSpinLift)+1e-4 || n.voice != 0 || n.scrim != 0 {
				t.Errorf("at %v: %+v", at, n)
			}
			last = o
		}
		if math.Abs(around-1) > 1e-3 {
			t.Errorf("the ring went %.4f of a turn", around)
		}
	}
}

// The page in the canvas has no ring while the GPU's turns over it, and the frame after the turn is the one
// before it.
func TestRingSpinLeavesThePageAsItWas(t *testing.T) {
	useCommand(t)
	t.Cleanup(func() { fxOverlayBegin(false) })
	for name, s := range map[string]scene{"home": pageHome(styleWords), "weather": pageWeather()} {
		img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
		r := newRenderer(img)
		draw := func(s scene) (string, *gpu.Overlay) {
			fxOverlayBegin(true)
			r.draw(s)
			return string(img.Pix), fxOverlayTake()
		}
		before, o := draw(s)
		field := r.restSeenAt()
		if o != nil || field.Empty() {
			t.Fatalf("%s: no ring at rest", name)
		}
		s.spin = spinView{on: true, t: time.Second}
		during, o := draw(s)
		if o == nil || o.Kept {
			t.Fatalf("%s: the GPU is not asked for the ring over the new page", name)
		}
		if r.restSeenAt() != field {
			t.Errorf("%s: a finger and a talk do not find the ring while it turns", name)
		}
		same := true
		for y := range show8High {
			for x := range show8Wide {
				i := img.PixOffset(x, y)
				if before[i:i+4] == during[i:i+4] {
					continue
				}
				same = false
				if !image.Pt(x, y).In(field) {
					t.Fatalf("%s: the page differs at %d,%d", name, x, y)
				}
			}
		}
		if same {
			t.Errorf("%s: the ring at rest is in the canvas under the GPU's", name)
		}
		s.spin = spinView{}
		if after, o := draw(s); after != before || o != nil {
			t.Errorf("%s: the frame after the turn is not the one before it", name)
		}
	}
}

// Where the ring may turn: on a page that is still, with the ring drawn and the GPU there.
func TestRingSpinOnlyOnAStillPage(t *testing.T) {
	useCommand(t)
	t.Cleanup(func() { fxOverlayBegin(false) })
	d := &Display{r: newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))}
	s := pageHome(styleWords)
	fxOverlayBegin(true)
	if d.ringSpinMay(&s, true, false, s.now) {
		t.Error("no ring was drawn yet")
	}
	d.r.draw(s)
	if !d.ringSpinMay(&s, true, false, s.now) {
		t.Fatal("not on the home screen")
	}
	if d.ringSpinMay(&s, true, true, s.now) || d.ringSpinMay(&s, false, false, s.now) {
		t.Error("at night, or on a dark panel")
	}
	for name, f := range map[string]func(*scene){
		"a talk":     func(s *scene) { s.phase = "listening" },
		"the volume": func(s *scene) { s.showVolume = true },
		"rain":       func(s *scene) { s.showWeather, s.sky = true, fxRain },
		"the dock":   func(s *scene) { s.dock.out.State = dockDocked },
		"the loop":   func(s *scene) { s.showRadar, s.radar.Frames = true, radarFrames(3, show8Wide, show8High, nil) },
	} {
		o := s
		f(&o)
		if d.ringSpinMay(&o, true, false, s.now) {
			t.Errorf("%s: the ring turns", name)
		}
	}
	d.anim = newAnimator(animatorSeams{})
	d.anim.state = animRunning
	if d.ringSpinMay(&s, true, false, s.now) {
		t.Error("an animation runs, and the ring turns")
	}
	d.anim = nil
	fxOverlayBegin(false)
	if d.ringSpinMay(&s, true, false, s.now) {
		t.Error("the GPU does not draw, and the ring turns")
	}
	s.spin.on = true
	if !animBlocked(s, true, false) {
		t.Error("an animation may begin in the turn")
	}
}
