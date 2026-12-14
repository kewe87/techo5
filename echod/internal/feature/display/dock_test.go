//go:build !dot && !spot

package display

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// dockRig plays a talk through a dockMachine on a clock of its own: the time is whatever the test has
// moved it to, and the voice's gap is turnGapLeft's, from when the test last changed the state. The
// canvas follows the page the machine asks for, one step late, as the display's drawing will; and a page
// the machine released is put away, as the display will, in the same step.
type dockRig struct {
	t      *testing.T
	m      dockMachine
	now    time.Time
	viewAt time.Time
	in     dockIn
	out    dockOut
	trace  []string // the states it has been in, in order
	noDraw bool     // the canvas is never drawn: a page that cannot be drawn
}

func newDockRig(t *testing.T) *dockRig {
	t.Helper()
	useTurnStyle(t, "jarvis")
	r := &dockRig{t: t, now: time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)}
	r.viewAt = r.now.Add(-time.Hour)
	r.in = dockIn{Enabled: true, GPU: true, Phase: "idle"}
	return r
}

// say is the voice's state changing now.
func (r *dockRig) say(phase string) {
	r.in.Phase, r.viewAt = phase, r.now
}

// sound is the first sound of the answer reaching the speaker, now.
func (r *dockRig) sound() {
	r.in.Audio, r.viewAt = true, r.now
}

func (r *dockRig) step(d time.Duration) dockOut {
	r.t.Helper()
	prev := r.out
	r.now = r.now.Add(d)
	r.in.GapLeft = turnGapLeft(r.now, r.viewAt)
	r.in.Drawn = prev.Page
	if r.noDraw {
		r.in.Drawn = ""
	}
	r.out = r.m.Step(r.now, r.in)
	if msg := dockInvariants(prev, r.out, r.in); msg != "" {
		r.t.Errorf("at %v: %s\nbefore %+v\nafter  %+v", r.now.Sub(time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)), msg, prev, r.out)
	}
	if r.out.Release != dockKeep {
		r.in.Want = ""
	}
	if n := len(r.trace); n == 0 || r.trace[n-1] != r.out.State {
		r.trace = append(r.trace, r.out.State)
	}
	return r.out
}

// run is d of time in steps of a frame.
func (r *dockRig) run(d time.Duration) dockOut {
	r.t.Helper()
	for d > 0 {
		s := min(d, 16*time.Millisecond)
		r.step(s)
		d -= s
	}
	return r.out
}

// until runs on a frame at a time until the machine is in state, for at most limit.
func (r *dockRig) until(state string, limit time.Duration) bool {
	r.t.Helper()
	for end := r.now.Add(limit); r.now.Before(end); {
		if r.step(16 * time.Millisecond); r.out.State == state {
			return true
		}
	}
	return false
}

func (r *dockRig) wantState(what, state string) {
	r.t.Helper()
	if r.out.State != state {
		r.t.Errorf("%s: %s, want %s (%+v)", what, r.out.State, state, r.out)
	}
}

func (r *dockRig) wantTrace(want ...string) {
	r.t.Helper()
	if !slices.Equal(r.trace, want) {
		r.t.Errorf("the states went %v, want %v", r.trace, want)
	}
}

// docked is a talk with the forecast up in the corner behind the ring, and the device still replying.
func (r *dockRig) docked() {
	r.t.Helper()
	r.say("listening")
	r.run(400 * time.Millisecond)
	r.say("thinking")
	r.in.Want = "weather"
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	r.run(900 * time.Millisecond)
	r.wantState("getting docked", dockDocked)
}

var dockStates = []string{dockNone, dockFull, dockDocking, dockDocked, dockFading, dockUndocking, dockStanding}

