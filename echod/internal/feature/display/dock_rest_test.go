//go:build !dot && !spot

package display

import (
	"testing"
	"time"
)

// The dock in the layout "command" (dock.go, Rest): the ring does not go out after a talk with a page,
// it goes to rest in the corner in 400 ms, and the page stands with it; a new talk grows it from there.

func newRestRig(t *testing.T) *dockRig {
	t.Helper()
	r := newDockRig(t)
	r.in.Rest = true
	return r
}

// A talk with a page: after it the ring comes to rest in the corner, smoothly and never below its rest, and
// the machine hands over (standing) when the ring is exactly the CPU's.
func TestDockRestATalkWithAPageLeavesTheRingAtRest(t *testing.T) {
	r := newRestRig(t)
	r.docked()
	r.say("idle")
	r.run(turnGap + 10*time.Millisecond) // the gap
	r.wantState("the gap over", dockFading)
	// The ring is on its way down: monotone, never under its rest, 98 % of the way in a spring's 416 ms.
	last := r.out.F
	var at time.Duration
	start := r.now.Add(-10 * time.Millisecond)
	for r.out.State == dockFading {
		r.step(16 * time.Millisecond)
		if r.out.F > last+1e-12 || r.out.F < dockRestF-1e-12 {
			t.Fatalf("f went from %.4f to %.4f", last, r.out.F)
		}
		if r.out.State == dockFading && (r.out.Rest < 0 || r.out.Rest > 1) {
			t.Fatalf("rest %.4f", r.out.Rest)
		}
		last = r.out.F
		if at == 0 && r.out.F-dockRestF <= 0.02*(1-dockRestF) {
			at = r.now.Sub(start)
		}
		if r.now.Sub(start) > 3*time.Second {
			t.Fatal("never came to rest")
		}
	}
	r.wantState("at rest", dockStanding)
	if o := r.out; o.Overlay || o.F != dockRestF || o.Rest != 1 || o.K != 1 || o.Page != "weather" || o.Reveal != 1 || o.Moving {
		t.Errorf("standing at rest: %+v", o)
	}
	if at < 380*time.Millisecond || at > 440*time.Millisecond {
		t.Errorf("98%% of the way to rest took %v, want about 416 ms", at)
	}
	r.wantTrace(dockFull, dockDocking, dockDocked, dockFading, dockStanding)
	// It stands: nothing moves, and the time does not take the page.
	r.run(5 * time.Second)
	r.wantState("later", dockStanding)
}

// The classic layout is as it was: the ring goes out, and what stands has no ring.
func TestDockRestClassicRingGoesOut(t *testing.T) {
	r := newDockRig(t)
	r.docked()
	r.say("idle")
	r.run(3 * time.Second)
	r.wantState("the talk over", dockStanding)
	if r.out.F != 0 || r.out.Rest != 0 {
		t.Errorf("classic: %+v", r.out)
	}
}

// A new "Hey Jarvis" with the page standing: the ring grows from the corner, from its rest, lit up by a spring
// and never dimmer than at rest; the page of the last talk is used up once it is a new talk.
func TestDockRestANewTalkGrowsFromRest(t *testing.T) {
	r := newRestRig(t)
	r.docked()
	r.say("idle")
	r.run(3 * time.Second)
	r.wantState("at rest", dockStanding)
	r.say("listening")
	r.step(16 * time.Millisecond)
	if o := r.out; !o.Overlay || o.K < 0.95 || o.F < dockRestF || o.F > 0.7 || o.Rest < 0.9 || o.Page != "weather" {
		t.Fatalf("the first step of the new talk: %+v", o)
	}
	lastF, lastK, lastRest := r.out.F, r.out.K, r.out.Rest
	for range 80 {
		r.step(16 * time.Millisecond)
		if r.out.F < lastF-1e-12 || r.out.K > lastK+1e-12 || r.out.Rest > lastRest+1e-12 {
			t.Fatalf("not growing: %+v after f %.4f k %.4f rest %.4f", r.out, lastF, lastK, lastRest)
		}
		lastF, lastK, lastRest = r.out.F, r.out.K, r.out.Rest
	}
	if o := r.out; o.F != 1 || o.Rest != 0 || o.K != 0 {
		t.Errorf("after 1.3 s: %+v", o)
	}
	// The new talk used the page up (there was no page of its own).
	if r.out.Page != "" {
		t.Errorf("the page of the last talk is still the canvas: %q", r.out.Page)
	}
}

