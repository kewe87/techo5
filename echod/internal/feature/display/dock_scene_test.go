//go:build !dot && !spot

package display

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// dockFrames plays the frame's scene through the display, a frame at a time on a clock of the test's own:
// the turn state as the voice sets it (changed()), the scene as frame() builds it up to the pages'
// scenes, and the pages' scenes. frame() has no seam to test through, so this is its prefix as it is, with
// the dock's calls where frame() has them; noDock leaves those out, which is the frame as it was before
// the dock.
type dockFrames struct {
	t      *testing.T
	d      *Display
	now    time.Time
	noDock bool
	s      scene
	heard  string // what the talk heard, as the voice reports it
}

const dockAsk = "what is the weather like"

func newDockFrames(t *testing.T, style string, gpu bool) *dockFrames {
	t.Helper()
	useTurnStyle(t, style)
	fxOverlayBegin(gpu)
	t.Cleanup(func() { fxOverlayBegin(false); dockHolds.Store(false) })
	return &dockFrames{t: t, d: &Display{poke: make(chan struct{}, 1)}, now: time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local), heard: dockAsk}
}

// voice is the turn's state changing now, as the voice hands it to the display. The display counts the
// forecast's time from the real clock; the test's is its own.
func (h *dockFrames) voice(st voice.State) {
	h.t.Helper()
	h.d.mu.Lock()
	armed := h.d.weatherArmed
	h.d.mu.Unlock()
	h.d.changed(st)
	h.d.mu.Lock()
	h.d.viewAt = h.now
	if armed && st.Phase == "idle" {
		h.d.weatherUntil = h.now.Add(weatherShow)
	}
	h.d.mu.Unlock()
}

// frame is one frame dt on.
func (h *dockFrames) frame(dt time.Duration) scene {
	h.t.Helper()
	d, now := h.d, h.now.Add(dt)
	h.now = now
	d.mu.Lock()
	view, at := d.view, d.viewAt
	d.mu.Unlock()
	s := scene{now: now, phase: view.Phase, heard: view.Heard, reply: view.Reply, since: at}
	if view.Phase == "idle" && (view.Heard != "" || view.Reply != "" || view.Failed != "") && now.Sub(at) < linger() {
		s.phase = "lingering"
		s.failed = failedShown(view.Failed)
	}
	if cueOn() {
		s.cue, s.phase, s.heard, s.reply = cueFailed(s.phase, s.heard, s.reply, s.failed, captionsOn())
	}
	if s.phase == "lingering" && jarvisOver(s.failed, now.Sub(at)) {
		s.phase, s.heard, s.reply = "idle", "", ""
	}
	if !h.noDock {
		d.dockScene(&s, view, at, now)
	}
	if equalizerOn() && (s.phase == "listening" || s.phase == "thinking" || s.phase == "replying" || s.phase == "lingering") {
		s.eq = eqFor(s.phase, nightNow(now), now)
	}
	d.calendarScene(&s, now)
	d.weatherScene(&s, now)
	d.customScene(&s, now)
	if !h.noDock {
		d.dockSeen(&s)
	}
	h.s = s
	return s
}

// run is n frames of dt each; each is given to check, when there is one.
func (h *dockFrames) run(n int, dt time.Duration, check func(scene)) {
	h.t.Helper()
	for range n {
		s := h.frame(dt)
		if check != nil {
			check(s)
		}
	}
}

// until runs frames of dt until cond holds, for at most limit, and says whether it did.
func (h *dockFrames) until(cond func(scene) bool, dt, limit time.Duration) bool {
	h.t.Helper()
	for end := h.now.Add(limit); h.now.Before(end); {
		if cond(h.frame(dt)) {
			return true
		}
	}
	return false
}

const frameDt = 16 * time.Millisecond

// state is the machine's state as of the last frame.
func (h *dockFrames) state() string {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	return h.d.dock.out.State
}

// dockKind is a page an answer can bring, with how a test asks for it and how a scene shows it.
type dockKind struct {
	name  string
	heard string              // what the talk that asks for it hears
	arm   func(h *dockFrames) // the page is asked for, in the turn's thinking
	shown func(s scene) bool
	armed func(d *Display) bool // the page's own time says it is up (or armed)
}

var dockKinds = []dockKind{
	{"weather", dockAsk, func(h *dockFrames) {
		h.voice(voice.State{Phase: "thinking", Heard: h.heard})
	}, func(s scene) bool { return s.showWeather && !s.showRadar }, func(d *Display) bool { return !d.weatherUntil.IsZero() || d.weatherArmed }},
	{"radar", dockAsk, func(h *dockFrames) {
		h.voice(voice.State{Phase: "thinking", Heard: h.heard})
		if !h.d.showPage("radar") {
			h.t.Fatal("the radar page was not brought up")
		}
	}, func(s scene) bool { return s.showRadar }, func(d *Display) bool { return !d.weatherUntil.IsZero() || d.weatherArmed }},
	{"calendar", "what is on my calendar", func(h *dockFrames) {
		h.voice(voice.State{Phase: "thinking", Heard: h.heard})
		h.d.mu.Lock()
		h.d.calUntil, h.d.calMonth = h.now.Add(calendarShow), firstOfMonth(h.now)
		h.d.mu.Unlock()
		h.d.dockAsked("calendar", true)
	}, func(s scene) bool { return s.showCalendar }, func(d *Display) bool { return !d.calUntil.IsZero() }},
}