// dockInvariants is what is true of every step of the machine, whatever it was told, as a message, or
// empty.
func dockInvariants(prev, out dockOut, in dockIn) string {
	if !slices.Contains(dockStates, out.State) {
		return "a state that is none of the names: " + out.State
	}
	if out.Overlay != (out.State != dockNone && out.State != dockStanding) {
		return "the overlay does not go with the state"
	}
	if out.State == dockNone && (out.Page != "" || out.K != 0 || out.F != 0) {
		return "a machine that is out holds a page or a spring"
	}
	// The microphones are open: the ring is on the screen, all there, whatever the dock is doing.
	// (In the layout "command" a ring that comes from rest is lit from its rest's light up: it is on the
	// screen all the time, and nowhere dimmer than the ring at rest.)
	lit := 0.99
	if in.Rest {
		lit = dockRestF - 1e-9
	}
	if out.Active && in.Enabled && !in.Blocked && (!out.Overlay || out.F < lit) {
		return fmt.Sprintf("a talk is on and the ring is not all there: overlay %v, f %.3f", out.Overlay, out.F)
	}
	if out.Rest < 0 || out.Rest > 1 || (out.Rest > 0 && !in.Rest) {
		return fmt.Sprintf("the ring is %.3f of the way to rest, in a layout %v", out.Rest, in.Rest)
	}
	if out.State == dockStanding && !(out.F <= dockGone && out.Rest == 0) && !(out.F == dockRestF && out.Rest == 1) {
		return fmt.Sprintf("it stands with a ring that is neither out nor at rest: f %.3f, rest %.3f", out.F, out.Rest)
	}
	if !out.Overlay {
		return ""
	}
	for _, x := range []float64{out.K, out.F, out.PV} {
		if x < -0.06 || x > 1.06 {
			return fmt.Sprintf("a spring is at %.3f, outside 0..1 by more than a turn round can take it", x)
		}
	}
	// Never the wrong page: the canvas is only changed while none of the page shows.
	if out.Page != prev.Page && out.Reveal > dockSwapAt+1e-12 {
		return fmt.Sprintf("the page went from %q to %q with %.3f of it showing", prev.Page, out.Page, out.Reveal)
	}
	if !prev.Overlay && out.Reveal > dockSwapAt+1e-12 && prev.State != dockStanding && out.Page != "" {
		return fmt.Sprintf("the machine came in with %.3f of a page showing and no page standing", out.Reveal)
	}
	if prev.State == "" || prev.State == dockNone || out.At.Before(prev.At) {
		return ""
	}
	// The way is the same through every change of mind: where each spring is, and how fast it goes, is
	// where the last request's spring had it.
	dt := out.At.Sub(prev.At).Seconds()
	for i, name := range []string{"k", "f", "pv"} {
		p := prev.Springs[i]
		x, v := p.At(dt)
		switch {
		case math.Abs(x-p.Target) < dockSnap:
			continue // it has come to rest on its target by now
		case i == 1 && out.Active && !prev.Active:
			continue // the microphones have opened: the ring is lit at once
		case i == 2 && out.Page != prev.Page:
			continue // a page changed under nothing: nothing to dip
		}
		if q := out.Springs[i]; math.Abs(q.X0-x) > 1e-9 || math.Abs(q.V0-v) > 1e-6 {
			return fmt.Sprintf("%s jumped: %.9f at %.6f/s becomes %.9f at %.6f/s", name, x, v, q.X0, q.V0)
		}
	}
	return ""
}

// A8 (1): a question, a page, the answer: the ring goes into the corner as the sound of the answer
// starts, stays there while the talk lasts, goes out when it is over, and the page stands.
func TestDockATalkWithAPage(t *testing.T) {
	r := newDockRig(t)
	r.say("listening")
	r.run(400 * time.Millisecond)
	r.wantState("listening", dockFull)

	r.say("thinking")
	r.in.Want = "weather"
	r.run(500 * time.Millisecond)
	if o := r.out; o.State != dockFull || o.Page != "weather" || o.Reveal != 0 || o.K != 0 || o.F != 1 {
		t.Errorf("the page asked for while it thinks is laid and not shown: %+v", o)
	}

	r.say("replying")
	r.run(300 * time.Millisecond)
	r.wantState("replying, no sound yet", dockFull)

	r.sound()
	r.run(16 * time.Millisecond)
	r.wantState("the first sound", dockDocking)
	r.run(900 * time.Millisecond)
	r.wantState("some time after", dockDocked)
	if r.out.K != 1 || r.out.Reveal != 1 || r.out.F != 1 || !r.out.HoldsPage {
		t.Errorf("docked: %+v", r.out)
	}

	r.say("idle")
	r.run(200 * time.Millisecond)
	r.wantState("an idle inside the gap", dockDocked)
	r.run(1200 * time.Millisecond)
	r.wantState("the talk over", dockStanding)
	if r.out.Overlay || r.out.Page != "weather" || r.out.K != 1 || r.out.F != 0 {
		t.Errorf("the page stands alone: %+v", r.out)
	}

	r.in.Want = "" // the page's time is up, or somebody put it away
	r.run(16 * time.Millisecond)
	r.wantState("the page gone", dockNone)
	r.wantTrace(dockFull, dockDocking, dockDocked, dockFading, dockStanding, dockNone)
}