// A page that is closed while the ring goes to rest, or at rest, takes the machine with it at once.
func TestDockRestAClosedPageEndsTheRing(t *testing.T) {
	for _, when := range []time.Duration{100 * time.Millisecond, 3 * time.Second} {
		r := newRestRig(t)
		r.docked()
		r.say("idle")
		r.run(700*time.Millisecond + when)
		r.in.Want = ""
		r.run(16 * time.Millisecond)
		r.wantState("the page closed", dockNone)
		if o := r.out; o.Overlay || o.F != 0 || o.Rest != 0 || o.Page != "" {
			t.Errorf("closed after %v: %+v", when, o)
		}
	}
}

// Something that no ring goes over (an alarm, a call) cuts the ring at rest at once, and it does not come back
// by itself when that is over.
func TestDockRestBlockedCutsTheRing(t *testing.T) {
	r := newRestRig(t)
	r.docked()
	r.say("idle")
	r.run(3 * time.Second)
	r.wantState("at rest", dockStanding)
	r.in.Blocked = true
	r.run(16 * time.Millisecond)
	r.wantState("blocked", dockNone)
	if o := r.out; o.Overlay || o.F != 0 || o.Rest != 0 || o.Page != "" {
		t.Errorf("blocked: %+v", o)
	}
	r.in.Blocked = false
	r.run(time.Second)
	r.wantState("unblocked", dockNone)

	// And while it goes to rest.
	r = newRestRig(t)
	r.docked()
	r.say("idle")
	r.run(turnGap + 150*time.Millisecond)
	r.wantState("going to rest", dockFading)
	r.in.Blocked = true
	r.run(16 * time.Millisecond)
	r.wantState("blocked on the way", dockNone)
}

// A request that comes to nothing: the page goes, and the ring is lit as a failure's is and goes out the way
// it always went, not to rest.
func TestDockRestAFailureIsNotRest(t *testing.T) {
	r := newRestRig(t)
	r.docked()
	r.say("idle")
	r.in.Failed = true
	r.run(16 * time.Millisecond)
	if o := r.out; o.Release != dockDropped {
		t.Errorf("the failure: %+v", o)
	}
	r.run(5 * time.Second)
	for _, s := range r.trace {
		if s == dockStanding {
			t.Errorf("a failed request left a page standing: %v", r.trace)
		}
	}
	if r.out.Rest != 0 || r.out.F != 0 {
		t.Errorf("after the failure: %+v", r.out)
	}
}

// A talk that begins with the CPU's ring in the corner (the home screen, a page opened by hand) grows from it;
// one that begins without it (the ring is not there: the clock is) from the middle, as it always did.
func TestDockRestATalkBeginsFromTheRingOnTheScreen(t *testing.T) {
	r := newRestRig(t)
	r.in.RestShown = true
	r.say("listening")
	r.step(16 * time.Millisecond)
	if o := r.out; o.State != dockUndocking || o.K < 0.95 || o.F < dockRestF || o.F > 0.7 || o.Rest < 0.9 || o.Page != "" {
		t.Fatalf("from the ring at rest: %+v", o)
	}
	r.run(time.Second)
	r.wantState("grown", dockFull)
	if o := r.out; o.K != 0 || o.F != 1 || o.Rest != 0 {
		t.Errorf("grown: %+v", o)
	}
	// No page: the ring goes out in the middle, as before; the screen's own way takes over.
	r.say("idle")
	r.run(3 * time.Second)
	r.wantState("out", dockNone)

	r = newRestRig(t)
	r.say("listening")
	r.step(16 * time.Millisecond)
	if o := r.out; o.State != dockFull || o.K != 0 || o.F != 1 || o.Rest != 0 {
		t.Errorf("with no ring on the screen: %+v", o)
	}
}

// The layout "command" with a ring that is not the one: the machine is as it was where it is not asked.
func TestDockRestNeedsTheLayout(t *testing.T) {
	r := newDockRig(t)
	r.in.RestShown = true // a ring on the screen of a layout that has no rest for it
	r.say("listening")
	r.step(16 * time.Millisecond)
	if o := r.out; o.State != dockFull || o.K != 0 || o.Rest != 0 {
		t.Errorf("classic with a ring on the screen: %+v", o)
	}
}

// A follow-up that comes inside the time of the same talk, while the ring goes to rest, brings it back up
// to its light and stays in the corner.
func TestDockRestAFollowUpStaysInTheCorner(t *testing.T) {
	r := newRestRig(t)
	r.docked()
	r.say("idle")
	r.run(turnGap + 150*time.Millisecond)
	r.wantState("going to rest", dockFading)
	r.say("listening")
	r.run(100 * time.Millisecond)
	if o := r.out; o.K != 1 || o.Page != "weather" || !o.Overlay {
		t.Errorf("a follow-up: %+v", o)
	}
	r.run(time.Second)
	if o := r.out; o.F != 1 || o.Rest != 0 || o.State != dockDocked {
		t.Errorf("a follow-up, later: %+v", o)
	}
}