// ask is the page being asked for in the talk.
func (k dockKind) ask(h *dockFrames) {
	h.heard = k.heard
	k.arm(h)
}

// talk plays a talk that is asked for kind's page, up to the ring being in the corner and the page on
// the screen with it; it fails the test if the page is on the screen before the ring is half in.
func (h *dockFrames) talk(k dockKind) {
	h.t.Helper()
	h.voice(voice.State{Phase: "listening"})
	h.run(25, frameDt, nil)
	k.ask(h)
	h.run(20, frameDt, func(s scene) {
		if k.shown(s) || s.dock.page != "" || s.phase != "thinking" {
			h.t.Fatalf("%s: staged, the frame is %q with the page up %v, dock page %q", k.name, s.phase, k.shown(s), s.dock.page)
		}
	})
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight."})
	h.run(18, frameDt, func(s scene) {
		if k.shown(s) || s.phase != "replying" {
			h.t.Fatalf("%s: before the sound, the frame is %q with the page up %v", k.name, s.phase, k.shown(s))
		}
	})
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
	if !h.until(func(s scene) bool { return s.dock.page != "" }, frameDt, time.Second) {
		h.t.Fatalf("%s: the page never took the screen", k.name)
	}
	if !k.shown(h.s) || h.s.phase != "idle" || h.s.heard != "" || h.s.reply != "" || h.s.dock.ring == nil {
		h.t.Fatalf("%s: the page's frame: phase %q, shown %v, heard %q, ring %v", k.name, h.s.phase, k.shown(h.s), h.s.heard, h.s.dock.ring != nil)
	}
	if st := h.s.dock.out; st.K < dockCutAt {
		h.t.Fatalf("%s: the page came with the ring at k %.2f", k.name, st.K)
	}
	h.run(60, frameDt, nil)
	if h.state() != dockDocked {
		h.t.Fatalf("%s: %s, want docked", k.name, h.state())
	}
}

// A talk that asks for a page, as a scene sees it: the turn screen until the ring is half the way in,
// then the page with the ring over it, through the end of the talk, and the page alone after it.
func TestDockSceneATalkWithAPage(t *testing.T) {
	for _, k := range dockKinds {
		t.Run(k.name, func(t *testing.T) {
			h := newDockFrames(t, "jarvis", true)
			h.talk(k)

			// While the ring is not all the way in a finger is the turn's; in the corner it is the page's.
			var seenSlide bool
			h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
			h.d.mu.Lock()
			holds := h.d.dock.holds
			h.d.mu.Unlock()
			if !holds || !pageIdle("replying") || h.d.dockNoTouchLocked() {
				t.Errorf("docked: the page does not have the finger (holds %v)", holds)
			}

			// The talk ends: the page stays through the bridge and the ring's going out, the ring is
			// drawn while it is half there, and the page is alone in the end.
			h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
			ringGone := false
			h.run(150, frameDt, func(s scene) {
				if !k.shown(s) {
					t.Fatalf("%v after the end: the page went (state %s)", h.now, h.state())
				}
				if s.dock.ring == nil {
					ringGone = true
				} else if ringGone {
					t.Fatalf("the ring came back after it went")
				}
				seenSlide = seenSlide || h.state() == dockFading
			})
			if !seenSlide || !ringGone {
				t.Errorf("fading seen %v, ring gone %v", seenSlide, ringGone)
			}
			if h.state() != dockStanding || h.s.phase != "idle" || h.s.dock.ring != nil {
				t.Errorf("standing: %s, phase %q (the turn screen's lingering is not to come back)", h.state(), h.s.phase)
			}
			h.d.mu.Lock()
			holds = h.d.dock.holds
			h.d.mu.Unlock()
			if holds || dockHolds.Load() {
				t.Error("the dock holds a page it handed back")
			}

			// The page's own time then, and it is gone.
			h.run(1, 31*time.Minute, nil)
			if k.shown(h.s) {
				t.Errorf("the page is up past its time")
			}
			h.run(2, frameDt, nil)
			h.d.mu.Lock()
			answer, st := h.d.dock.answer, h.d.dock.out.State
			h.d.mu.Unlock()
			if answer.kind != "" || st != dockNone {
				t.Errorf("a page gone: answer %q, machine %s", answer.kind, st)
			}
		})
	}
}