// The answer with no sound waits 700 ms and docks anyway; one that has sound does not wait.
func TestDockAnAnswerWithNoSoundDocksAfter700ms(t *testing.T) {
	r := newDockRig(t)
	r.say("thinking")
	r.in.Want = "calendar"
	r.run(300 * time.Millisecond)
	r.say("replying")
	start := r.now
	if !r.until(dockDocking, 2*time.Second) {
		t.Fatal("an answer with no sound never docked")
	}
	if wait := r.now.Sub(start); wait < dockNoTone || wait > dockNoTone+40*time.Millisecond {
		t.Errorf("docked %v into the answer, want %v", wait, dockNoTone)
	}
}

// A page that has not been drawn is not docked to, whatever the voice does.
func TestDockWaitsForThePageToBeDrawn(t *testing.T) {
	r := newDockRig(t)
	r.noDraw = true
	r.say("thinking")
	r.in.Want = "weather"
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	r.run(2 * time.Second)
	r.wantState("a page that is not drawn", dockFull)
	r.noDraw = false
	r.run(100 * time.Millisecond)
	r.wantState("drawn", dockDocking)
}

// No page: the ring is the turn's, and goes out when the talk is over; there is nothing to dock to.
func TestDockATalkWithNoPageNeverDocks(t *testing.T) {
	r := newDockRig(t)
	r.say("listening")
	r.run(300 * time.Millisecond)
	r.say("thinking")
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	r.run(time.Second)
	if r.out.K != 0 {
		t.Errorf("k = %v with no page", r.out.K)
	}
	r.say("idle")
	r.run(2 * time.Second)
	r.wantTrace(dockFull, dockFading, dockNone)
}

// The page comes after the talk is over, when what the device did was done in silence: the ring goes
// into the corner and out at the same time.
func TestDockAPageForASilentActionDocksAndFades(t *testing.T) {
	r := newDockRig(t)
	r.say("listening")
	r.run(300 * time.Millisecond)
	r.say("thinking")
	r.in.Want = "calendar"
	r.run(300 * time.Millisecond)
	r.say("idle")
	if !r.until(dockDocking, 2*time.Second) {
		t.Fatalf("the page never came: %v", r.trace)
	}
	r.run(150 * time.Millisecond)
	if r.out.K < 0.5 || r.out.F > 0.5 {
		t.Errorf("part of the way: k %.2f f %.2f, want the ring on its way in and on its way out", r.out.K, r.out.F)
	}
	r.run(2 * time.Second)
	r.wantState("later", dockStanding)
	if slices.Contains(r.trace, dockDocked) {
		t.Errorf("it was docked: %v", r.trace)
	}
}

// A8 (2): the idle between a turn and the follow-up that opens 30 to 50 ms after it changes no target.
func TestDockTheGapBetweenFollowUpsChangesNoTarget(t *testing.T) {
	for _, gap := range []time.Duration{30, 40, 50} {
		gap *= time.Millisecond
		r := newDockRig(t)
		r.docked()
		r.say("idle")
		for left := gap; left > 0; left -= 10 * time.Millisecond {
			r.step(10 * time.Millisecond)
			if o := r.out; o.State != dockDocked || !o.Active || o.Springs[0].Target != 1 || o.Springs[1].Target != 1 {
				t.Fatalf("%v gap: %+v", gap, o)
			}
		}
		r.say("listening")
		r.run(100 * time.Millisecond)
		r.wantState("the follow-up", dockDocked)
		r.wantTrace(dockFull, dockDocking, dockDocked)
	}

	// A gap that is the end of the talk is not bridged for ever.
	r := newDockRig(t)
	r.docked()
	r.say("idle")
	r.run(turnGap + 50*time.Millisecond)
	if r.out.Active || r.out.Springs[1].Target != 0 {
		t.Errorf("%v after the last change of state: %+v", turnGap+50*time.Millisecond, r.out)
	}
}

