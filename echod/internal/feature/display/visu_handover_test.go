//go:build !dot && !spot

package display

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The ring's hand-over between the GPU and the CPU in the layout "command" (visu_ring.go, jarvisRestMix):
// the last request the compositor gets before the machine stands asks for the ring the CPU then draws, and
// the first one of a new talk asks for the one the CPU drew, with no jump in between.

// commandSeams makes the display a Show 8 in the Jarvis skin without touching the config the test made.
func commandSeams(t *testing.T) {
	t.Helper()
	keepPalette(t)
	was, wasPreview := show8Clock, skinPreview
	show8Clock = func() bool { return true }
	skinPreview = skinJarvis
	applyTheme(current())
	t.Cleanup(func() {
		show8Clock, skinPreview = was, wasPreview
		applyTheme(current())
		restSeenSet(image.Rectangle{})
	})
}

func newCommandFrames(t *testing.T) *composeFrames {
	t.Helper()
	h := newComposeFrames(t)
	commandSeams(t)
	return h
}

// talkC is dockFrames.talk on the compositor's rig: a talk that is asked for kind's page, up to the ring being
// in the corner with the page behind it, every frame drawn.
func (h *composeFrames) talkC(k dockKind) {
	h.t.Helper()
	h.voice(voice.State{Phase: "listening"})
	h.runCompose(25, frameDt)
	k.ask(h.dockFrames)
	h.runCompose(21, frameDt)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight."})
	h.runCompose(18, frameDt)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
	h.runCompose(80, frameDt)
	if h.state() != dockDocked {
		h.t.Fatalf("%s: %s, want docked", k.name, h.state())
	}
}

// restNumbers is what a request says of the ring, in the terms of the CPU's ring.
type restNumbers struct {
	cx, cy, R      float64
	bright         float64
	rotO, rotI     float64
	sweepAt, sweep float64
	voice          float64 // the sum of everything of the voice, the beat, the think and the ripple
	spin           float64
	scrim          float64
	light          float64 // gain * boost * f: the ring's own light, as the program works it out
}

func numbersOf(o *gpu.Overlay) restNumbers {
	p := o.Params
	k, f, _ := refShown(o, 0)
	cx, cy, R := refPlace(o, k)
	b, gain := float64(p[0][3]), float64(p[4][1])
	boost := math.Max(1, 0.8/math.Max(b*gain, 0.05)) // at k = 1 (the program's boost, jarvis_gpu.go)
	n := restNumbers{
		cx: cx, cy: cy, R: R, bright: b,
		rotO: float64(p[1][0]), rotI: float64(p[1][1]), sweepAt: float64(p[1][3]), sweep: float64(p[2][0]),
		scrim: float64(p[18][3]), light: gain * boost * f,
	}
	for _, i := range []int{1, 2, 3} {
		n.voice += math.Abs(float64(p[2][i]))
	}
	for i := range 4 {
		n.voice += math.Abs(float64(p[3][i]))
	}
	n.voice += math.Abs(float64(p[4][0])) + math.Abs(float64(p[22][0]))
	for k := range 5 {
		for i := range 4 {
			n.voice += math.Abs(float64(p[9+k][i])) + math.Abs(float64(p[23+k][i]))
		}
	}
	n.spin = math.Abs(float64(p[5][0])) + math.Abs(float64(p[5][1])) + math.Abs(float64(p[5][2])) + math.Abs(float64(p[5][3]))
	return n
}

func turnDiff(a, b float64) float64 {
	d := math.Mod(a-b, 1)
	if d < 0 {
		d += 1
	}
	return math.Min(d, 1-d)
}

// the numbers of the CPU's ring in a field at a time: what jarvisAtRest draws with.
func cpuNumbers(field image.Rectangle, at time.Time) restNumbers {
	st := restStanceAt(at)
	return restNumbers{
		cx: float64(field.Min.X+field.Max.X) / 2, cy: float64(field.Min.Y+field.Max.Y) / 2, R: restScale(field),
		bright: jarvisRestBright, rotO: st.rotO, rotI: st.rotI, sweepAt: st.sweepAt, sweep: jarvisRestSweep,
		light: jarvisRestGain,
	}
}