// A finger is the turn's while the page is on its way in, and the page's when it is there.
func TestDockSceneATapWaitsForTheRing(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	k := dockKinds[0]
	h.voice(voice.State{Phase: "listening"})
	h.run(10, frameDt, nil)
	k.ask(h)
	h.run(5, frameDt, nil)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain.", Audio: true})
	var early, late int
	h.run(60, frameDt, func(s scene) {
		if s.dock.page == "" {
			return
		}
		h.d.mu.Lock()
		noTouch := h.d.dockNoTouchLocked()
		h.d.mu.Unlock()
		idle := pageIdle("replying")
		if s.dock.out.K <= dockTapAt {
			if !noTouch || idle {
				t.Errorf("k %.2f: no-touch %v, pageIdle %v: the finger is the page's before the ring is in", s.dock.out.K, noTouch, idle)
			}
			early++
		} else if s.dock.out.PV > dockTapAt {
			if noTouch || !idle {
				t.Errorf("k %.2f: no-touch %v, pageIdle %v: the finger is not the page's with the ring in", s.dock.out.K, noTouch, idle)
			}
			late++
		}
	})
	if early == 0 || late == 0 {
		t.Errorf("%d frames on the way, %d in the corner", early, late)
	}
}

// A8 (2) in the scene: the idle between a turn and the follow-up that opens 30 to 50 ms after it does
// not take the page off the screen, or put the turn screen back, for a frame.
func TestDockSceneFollowUpsKeepThePage(t *testing.T) {
	for _, k := range dockKinds {
		for _, gap := range []time.Duration{30, 40, 50} {
			gap *= time.Millisecond
			h := newDockFrames(t, "jarvis", true)
			h.talk(k)
			h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
			h.run(int(gap/(10*time.Millisecond)), 10*time.Millisecond, func(s scene) {
				if !k.shown(s) || s.dock.ring == nil || s.dock.out.State != dockDocked {
					t.Fatalf("%s, %v gap: page %v, ring %v, state %s", k.name, gap, k.shown(s), s.dock.ring != nil, s.dock.out.State)
				}
			})
			h.voice(voice.State{Phase: "listening", Heard: h.heard, Reply: "Rain tonight."})
			h.run(40, frameDt, func(s scene) {
				if !k.shown(s) || s.dock.ring == nil || s.dock.out.State != dockDocked {
					t.Fatalf("%s, %v gap, listening again: page %v, ring %v, state %s", k.name, gap, k.shown(s), s.dock.ring != nil, s.dock.out.State)
				}
			})
		}
	}
}

// The microphones are open: from the first frame of the listening to the end of the talk, the ring is
// on the screen, the turn screen's or the one over the page.
func TestDockSceneTheRingIsAlwaysThere(t *testing.T) {
	for _, k := range dockKinds {
		h := newDockFrames(t, "jarvis", true)
		check := func(s scene) {
			if s.eq == nil && s.dock.ring == nil {
				t.Fatalf("%s: %v in (%s): the talk is on and no ring is", k.name, h.now, s.dock.out.State)
			}
			if s.dock.ring != nil && !s.dock.pace {
				t.Fatalf("%s: %v in: the ring is over the page and the frames are not at its pace", k.name, h.now)
			}
		}
		h.voice(voice.State{Phase: "listening"})
		h.run(25, frameDt, check)
		k.ask(h)
		h.run(20, frameDt, check)
		h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight."})
		h.run(18, frameDt, check)
		h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
		h.run(80, frameDt, check)
		h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
		// To the end of the bridge: past it the talk is over, and the ring goes with the machine.
		h.run(int(turnGap/frameDt), frameDt, check)
	}
}

// A8 (6) in the scene: the page's time does not run while the talk lasts, and runs after it.
func TestDockSceneTheTimersWaitForTheTalk(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	cal := dockKinds[2]
	h.voice(voice.State{Phase: "listening"})
	h.run(5, frameDt, nil)
	cal.ask(h)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Tomorrow at nine.", Audio: true})
	h.run(80, frameDt, nil)
	if h.state() != dockDocked {
		t.Fatalf("not docked: %s", h.state())
	}
	left := func() time.Duration {
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		return h.d.calUntil.Sub(h.now)
	}
	before := left()
	h.run(300, time.Second, nil) // five minutes of talk, a frame a second
	if got := left(); got < before-time.Second {
		t.Errorf("the calendar had %v left, and after five minutes of talk %v", before, got)
	}
	if !cal.shown(h.s) {
		t.Error("the page ran out in the talk")
	}
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Tomorrow at nine."})
	h.run(int(turnGap/frameDt)+2, frameDt, nil)
	after := left()
	h.run(20, time.Second, nil)
	if got := left(); got > after-19*time.Second || got < after-21*time.Second {
		t.Errorf("after the talk 20 s went and the time %v became %v", after, got)
	}
}