// A8 (3): a new talk, with the page of the last still up, uses the page up and the ring comes back out
// of the corner.
func TestDockANewTalkFromStandingUsesThePageUp(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.say("idle")
	r.run(2500 * time.Millisecond)
	r.wantState("the page alone", dockStanding)
	r.in.Want = "weather" // still up on the display's side

	r.say("listening")
	o := r.step(16 * time.Millisecond)
	if o.Release != dockConsumed {
		t.Errorf("the new talk did not use the page up: release %v", o.Release)
	}
	if o.State != dockUndocking || !o.Overlay || o.F != 1 || o.Page != "weather" || o.Swap {
		t.Errorf("the ring is to come out of the corner over the page: %+v", o)
	}
	if o.Reveal < 0.9 {
		t.Errorf("the page is on screen when the ring starts to grow: reveal %v", o.Reveal)
	}
	r.run(800 * time.Millisecond)
	r.wantState("back", dockFull)
	if r.out.Page != "" || r.out.K != 0 {
		t.Errorf("back in the middle: %+v", r.out)
	}
	r.run(2 * time.Second)
	r.wantState("nothing wanted", dockFull)
	r.wantTrace(dockFull, dockDocking, dockDocked, dockFading, dockStanding, dockUndocking, dockFull)
}

// With no machine, the page of the talk before is used up too, and nothing slides.
func TestDockANewTalkUsesUpAPageWhenTheMachineWasOut(t *testing.T) {
	r := newDockRig(t)
	r.in.Want = "radar" // up under the display's own way
	r.run(100 * time.Millisecond)
	r.say("listening")
	o := r.step(16 * time.Millisecond)
	if o.Release != dockConsumed || o.State != dockFull || o.Page != "" {
		t.Errorf("%+v", o)
	}
	r.run(2 * time.Second)
	r.wantState("the page is not back", dockFull)
}

// A8 (4): listening again right after the answer, with the page up, is the same talk: the ring stays
// small in the corner. Also when the ring has begun to go out, and when it is out.
func TestDockFollowUpListeningStaysSmall(t *testing.T) {
	for _, c := range []struct {
		name  string
		after time.Duration // after the talk is over (the gap bridged)
	}{
		{"as the ring starts to go", 100 * time.Millisecond},
		{"half way out", 250 * time.Millisecond},
		{"the ring gone, the page alone", 600 * time.Millisecond},
		{"just inside the follow-up time", dockFollow - 60*time.Millisecond},
	} {
		r := newDockRig(t)
		r.docked()
		r.say("idle")
		r.run(turnGap + c.after)
		fell := r.out.F
		r.say("listening")
		o := r.step(16 * time.Millisecond)
		if o.State != dockDocked || o.K != 1 || o.F != 1 || o.Release != dockKeep || !o.Overlay {
			t.Errorf("%s (f was %.2f): listening again: %+v", c.name, fell, o)
		}
		r.run(time.Second)
		r.wantState(c.name+": a second on", dockDocked)
	}
}

// Past the follow-up time it is a new talk.
func TestDockListeningAfterTheFollowUpTimeIsANewTalk(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.say("idle")
	r.run(turnGap + dockFollow + 20*time.Millisecond)
	r.in.Want = "weather"
	r.say("listening")
	if o := r.step(16 * time.Millisecond); o.State != dockUndocking || o.Release != dockConsumed {
		t.Errorf("%+v", o)
	}
}