func (g restNumbers) near(c restNumbers, tol float64) string {
	switch {
	case math.Abs(g.cx-c.cx) > 0.5 || math.Abs(g.cy-c.cy) > 0.5:
		return "place"
	case math.Abs(g.R-c.R) > 0.005*c.R+0.05:
		return "size"
	case math.Abs(g.bright-c.bright) > tol || math.Abs(g.light-c.light) > tol:
		return "brightness"
	case turnDiff(g.rotO, c.rotO) > tol || turnDiff(g.rotI, c.rotI) > tol || turnDiff(g.sweepAt, c.sweepAt) > tol:
		return "rotation"
	case math.Abs(g.sweep-c.sweep) > tol:
		return "sweep"
	case g.voice > tol || g.spin > tol || g.scrim > tol:
		return "the voice's, spin or scrim's light"
	}
	return ""
}

// A talk with a page, and the end of it: the last request before the machine stands is the CPU's ring in its
// parameters, and the CPU then draws it where the GPU's was.
func TestVisuTheGPURingEndsAsTheCPUsRing(t *testing.T) {
	h := newCommandFrames(t)
	k := dockKinds[0]
	h.talkC(k)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
	n := len(h.reqs)
	h.runCompose(150, frameDt)
	if h.state() != dockStanding {
		t.Fatalf("after the talk: %s", h.state())
	}
	field := ringFieldFor(show8Wide, show8High)
	last := h.reqs[len(h.reqs)-1]
	if last.s.dock.out.State == dockStanding {
		t.Fatalf("the last request is a standing one")
	}
	got, want := numbersOf(last.o), cpuNumbers(field, last.at)
	t.Logf("GPU %+v", got)
	t.Logf("CPU %+v", want)
	if bad := got.near(want, 0.012); bad != "" {
		t.Errorf("the last GPU ring is not the CPU's: %s differs", bad)
	}

	// The ring is as it went: down in 400 ms, monotone, never under its rest and with no step in its light.
	prev := -1.0
	var worst float64
	for _, c := range h.reqs[n:] {
		if c.s.dock.out.State != dockFading {
			continue
		}
		l := numbersOf(c.o).light
		if prev >= 0 {
			worst = math.Max(worst, math.Abs(l-prev))
		}
		prev = l
		if c.s.dock.out.F < dockRestF-1e-9 {
			t.Fatalf("the ring is under its rest: f %.4f", c.s.dock.out.F)
		}
	}
	if worst > 0.25 {
		t.Errorf("the ring's light jumped by %.3f in a frame", worst)
	}

	// The next frame is the CPU's: the page alone with the ring drawn in its field, lit as the GPU's was.
	h.compose(frameDt)
	if h.state() != dockStanding || restSeenAt() != field {
		t.Fatalf("standing: state %s, the ring seen in %v, want %v", h.state(), restSeenAt(), field)
	}
	if n := lit(h.img, field); n < 100 {
		t.Errorf("no CPU ring in its field: %d lit pixels", n)
	}
}

// The new "Hey Jarvis" over the page that stands: the first request has the ring where, how big and how
// bright the CPU's was, and it grows from there; the page is the ground's by the end.
func TestVisuANewTalkGrowsFromTheCPURing(t *testing.T) {
	h := newCommandFrames(t)
	k := dockKinds[0]
	h.talkC(k)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
	h.runCompose(150, frameDt)
	h.compose(frameDt)
	field := ringFieldFor(show8Wide, show8High)
	if h.state() != dockStanding || restSeenAt() != field {
		t.Fatalf("not at rest: %s, %v", h.state(), restSeenAt())
	}
	n := len(h.reqs)
	h.voice(voice.State{Phase: "listening"})
	h.runCompose(2, frameDt)
	first := h.reqs[n]
	got, want := numbersOf(first.o), cpuNumbers(field, first.at)
	t.Logf("first request: GPU %+v", got)
	t.Logf("CPU of the minute: %+v", want)
	// The ring has begun to grow by the frame's step: the place, the size and the stance are the CPU's, the
	// light a frame's step above it.
	if first.s.dock.out.State != dockUndocking && first.s.dock.out.State != dockFull {
		t.Errorf("the first state is %s", first.s.dock.out.State)
	}
	if math.Abs(got.cx-want.cx) > 0.02*float64(show8Wide) || math.Abs(got.cy-want.cy) > 0.02*float64(show8High) {
		t.Errorf("the ring begins at %.1f,%.1f, not at the CPU's %.1f,%.1f", got.cx, got.cy, want.cx, want.cy)
	}
	if got.light < want.light-0.012 || got.light > want.light+0.2 {
		t.Errorf("the ring begins at light %.3f, the CPU's was %.3f", got.light, want.light)
	}
	if turnDiff(got.rotO, want.rotO) > 0.02 || turnDiff(got.rotI, want.rotI) > 0.02 {
		t.Errorf("the ring begins turned %.3f/%.3f, the CPU's was %.3f/%.3f", got.rotO, got.rotI, want.rotO, want.rotI)
	}
	if first.changed || !first.o.Kept {
		t.Errorf("the first frame of the new talk writes the canvas (%v) or is not kept (%v)", first.changed, first.o.Kept)
	}
	h.runCompose(80, frameDt)
	if end := h.reqs[len(h.reqs)-1]; end.s.dock.out.K != 0 || end.s.dock.out.F != 1 || end.page != "" {
		t.Errorf("the ring did not grow all the way: %+v, page %q", end.s.dock.out, end.page)
	}
}