// The turn screen's own ring that lingers for a second and a half after a talk is the ring the machine
// has gone out with: where the machine ran it does not come back (a request that failed, whose reason
// is read, stays), and where it did not run it does.
func TestDockSceneTheTurnDoesNotLingerAfterTheMachine(t *testing.T) {
	talk := func(h *dockFrames, end voice.State) {
		h.voice(voice.State{Phase: "listening"})
		h.run(10, frameDt, nil)
		h.voice(voice.State{Phase: "thinking", Heard: "hello"})
		h.run(10, frameDt, nil)
		h.voice(voice.State{Phase: "replying", Heard: "hello", Reply: "Hi.", Audio: true})
		h.run(20, frameDt, nil)
		h.voice(end)
	}
	over := voice.State{Phase: "idle", Heard: "hello", Reply: "Hi."}
	at := func(h *dockFrames, after time.Duration) scene {
		var s scene
		for h.now.Before(h.d.viewAt.Add(after)) {
			s = h.frame(frameDt)
		}
		return s
	}

	h := newDockFrames(t, "jarvis", true)
	talk(h, over)
	if s := at(h, 100*time.Millisecond); s.phase != "lingering" || s.eq == nil {
		t.Errorf("100 ms after the talk (inside the bridge): phase %q, ring %v", s.phase, s.eq != nil)
	}
	if s := at(h, time.Second); s.phase != "idle" || s.eq != nil || h.state() != dockNone {
		t.Errorf("a second after: phase %q, ring %v, machine %s", s.phase, s.eq != nil, h.state())
	}

	h = newDockFrames(t, "jarvis", true)
	talk(h, voice.State{Phase: "idle", Heard: "hello", Failed: voice.FailedTimeout})
	if s := at(h, time.Second); s.phase != "lingering" || s.failed == "" || s.eq == nil {
		t.Errorf("a failure a second after: phase %q, failed %q, ring %v: the reason is to be read", s.phase, s.failed, s.eq != nil)
	}

	h = newDockFrames(t, "jarvis", false)
	talk(h, over)
	if s := at(h, time.Second); s.phase != "lingering" || s.eq == nil {
		t.Errorf("with no GPU a second after: phase %q, ring %v: as it was", s.phase, s.eq != nil)
	}
}

// The forecast's time is not counted from before the page is up: it is held until the talk is over, and
// then it is the forecast's own thirty seconds.
func TestDockSceneTheForecastGetsItsTimeAtTheEnd(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	h.talk(dockKinds[0])
	h.run(500, time.Second, nil) // a long answer
	if !h.s.showWeather {
		t.Fatal("the page ran out in the talk")
	}
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
	h.run(int(turnGap/frameDt)+2, frameDt, nil)
	h.d.mu.Lock()
	left := h.d.weatherUntil.Sub(h.now)
	h.d.mu.Unlock()
	if left < weatherShow-2*time.Second || left > weatherShow {
		t.Errorf("%v of the forecast's time left after the talk, want about %v", left, weatherShow)
	}
}

// Release, the new talk: the page that stood from the talk before is used up, and with it its time, and it
// is not back after the new talk.
func TestDockSceneANewTalkUsesThePageUp(t *testing.T) {
	for _, k := range dockKinds {
		h := newDockFrames(t, "jarvis", true)
		h.talk(k)
		h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
		h.run(150, frameDt, nil)
		if h.state() != dockStanding || !k.shown(h.s) {
			t.Fatalf("%s: %s, page %v, want it standing", k.name, h.state(), k.shown(h.s))
		}

		h.voice(voice.State{Phase: "listening"})
		s := h.frame(frameDt)
		if s.dock.out.Release != dockConsumed {
			t.Errorf("%s: the new talk released %v", k.name, s.dock.out.Release)
		}
		h.d.mu.Lock()
		armed, answer := k.armed(h.d), h.d.dock.answer
		h.d.mu.Unlock()
		if k.shown(s) || s.phase != "listening" || armed || answer.kind != "" {
			t.Errorf("%s: after the release: page %v, phase %q, page's time %v, answer %q", k.name, k.shown(s), s.phase, armed, answer.kind)
		}
		h.run(30, frameDt, func(s scene) {
			if k.shown(s) {
				t.Fatalf("%s: the old page is back in the new talk", k.name)
			}
		})
		h.voice(voice.State{Phase: "idle", Heard: "thanks", Reply: "You are welcome."})
		h.run(200, frameDt, func(s scene) {
			if k.shown(s) {
				t.Fatalf("%s: the old page came back after the new talk", k.name)
			}
		})
	}
}