// A8 (5): a request that fails while the page is up: the page is put away and the ring comes back out
// to say so, in the middle, and the machine hands it to the turn screen's way.
func TestDockFailedDropsThePage(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.in.Failed = true
	r.say("idle")
	o := r.step(16 * time.Millisecond)
	if o.Release != dockDropped || o.State != dockUndocking {
		t.Errorf("a failure: release %v, %+v", o.Release, o)
	}
	var swapped bool
	for range 60 {
		o = r.step(16 * time.Millisecond)
		if o.State == dockNone {
			break
		}
		if o.F < 0.99 {
			t.Errorf("the ring went out under a failure: f %.2f", o.F)
		}
		if o.Swap && o.Page == "" {
			swapped = true
		}
	}
	if !swapped {
		t.Error("the page was not taken out of the canvas")
	}
	r.wantTrace(dockFull, dockDocking, dockDocked, dockUndocking, dockNone)
	r.run(time.Second)
	r.wantState("the turn screen's own way", dockNone)
}

// A failure with no page: nothing to put away, and nothing for the machine to do but hand the screen on.
func TestDockFailedWithNoPageHandsOver(t *testing.T) {
	r := newDockRig(t)
	r.say("listening")
	r.run(300 * time.Millisecond)
	r.in.Failed = true
	r.say("idle")
	o := r.step(16 * time.Millisecond)
	if o.Release != dockKeep {
		t.Errorf("release %v with nothing up", o.Release)
	}
	r.run(2 * time.Second)
	r.wantTrace(dockFull, dockNone)
}

// A8 (6): the page's time is not counted while the talk lasts, and counted again once it is over.
func TestDockHoldsThePagesTimeWhileTheTalkLasts(t *testing.T) {
	r := newDockRig(t)
	r.say("listening")
	r.run(100 * time.Millisecond)
	if r.out.HoldTimers {
		t.Error("held with no page wanted")
	}
	r.say("thinking")
	r.in.Want = "calendar"
	r.run(200 * time.Millisecond)
	if !r.out.HoldTimers {
		t.Error("not held while the page is staged")
	}
	r.say("replying")
	r.sound()
	r.run(time.Second)
	r.wantState("docked", dockDocked)
	if !r.out.HoldTimers {
		t.Error("not held while docked")
	}
	r.say("idle")
	r.run(100 * time.Millisecond)
	if !r.out.HoldTimers {
		t.Error("not held in the gap")
	}
	r.run(turnGap)
	if r.out.HoldTimers {
		t.Error("held after the talk is over")
	}
}

// A8 (7): the page changes while docked: the page goes out of the way, the canvas is changed, the page
// comes in; the ring does not move.
func TestDockAPageForAPageDips(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.in.Want = "radar"
	var swaps int
	lowest, still := 1.0, true
	for range 80 {
		o := r.step(16 * time.Millisecond)
		lowest = min(lowest, o.PV)
		still = still && o.K == 1 && o.F == 1
		if o.Swap {
			swaps++
			if o.Page != "radar" || o.Reveal > dockSwapAt {
				t.Errorf("swapped to %q with %.3f showing", o.Page, o.Reveal)
			}
		}
		if o.State != dockDocked {
			t.Fatalf("%v: left docked for %s", r.trace, o.State)
		}
	}
	if swaps != 1 {
		t.Errorf("the canvas changed %d times, want once", swaps)
	}
	if !still {
		t.Error("the ring moved")
	}
	if lowest > dockSwapAt {
		t.Errorf("the page only went down to %.2f", lowest)
	}
	if r.out.Page != "radar" || r.out.PV != 1 || r.out.Reveal != 1 {
		t.Errorf("after: %+v", r.out)
	}
}

// A page that is not drawn yet after the swap keeps the page out; the dip waits for it.
func TestDockTheDipWaitsForTheNewPage(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.in.Want = "radar"
	r.noDraw = true
	r.run(time.Second)
	if r.out.Page != "radar" || r.out.Reveal > dockSwapAt {
		t.Errorf("the new page is not drawn and shows: %+v", r.out)
	}
	r.noDraw = false
	r.run(time.Second)
	if r.out.Reveal != 1 {
		t.Errorf("the new page is drawn and does not show: %+v", r.out)
	}
}