// The state sequences of the layout, through the display and the compositor's requests: a question that
// brings a page, the ring at rest, a new talk, the page closed, a lock in rest and a failure. In none the page
// is the wrong one, and a ring is out for a frame while a talk is on.
func TestVisuStateSequences(t *testing.T) {
	field := ringFieldFor(show8Wide, show8High)
	for _, k := range dockKinds {
		t.Run(k.name+"/close", func(t *testing.T) {
			h := newCommandFrames(t)
			h.talkC(k)
			h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
			h.runCompose(150, frameDt)
			h.compose(frameDt)
			if h.state() != dockStanding || restSeenAt() != field {
				t.Fatalf("at rest: %s, %v", h.state(), restSeenAt())
			}
			if !k.shown(h.s) {
				t.Fatal("the page went when the ring came to rest")
			}
			h.run(1, 31*time.Minute, nil)
			h.compose(frameDt)
			h.compose(frameDt)
			if k.shown(h.s) || h.state() != dockNone {
				t.Errorf("the page is up past its time (%v, %s)", k.shown(h.s), h.state())
			}
		})
		t.Run(k.name+"/lock", func(t *testing.T) {
			h := newCommandFrames(t)
			h.talkC(k)
			h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
			h.runCompose(150, frameDt)
			h.compose(frameDt)
			if h.state() != dockStanding || restSeenAt().Empty() {
				t.Fatalf("at rest: %s, %v", h.state(), restSeenAt())
			}
			// Something comes that no ring goes over (an alert, a camera, the drawer): the ring is gone at once.
			h.d.mu.Lock()
			h.d.dock.blocked = true
			h.d.mu.Unlock()
			s := h.compose(frameDt)
			s.showDrawer = true
			if h.state() != dockNone || s.dock.ring != nil {
				t.Errorf("blocked: state %s, ring %v", h.state(), s.dock.ring != nil)
			}
			// The CPU does not draw it either, over what blocks.
			blocked := h.s
			blocked.showDrawer = true
			h.d.r.draw(blocked)
			if !restSeenAt().Empty() {
				t.Errorf("a CPU ring over the drawer: %v", restSeenAt())
			}
		})
	}
	t.Run("failure", func(t *testing.T) {
		h := newCommandFrames(t)
		k := dockKinds[0]
		h.voice(voice.State{Phase: "listening"})
		h.runCompose(25, frameDt)
		k.ask(h.dockFrames)
		h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
		h.runCompose(80, frameDt)
		h.voice(voice.State{Phase: "idle", Heard: h.heard, Failed: "no answer"})
		for range 150 {
			s := h.compose(frameDt)
			if h.state() == dockStanding && s.dock.out.Rest != 0 {
				t.Fatalf("a failure came to rest: %+v", s.dock.out)
			}
		}
	})
	t.Run("random", func(t *testing.T) {
		// Random talks through the compositor's requests in the layout: no request has a page that is not the
		// one the machine has, and a ring at rest is never asked for when no page stands.
		h := newCommandFrames(t)
		for i := range 12 {
			k := dockKinds[i%len(dockKinds)]
			h.talkC(k)
			h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "ok"})
			h.runCompose(10+i*13, frameDt)
			h.voice(voice.State{Phase: "listening"})
			h.runCompose(5+i*7, frameDt)
		}
		for _, c := range h.reqs {
			if c.s.dock.out.Rest > 0 && c.s.dock.page != "" && c.page != "" && c.page != c.s.dock.page {
				t.Fatalf("at %v a request with page %q, the scene's %q", c.at, c.page, c.s.dock.page)
			}
		}
	})
}