// A request that fails while a page is up, and one that fails with the page of the talk before standing:
// the page is put away and what it armed, and the reason is the turn screen's to say.
func TestDockSceneFailedDropsThePage(t *testing.T) {
	for _, k := range dockKinds {
		h := newDockFrames(t, "jarvis", true)
		h.talk(k)
		h.voice(voice.State{Phase: "idle", Heard: h.heard, Failed: voice.FailedTimeout})
		s := h.frame(frameDt)
		if s.dock.out.Release != dockDropped {
			t.Errorf("%s: a failure released %v", k.name, s.dock.out.Release)
		}
		h.d.mu.Lock()
		armed, answer, weatherArmed := k.armed(h.d), h.d.dock.answer, h.d.weatherArmed
		h.d.mu.Unlock()
		if k.shown(s) || armed || weatherArmed || answer.kind != "" {
			t.Errorf("%s: page %v, its time %v, armed %v, answer %q: not put away", k.name, k.shown(s), armed, weatherArmed, answer.kind)
		}
		if s.phase != "lingering" || s.failed == "" || s.eq == nil {
			t.Errorf("%s: the failure is not the turn screen's: phase %q, failed %q", k.name, s.phase, s.failed)
		}
		h.run(120, frameDt, func(s scene) {
			if k.shown(s) || s.failed == "" {
				t.Fatalf("%s: %v on: page %v, failed %q", k.name, h.now, k.shown(s), s.failed)
			}
		})
	}

	// With the page standing from the talk before.
	h := newDockFrames(t, "jarvis", true)
	k := dockKinds[0]
	h.talk(k)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
	h.run(150, frameDt, nil)
	h.voice(voice.State{Phase: "listening"})
	h.run(10, frameDt, nil)
	h.voice(voice.State{Phase: "idle", Heard: "and tomorrow", Failed: voice.FailedTimeout})
	h.run(int(turnGap/frameDt)+20, frameDt, func(s scene) {
		if k.shown(s) {
			t.Fatalf("a failed request with the old page standing shows the page")
		}
	})
	if h.s.failed == "" || h.s.phase != "lingering" {
		t.Errorf("the failure is not there to read: phase %q failed %q", h.s.phase, h.s.failed)
	}
}

// A page the machine asked the canvas for and that is not drawn in time is given up: the answer is
// forgotten, the dock never docks to it, and the page comes as it does without a dock.
func TestDockSceneAPageThatIsNeverDrawnIsGivenUp(t *testing.T) {
	answerPainters["slow"] = func(d *Display, a answerRef) answerPainter {
		return &slowAnswer{weatherAnswer{d: d, a: a}}
	}
	t.Cleanup(func() { delete(answerPainters, "slow") })

	h := newDockFrames(t, "jarvis", true)
	h.voice(voice.State{Phase: "listening"})
	h.run(5, frameDt, nil)
	h.d.mu.Lock()
	h.d.dock.answer = answerRef{kind: "slow", at: h.now}
	h.d.weatherUntil = h.now.Add(time.Hour)
	h.d.mu.Unlock()
	h.voice(voice.State{Phase: "replying", Heard: "hello", Reply: "Hi.", Audio: true})
	gone := false
	h.run(int((dockDrawTimeout+time.Second)/frameDt), frameDt, func(s scene) {
		if s.dock.page != "" {
			t.Fatalf("%v: docked to a page that is not drawn", h.now)
		}
		h.d.mu.Lock()
		kind := h.d.dock.answer.kind
		h.d.mu.Unlock()
		if kind == "" && !gone {
			gone = true
			if waited := h.now.Sub(time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)); waited < dockDrawTimeout {
				t.Errorf("given up after %v, before the %v it is given", waited, dockDrawTimeout)
			}
		}
	})
	if !gone {
		t.Error("the page was never given up")
	}
	if h.state() != dockFull || h.s.dock.out.Page != "" {
		t.Errorf("%s with the page %q, want the ring full and no page", h.state(), h.s.dock.out.Page)
	}
}

// slowAnswer is a page that never comes to be ready.
type slowAnswer struct{ weatherAnswer }

func (*slowAnswer) Ready(time.Time) bool { return false }

// A page opened by hand is not an answer: the dock neither holds its time nor docks to it, and the turn
// screen goes over it as it does without the dock.
func TestDockSceneAPageOpenedByHandIsNotTheDocks(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	h.d.mu.Lock()
	h.d.weatherUntil = h.now.Add(weatherShow)
	until := h.d.weatherUntil
	h.d.mu.Unlock()
	h.voice(voice.State{Phase: "listening"})
	h.run(25, frameDt, nil)
	h.voice(voice.State{Phase: "replying", Heard: "hello", Reply: "Hi.", Audio: true})
	h.run(80, frameDt, func(s scene) {
		if s.showWeather || s.dock.page != "" || s.phase != "replying" {
			t.Fatalf("a page opened by hand under the talk: weather %v, dock page %q, phase %q", s.showWeather, s.dock.page, s.phase)
		}
	})
	h.d.mu.Lock()
	got, answer := h.d.weatherUntil, h.d.dock.answer
	h.d.mu.Unlock()
	if !got.Equal(until) || answer.kind != "" {
		t.Errorf("the dock touched a page it was not asked for: until %v, was %v, answer %q", got, until, answer.kind)
	}
	if h.state() != dockFull {
		t.Errorf("%s", h.state())
	}
}