// A8 (8): an alarm, a call: the machine is cut off at once, and nothing is slid; when it is over and the
// talk is on, the ring is back in the middle.
func TestDockBlockedCutsOffAtOnce(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.in.Blocked = true
	o := r.step(16 * time.Millisecond)
	if o.State != dockNone || o.Overlay || o.K != 0 || o.F != 0 || o.PV != 0 || o.Page != "" {
		t.Errorf("blocked: %+v", o)
	}
	r.run(time.Second)
	r.wantState("blocked for a second", dockNone)
	r.in.Blocked = false
	r.in.Want = "" // the page was put away meanwhile
	o = r.step(16 * time.Millisecond)
	if o.State != dockFull || o.K != 0 || o.F != 1 || o.Release != dockKeep {
		t.Errorf("unblocked in the same talk: %+v", o)
	}
}

// Not the Jarvis ring, or a dark panel: not the machine's.
func TestDockOnlyForTheJarvisRing(t *testing.T) {
	r := newDockRig(t)
	r.in.Enabled = false
	r.say("listening")
	r.run(time.Second)
	r.wantState("another turn screen", dockNone)
	r.in.Enabled = true
	r.step(16 * time.Millisecond)
	r.wantState("the Jarvis ring, listening", dockFull)
	r.in.Enabled = false
	r.step(16 * time.Millisecond)
	r.wantState("changed back", dockNone)
}

// A8 (9): a change of mind half way: the page is put away while the ring is on its way in, and the ring
// turns round from where it is and how fast it goes (the rig checks that at every step).
func TestDockTurnsRoundOnTheWay(t *testing.T) {
	for _, at := range []time.Duration{16, 48, 80, 112, 160, 240, 336} {
		r := newDockRig(t)
		r.say("thinking")
		r.in.Want = "weather"
		r.run(300 * time.Millisecond)
		r.say("replying")
		r.sound()
		if !r.until(dockDocking, time.Second) {
			t.Fatal("never docked")
		}
		r.run(at * time.Millisecond)
		before := r.out.K
		r.in.Want = ""
		r.step(16 * time.Millisecond)
		if r.out.State != dockUndocking && r.out.State != dockFull {
			t.Errorf("%v in (k %.2f): %s, want a way back", at*time.Millisecond, before, r.out.State)
		}
		r.run(time.Second)
		r.wantState("back", dockFull)
		if r.out.Page != "" {
			t.Errorf("back with the page %q in the canvas", r.out.Page)
		}
		if !slices.Contains(r.trace, dockDocking) {
			t.Errorf("%v", r.trace)
		}
	}
}

// A8 (9), the other way: the ring on its way out of the corner turns round when the page comes again.
func TestDockTurnsRoundOnTheWayBack(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.in.Want = ""
	r.run(96 * time.Millisecond)
	r.wantState("on the way back", dockUndocking)
	if r.out.K > 0.9 || r.out.K < 0.1 {
		t.Fatalf("k = %.2f", r.out.K)
	}
	r.in.Want = "weather"
	r.run(2 * time.Second)
	r.wantState("the page asked for again", dockDocked)
}

// A8 (10): the night changes the colors, not where the machine is.
func TestDockNightChangesNothingButItsColor(t *testing.T) {
	play := func(night func(step int) bool) (outs []dockOut) {
		r := newDockRig(t)
		r.say("listening")
		r.run(200 * time.Millisecond)
		r.say("thinking")
		r.in.Want = "weather"
		r.run(300 * time.Millisecond)
		r.say("replying")
		r.sound()
		for i := range 140 {
			r.in.Night = night(i)
			outs = append(outs, r.step(16*time.Millisecond))
		}
		return outs
	}
	day := play(func(int) bool { return false })
	night := play(func(i int) bool { return i >= 30 && i < 90 })
	for i := range day {
		a, b := day[i], night[i]
		wasNight := b.Night
		b.Night = false
		if a != b {
			t.Fatalf("step %d: by day %+v, at night %+v", i, a, b)
		}
		if wasNight != (i >= 30 && i < 90) {
			t.Errorf("step %d: night %v said back wrong", i, wasNight)
		}
	}
}