// What the dock leaves the turn to when something that no turn's light goes over comes up: the machine
// is out from the next frame, and the scene's phase is the turn's.
func TestDockSceneBlockedCutsTheDock(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	h.talk(dockKinds[0])
	h.s.showSheet = true
	h.d.dockSeen(&h.s) // the frame that had the settings up
	s := h.frame(frameDt)
	if s.dock.out.State != dockNone || s.dock.page != "" || s.phase != "replying" {
		t.Errorf("settings up: %+v, phase %q, page %q", s.dock.out.State, s.phase, s.dock.page)
	}
	h.d.mu.Lock()
	pageUp := h.d.dock.pageUp
	h.d.mu.Unlock()
	if pageUp || dockHolds.Load() {
		t.Error("the dock holds a page that is covered")
	}
	// A frame that has it no longer: the dock is back in, the page is wanted still, and docks again.
	h.d.dockSeen(&h.s)
	h.s.showSheet = false
	h.d.dockSeen(&h.s)
	h.run(80, frameDt, nil)
	if h.state() != dockDocked {
		t.Errorf("after the settings: %s", h.state())
	}
}

// Whatever it is that is not the Jarvis ring on the GPU, the scene is what it was before the dock:
// the same turn phase, the same words, the same pages up at the same moments, and the pages' times
// untouched; the dock does nothing. The talk is a weather question, a follow-up, a calendar, a failure.
func TestDockSceneOtherLooksAreUnchanged(t *testing.T) {
	type shot struct {
		phase, heard, reply, failed string
		weather, radar, calendar    bool
		eq                          bool
		cue                         string
		wUntil, cUntil              time.Time
		armed                       bool
	}
	take := func(h *dockFrames, s scene) shot {
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		return shot{s.phase, s.heard, s.reply, s.failed, s.showWeather, s.showRadar, s.showCalendar, s.eq != nil, s.cue,
			h.d.weatherUntil, h.d.calUntil, h.d.weatherArmed}
	}
	script := func(h *dockFrames) (shots []shot) {
		do := func(n int, dt time.Duration) {
			for range n {
				s := h.frame(dt)
				shots = append(shots, take(h, s))
				// The page's rule as it was before the dock.
				h.d.mu.Lock()
				want := pageOwns(s.phase, h.now, h.d.weatherUntil, turnGapLeft(h.now, h.d.viewAt))
				h.d.mu.Unlock()
				if s.showWeather != want {
					h.t.Fatalf("%v: the forecast is up %v, the rule says %v", h.now, s.showWeather, want)
				}
				if h.state() != dockNone && !h.noDock {
					h.t.Fatalf("%v: the dock is %s", h.now, h.state())
				}
			}
		}
		h.voice(voice.State{Phase: "listening"})
		do(20, frameDt)
		h.voice(voice.State{Phase: "thinking", Heard: h.heard})
		do(20, frameDt)
		h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
		do(50, frameDt)
		h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
		do(3, 10*time.Millisecond)
		h.voice(voice.State{Phase: "listening", Heard: h.heard, Reply: "Rain tonight."})
		do(20, frameDt)
		h.voice(voice.State{Phase: "idle", Heard: "yes", Reply: "Done."})
		do(100, 50*time.Millisecond)
		do(40, time.Second)
		h.voice(voice.State{Phase: "listening"})
		do(10, frameDt)
		h.d.mu.Lock()
		h.d.calUntil, h.d.calMonth = h.now.Add(calendarShow), firstOfMonth(h.now)
		h.d.mu.Unlock()
		h.d.dockAsked("calendar", true)
		h.voice(voice.State{Phase: "replying", Heard: "my calendar", Reply: "Here.", Audio: true})
		do(40, frameDt)
		h.voice(voice.State{Phase: "idle", Heard: "my calendar", Reply: "Here."})
		do(60, 100*time.Millisecond)
		h.voice(voice.State{Phase: "listening"})
		do(10, frameDt)
		h.voice(voice.State{Phase: "idle", Heard: "x", Failed: voice.FailedTimeout})
		do(60, 100*time.Millisecond)
		return shots
	}
	for _, c := range []struct {
		name  string
		style string
		gpu   bool
	}{
		{"classic", "", true}, {"bars", "equalizer", true}, {"orb", "orb", true}, {"cue light", "cue", true},
		{"cue and captions", "captions", true}, {"jarvis with no GPU", "jarvis", false}, {"classic with no GPU", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			with, without := newDockFrames(t, c.style, c.gpu), newDockFrames(t, c.style, c.gpu)
			without.noDock = true
			got, want := script(with), script(without)
			if len(got) != len(want) {
				t.Fatalf("%d frames, %d", len(got), len(want))
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("frame %d: with the dock %+v, without %+v", i, got[i], want[i])
				}
			}
			with.d.mu.Lock()
			defer with.d.mu.Unlock()
			if with.d.dock.pageUp || with.d.dock.holds || dockHolds.Load() {
				t.Error("the dock holds a page")
			}
		})
	}

	// The same script on the Jarvis ring with the GPU is not the same frames: the test above is not
	// passing for a script that never reaches the dock.
	t.Run("jarvis with the GPU differs", func(t *testing.T) {
		with, without := newDockFrames(t, "jarvis", true), newDockFrames(t, "jarvis", true)
		without.noDock = true
		var differs int
		w, wo := script2(with), script2(without)
		for i := range w {
			if w[i] != wo[i] {
				differs++
			}
		}
		if differs < 20 {
			t.Errorf("%d of %d frames differ with the dock on", differs, len(w))
		}
	})
}

// script2 is a weather talk's first part as the page flags see it, for comparing frames with and without
// the dock where it is on.
func script2(h *dockFrames) (flags [][3]bool) {
	h.voice(voice.State{Phase: "listening"})
	h.run(10, frameDt, nil)
	h.voice(voice.State{Phase: "thinking", Heard: dockAsk})
	h.run(10, frameDt, nil)
	h.voice(voice.State{Phase: "replying", Heard: dockAsk, Reply: "Rain tonight.", Audio: true})
	h.run(60, frameDt, func(s scene) { flags = append(flags, [3]bool{s.showWeather, s.eq != nil, s.phase == "idle"}) })
	return flags
}

// ... and with the Jarvis ring on the GPU the same script does change, which keeps the test above from
// passing for a script that never reaches the dock.
func TestDockSceneTheScriptReachesTheDockWhereItIsOn(t *testing.T) {
	h := newDockFrames(t, "jarvis", true)
	h.talk(dockKinds[0])
	if h.state() != dockDocked {
		t.Fatalf("%s", h.state())
	}
}

// The renderer: the ring over a page the dock holds is drawn on the page, from the GPU as an overlay and
// on the cores where there is none; with no ring in the scene nothing is added to the page.
func TestDockRingOverThePage(t *testing.T) {
	const w, hgt = 960, 480
	page := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, hgt))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 40, 30, 20, 255
		}
		return img
	}
	count := func(a, b *image.RGBA) (n int) {
		for i := range a.Pix {
			if a.Pix[i] != b.Pix[i] {
				n++
			}
		}
		return n
	}
	at := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	ring := &eqView{style: "jarvis", phase: "replying", level: make([]float64, eqBands), peak: make([]float64, eqBands)}
	useTurnStyle(t, "jarvis")

	fxOverlayBegin(false)
	t.Cleanup(func() { fxOverlayBegin(false) })
	none, with := page(), page()
	newRenderer(none).dockRing(scene{now: at, phase: "idle"})
	if n := count(none, page()); n != 0 {
		t.Errorf("no ring in the scene and %d bytes drawn", n)
	}
	newRenderer(with).dockRing(scene{now: at, phase: "idle", dock: dockView{ring: ring}})
	if count(with, page()) == 0 {
		t.Error("the ring was not drawn on the cores")
	}

	fxOverlayBegin(true)
	gpuPage := page()
	newRenderer(gpuPage).dockRing(scene{now: at, phase: "idle", dock: dockView{ring: ring}})
	if fxOverlayTake() == nil {
		t.Error("the GPU was not asked for the ring")
	}

	// The frame draws it: a page with the ring in its scene is not the page without.
	fxOverlayBegin(false)
	plain, ringed := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)), image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	newRenderer(plain).draw(scene{now: at, phase: "idle", showWeather: true})
	newRenderer(ringed).draw(scene{now: at, phase: "idle", showWeather: true, dock: dockView{ring: ring}})
	if count(plain, ringed) == 0 {
		t.Error("draw() puts no ring over the page")
	}

	// Not over a page nothing goes over.
	fxOverlayBegin(true)
	blocked := page()
	newRenderer(blocked).dockRing(scene{now: at, phase: "idle", showSheet: true, dock: dockView{ring: ring}})
	if fxOverlayTake() != nil || count(blocked, page()) != 0 {
		t.Error("a ring over the settings")
	}
}

// The table of pages an answer can bring: the display's own, nothing of an add-on's yet.
func TestAnswerPaintersTable(t *testing.T) {
	var kinds []string
	for k := range answerPainters {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"calendar", "custom", "radar", "weather"}) {
		t.Fatalf("pages in the table: %v", kinds)
	}
	d := &Display{}
	now := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	gens := map[uint64]string{}
	for _, a := range []answerRef{{kind: "weather"}, {kind: "radar"}, {kind: "calendar"}, {kind: "custom", owner: "notes"}, {kind: "custom", owner: "maps"}} {
		p := answerPainters[a.kind](d, a)
		if !p.Ready(now) || p.Hit(image.Pt(1, 1)) || p.Up(now) {
			t.Errorf("%s: ready %v, hit %v, up %v of a page nobody asked for", a.want(), p.Ready(now), p.Hit(image.Pt(1, 1)), p.Up(now))
		}
		if p.Gen() != answerPainters[a.kind](d, a).Gen() {
			t.Errorf("%s: the same page has two generations", a.want())
		}
		if other, dup := gens[p.Gen()]; dup {
			t.Errorf("%s and %s are one page to the canvas", a.want(), other)
		}
		gens[p.Gen()] = a.want()
	}
	if got := (answerRef{kind: "custom", owner: "notes"}).want(); got != "custom:notes" {
		t.Errorf("custom page named %q", got)
	}

	// Each of them is drawn, on the room it is given.
	useTurnStyle(t, "jarvis")
	for _, a := range []answerRef{{kind: "weather"}, {kind: "radar"}, {kind: "calendar"}} {
		img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
		r := newRenderer(img)
		s := scene{now: now, phase: "idle", showWeather: a.kind != "calendar", showRadar: a.kind == "radar", showCalendar: a.kind == "calendar"}
		s.cal = calendarView{month: firstOfMonth(now), now: now, loaded: true}
		answerPainters[a.kind](d, a).Draw(r, s, img.Rect, image.Rect(img.Rect.Max.X-120, 20, img.Rect.Max.X, 140))
		flat := true
		for i := 4; i < len(img.Pix) && flat; i += 4 {
			flat = img.Pix[i] == img.Pix[0] && img.Pix[i+1] == img.Pix[1] && img.Pix[i+2] == img.Pix[2]
		}
		if flat {
			t.Errorf("%s: nothing was drawn", a.kind)
		}
	}
}