// Taps in the middle of a slide are the turn screen's (the assistant's); on the page once it is there.
func TestDockATapIsThePagesOnceItIsThere(t *testing.T) {
	r := newDockRig(t)
	r.say("thinking")
	r.in.Want = "weather"
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	var early, late bool
	for range 60 {
		o := r.step(16 * time.Millisecond)
		if o.K <= dockTapAt && o.HoldsPage {
			early = true
		}
		if o.K > dockTapAt && o.PV > dockTapAt && o.State != dockFull && !o.HoldsPage {
			late = true
		}
	}
	if early || late {
		t.Errorf("early %v, late %v", early, late)
	}
	if !r.out.HoldsPage {
		t.Error("docked and the page does not take taps")
	}
}

// Without the GPU the dock is a cut, but the machine runs on, so when the GPU is back it carries on
// from where the spring is.
func TestDockWithoutTheGPUIsACutAndRunsOn(t *testing.T) {
	r := newDockRig(t)
	r.in.GPU = false
	r.say("thinking")
	r.in.Want = "weather"
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	var seen []float64
	for range 12 {
		o := r.step(16 * time.Millisecond)
		if o.KDraw != 0 && o.KDraw != 1 {
			t.Errorf("k %.2f drawn at %v without the GPU", o.K, o.KDraw)
		}
		if o.State == dockDocking {
			seen = append(seen, o.K)
		}
	}
	if len(seen) == 0 || seen[len(seen)-1] < 0.3 {
		t.Fatalf("the machine did not run on: %v", seen)
	}
	r.in.GPU = true
	o := r.step(16 * time.Millisecond)
	if o.KDraw != o.K || o.K < seen[len(seen)-1] {
		t.Errorf("back with the GPU: k %v drawn %v, was %v", o.K, o.KDraw, seen[len(seen)-1])
	}
}

// A3 through the machine: 98 % of the way in 416 ms from the moment the page is wanted in the corner.
func TestDockIsInTheCornerAt416ms(t *testing.T) {
	r := newDockRig(t)
	r.say("thinking")
	r.in.Want = "weather"
	r.run(300 * time.Millisecond)
	r.say("replying")
	r.sound()
	for range 1000 {
		if r.step(time.Millisecond); r.out.State == dockDocking {
			break
		}
	}
	r.wantState("the sound", dockDocking)
	t0 := r.now
	for r.out.K < 0.98 {
		r.step(time.Millisecond)
		if r.now.Sub(t0) > time.Second {
			t.Fatal("never there")
		}
	}
	if ms := float64(r.now.Sub(t0)) / float64(time.Millisecond); math.Abs(ms-416) > 10 {
		t.Errorf("98 %% at %.0f ms, want 416 +- 10", ms)
	}
	r.run(time.Second)
	if r.out.K != 1 || r.out.V != 0 || r.out.Moving {
		t.Errorf("a second on the ring is not still in the corner: %+v", r.out)
	}
}

// A time that goes back is the last time.
func TestDockTimeNeverGoesBack(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	a := r.out
	b := r.m.Step(r.now.Add(-time.Second), r.in)
	if b.K != a.K || b.At != a.At {
		t.Errorf("a step %v back moved the machine: %+v, was %+v", time.Second, b, a)
	}
}

// A2a, with A4, A5 and the others in dockInvariants: 10^4 talks of random events, on a clock the test
// moves by jumps of a few milliseconds to seconds. In none of them the canvas is changed while a page
// shows, a talk's ring is ever less than all there, or a spring jumps.
func TestDockNeverChangesThePageWhileItShows(t *testing.T) { dockRandomTalks(t, false) }

// The same in the layout "command", with the ring that stays at rest and talks that begin from it.
func TestDockRestNeverChangesThePageWhileItShows(t *testing.T) { dockRandomTalks(t, true) }