// A page that is brought by the voice assistant, or by a question about the weather, is an answer; a
// custom screen is one with its id; a page that is not one, or did not come up, is not.
func TestDockAskedPages(t *testing.T) {
	fakeScreens(t)
	useTurnStyle(t, "jarvis")
	d := &Display{poke: make(chan struct{}, 1)}
	for _, c := range []struct {
		page string
		want answerRef
	}{
		{"weather", answerRef{kind: "weather"}}, {"radar", answerRef{kind: "radar"}}, {"notes", answerRef{kind: "custom", owner: "notes"}},
	} {
		d.dock.answer = answerRef{}
		if !d.showPage(c.page) {
			t.Fatalf("%s did not come up", c.page)
		}
		if got := d.dock.answer; got.kind != c.want.kind || got.owner != c.want.owner || got.at.IsZero() {
			t.Errorf("%s: asked for %+v, want %+v", c.page, got, c.want)
		}
	}
	d.dock.answer = answerRef{}
	if d.showPage("nowhere") || d.dock.answer.kind != "" {
		t.Errorf("a page that is none is asked for: %+v", d.dock.answer)
	}
	d.dock.answer = answerRef{}
	d.changed(voice.State{Phase: "thinking", Heard: "show me the radar for rain"})
	if got := d.dock.answer.kind; got != "radar" {
		t.Errorf("a question about the radar asked for %q", got)
	}
	d.dock.answer = answerRef{}
	d.changed(voice.State{Phase: "thinking", Heard: "what is the weather like"})
	if got := d.dock.answer.kind; got != "weather" {
		t.Errorf("a question about the weather asked for %q", got)
	}
	d.dock.answer = answerRef{}
	d.changed(voice.State{Phase: "thinking", Heard: "what time is it"})
	if got := d.dock.answer.kind; got != "" {
		t.Errorf("a question about the time asked for %q", got)
	}
}

// The cue turn screens keep their list: the light goes over what it did, and over none of what it did
// not, whatever turnLightBlocked says is the list for the dock.
func TestCueOverAndTurnLightBlockedAgree(t *testing.T) {
	cue := func(f func(*scene)) (bool, bool) {
		s := scene{phase: "idle", cue: "replying"}
		f(&s)
		return cueOver(s)
	}
	blockers := map[string]func(*scene){
		"call": func(s *scene) { s.call.Phase = 1 }, "pin": func(s *scene) { s.pin.open = true },
		"setup": func(s *scene) { s.setupAsking = true }, "video ask": func(s *scene) { s.showVideoAsk = true },
		"wifi": func(s *scene) { s.showWifi = true }, "sheet": func(s *scene) { s.showSheet = true },
		"camera": func(s *scene) { s.showCamera = true }, "drawer": func(s *scene) { s.showDrawer = true },
		"alert": func(s *scene) { s.showAlert = true }, "recording": func(s *scene) { s.announceRecording = true },
	}
	for name, f := range blockers {
		s := scene{}
		f(&s)
		if !turnLightBlocked(s) {
			t.Errorf("%s: not blocked", name)
		}
		if light, words := cue(f); light || words {
			t.Errorf("%s: the cue's light %v words %v over it", name, light, words)
		}
	}
	// The answer pages are the cue's to keep the light off, and the dock's to take.
	for name, f := range map[string]func(*scene){
		"weather": func(s *scene) { s.showWeather = true }, "radar": func(s *scene) { s.showRadar = true },
		"calendar": func(s *scene) { s.showCalendar = true },
	} {
		s := scene{}
		f(&s)
		if turnLightBlocked(s) {
			t.Errorf("%s: blocked for the dock", name)
		}
		if light, words := cue(f); light || words {
			t.Errorf("%s: the cue's light %v words %v over it", name, light, words)
		}
	}
	if light, words := cue(func(*scene) {}); !light || !words {
		t.Errorf("a plain page under a cue: light %v words %v", light, words)
	}
}