func dockRandomTalks(t *testing.T, rest bool) {
	rng := rand.New(rand.NewSource(20261212))
	pages := []string{"", "weather", "radar", "calendar", "custom:garden"}
	seen := map[string]int{}
	var consumed, dropped, dips, swaps, lowestK, highestK = 0, 0, 0, 0, 0.0, 1.0
	t0 := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)

	for seq := range 10000 {
		var m dockMachine
		now, viewAt := t0, t0.Add(-time.Hour)
		in := dockIn{Enabled: true, GPU: true, Phase: "idle", Rest: rest}
		var prev dockOut
		var activeSince time.Time
		for ev := range 150 {
			if rest && rng.Intn(100) < 10 {
				in.RestShown = !in.RestShown
			}
			// The clock.
			switch p := rng.Intn(100); {
			case p < 50:
				now = now.Add(time.Duration(1+rng.Intn(20)) * time.Millisecond)
			case p < 80:
				now = now.Add(time.Duration(20+rng.Intn(100)) * time.Millisecond)
			case p < 95:
				now = now.Add(time.Duration(120+rng.Intn(700)) * time.Millisecond)
			default:
				now = now.Add(time.Duration(1+rng.Intn(5)) * time.Second)
			}
			// The voice: mostly on to the next phase of a turn, sometimes anywhere.
			if rng.Intn(100) < 12 {
				next := map[string]string{"idle": "listening", "listening": "thinking", "thinking": "replying", "replying": "idle"}[in.Phase]
				if rng.Intn(100) < 30 {
					next = []string{"idle", "listening", "thinking", "replying"}[rng.Intn(4)]
				}
				if next != in.Phase {
					in.Phase, viewAt = next, now
					in.Audio = next == "replying" && rng.Intn(2) == 0
					in.Failed = next == "idle" && rng.Intn(100) < 8
				}
			}
			if in.Phase == "replying" && !in.Audio && rng.Intn(100) < 10 {
				in.Audio, viewAt = true, now
			}
			if rng.Intn(100) < 8 {
				in.Want = pages[rng.Intn(len(pages))]
			}
			if rng.Intn(100) < 2 {
				in.Blocked = !in.Blocked
			}
			if rng.Intn(100) < 1 {
				in.Enabled = !in.Enabled
			}
			if rng.Intn(100) < 2 {
				in.GPU = !in.GPU
			}
			if rng.Intn(100) < 2 {
				in.Night = !in.Night
			}
			in.GapLeft = max(turnGap-now.Sub(viewAt), 0)
			switch p := rng.Intn(100); {
			case p < 40:
				in.Drawn = prev.Page
			case p < 65:
				in.Drawn = in.Want
			case p < 80:
				in.Drawn = ""
			default:
				in.Drawn = pages[rng.Intn(len(pages))]
			}

			out := m.Step(now, in)
			if msg := dockInvariants(prev, out, in); msg != "" {
				t.Fatalf("talk %d, event %d, %v in: %s\nbefore %+v\nafter  %+v\nin     %+v", seq, ev, now.Sub(t0), msg, prev, out, in)
			}
			// A ring that comes up from rest is lit from its rest's light for the short rise only (the spring's
			// 98 % in about 416 ms): a talk that has gone on longer has it all there.
			if out.Active && in.Enabled && !in.Blocked && out.State != dockNone && prev.State != dockNone {
				if activeSince.IsZero() {
					activeSince = now
				}
				if rest && now.Sub(activeSince) > 700*time.Millisecond && out.F < 0.99 {
					t.Fatalf("talk %d, event %d: the talk has gone on for %v and the ring is at f %.3f\nbefore %+v\nafter  %+v", seq, ev, now.Sub(activeSince), out.F, prev, out)
				}
			} else {
				activeSince = time.Time{}
			}
			switch out.Release {
			case dockConsumed:
				consumed++
				in.Want = ""
			case dockDropped:
				dropped++
				in.Want = ""
			}
			seen[out.State]++
			if out.Overlay && out.Page != prev.Page {
				swaps++
				if prev.K > 0.9 {
					dips++
				}
			}
			lowestK, highestK = min(lowestK, out.K, out.F, out.PV), max(highestK, out.K, out.F, out.PV)
			prev = out
		}
	}
	// A test that never gets anywhere proves nothing.
	for _, s := range dockStates {
		if seen[s] < 1000 {
			t.Errorf("the state %s was only reached %d times", s, seen[s])
		}
	}
	if consumed < 100 || dropped < 100 || swaps < 1000 || dips < 100 {
		t.Errorf("consumed %d, dropped %d, canvas changes %d, of them dips %d", consumed, dropped, swaps, dips)
	}
	t.Logf("states %v; consumed %d dropped %d canvas changes %d (dips %d); springs ranged %.4f to %.4f", seen, consumed, dropped, swaps, dips, lowestK, highestK)
}
