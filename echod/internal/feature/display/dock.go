//go:build !dot && !spot

package display

import "time"

// The Jarvis dock: when the answer is a page (the forecast, the rain map, the calendar), the ring does
// not give way to it; it goes into the corner and the page comes up behind it, while the device is still
// talking, and the ring goes out when the talk is over. This file is the machine that decides, and
// nothing else: no drawing, no clock of its own (every call is given the time), no state outside
// dockMachine, so a talk can be played through it in a test, millisecond by millisecond.
//
// Seven names - none, full, docking, docked, fading, undocking, standing - say where it is, but nothing
// is kept under them: it is three springs (dock_spring.go) and a wish. k goes 0 (ring in the middle) to 1
// (ring in the corner), f is how much of the ring is there (1 while the device listens, 0 once it has
// said its last), pv takes the page out of the way for the moment one page gives way to the next. A
// change of mind is a new target for a spring, which carries on from where it is and how fast it goes,
// so a ring that is let go of half way into the corner turns round without a jerk, and the way back is
// the same formula the other way.
//
// What the machine is not: it does not draw the page into the canvas (the display does that, from
// dockOut.Page, and says it has in dockIn.Drawn), it does not know the clock of the voice (the gap
// between a turn and the follow-up that opens 30 to 50 ms after it is turnGapLeft's, handed in as
// dockIn.GapLeft: there is one place that decides a talk is over), and it is not hooked into the frame
// yet.

// The names of where the machine is (dockOut.State).
const (
	// dockNone: the machine is not in it. A turn is the turn screen as it is without a dock, a page is a
	// page.
	dockNone = "none"
	// dockFull: the ring in the middle, the way the Jarvis turn has it.
	dockFull = "full"
	// dockDocking: on its way into the corner, or the page is giving way to the next one.
	dockDocking = "docking"
	// dockDocked: the ring small in the corner over the page, the device still talking or listening.
	dockDocked = "docked"
	// dockFading: the talk is over and the ring goes out, in the corner or in the middle.
	dockFading = "fading"
	// dockUndocking: on its way back to the middle.
	dockUndocking = "undocking"
	// dockStanding: the page stands alone; the machine has handed it back, and only watches for a new
	// talk, which takes the page (the ring grows out of the corner) and the page's time.
	dockStanding = "standing"
)

const (
	// dockFollow is how soon after a talk has ended listening again is still the same talk: a follow-up
	// that comes after the gap the display bridges (turnGap) but before this, in the corner. Later it
	// is a new talk, and a new talk uses up the page that is up.
	dockFollow = 700 * time.Millisecond
	// dockNoTone is how long into an answer that has no sound the page still waits for it; then it
	// docks anyway.
	dockNoTone = 700 * time.Millisecond

	// dockArrived and dockLeft are how near the corner and the middle k counts as there for the names;
	// dockGone is how little of the ring is still there when it counts as out.
	dockArrived = 0.98
	dockLeft    = 0.02
	dockGone    = 0.02
	// dockSwapAt is how much of the page may show when the canvas is changed for another: a page
	// changed behind a bit more than this would be seen to change.
	dockSwapAt = 0.03
	// dockTapAt is how far into the corner the ring is when a finger on the page is the page's (before
	// that the buttons are half there: a tap is the turn screen's, a tap on the assistant).
	dockTapAt = 0.9
	// dockRestF is how much of the ring is there once the talk is over, in the layout "command": the ring
	// stays at rest in the corner (dockIn.Rest). The GPU's ring in the corner is lit to 0.8 whatever it
	// was in the middle, which is the ring at rest's gain over its brightness (jarvisRestGain,
	// jarvisRestBright): f of that light is the CPU ring's own, whatever the night's gain is, and the
	// frame that takes the page over from the GPU shows the same ring (visu_ring.go).
	dockRestF = jarvisRestBright
)

// dockIn is everything the machine is told in a step, from the voice, the screen and the display.
type dockIn struct {
	// Enabled: the turn screen is the Jarvis ring and the panel is lit. Otherwise nothing is the
	// machine's.
	Enabled bool
	// Blocked: something is up that no light of a turn goes over (turnLightBlocked: an alarm, a call, the
	// PIN, the camera, the night clock). It cuts the machine off at once and nothing is laid.
	Blocked bool
	// GPU: the helper takes the ring. Without it the dock is a cut, not a slide (dockOut.KDraw).
	GPU bool
	// Night: the ring is red. Only said back; nothing changes for it.
	Night bool

	// Phase and Audio are the voice's (voice.State): idle, listening, thinking, replying, and whether the
	// sound of the answer has reached the speaker. Not the scene's phase, which has lingering.
	Phase string
	Audio bool
	// GapLeft is how much of turnGap is still to run: turnGapLeft(now, viewAt). An idle with some of it
	// left is the gap between a turn and its follow-up, and not the talk being over.
	GapLeft time.Duration
	// Failed: the request came to nothing (voice.State.Failed is set).
	Failed bool

	// Want is the page that an answer asked for and nobody has used up or put away, "" if there is none.
	// A page opened by hand is not wanted. Drawn is the page the canvas holds as drawn so far, "" for the
	// ground.
	Want  string
	Drawn string

	// Rest: the layout is "command": after a talk with a page the ring does not go out, it goes to rest in
	// the corner and stays, the CPU's from there on. RestShown: the last frame drew the CPU's ring at rest
	// in the corner (a page or the home screen), so that a talk begins from it and not from the middle.
	Rest, RestShown bool
}

// dockRelease is what the display is to do with the page, once, in the step that says it.
type dockRelease int

const (
	// dockKeep: nothing.
	dockKeep dockRelease = iota
	// dockConsumed: a new talk has begun: the page of the last is used up, and with it its time.
	dockConsumed
	// dockDropped: the request failed: the page is put away, and what it armed.
	dockDropped
)

// dockOut is what the machine has to say at a moment.
type dockOut struct {
	State string
	// Overlay: the machine draws the screen (the ring and the page's reveal on the GPU). Not in none, and
	// not in standing, where the page stands alone and the display draws it as it does without a dock.
	Overlay bool
	// Active: a talk is on, with the gap between a turn and its follow-up bridged.
	Active bool

	// K is how far into the corner the ring is, V how fast it is going (per second), F how much of it
	// is there, PV how much of the page is let through, Reveal how much of the page shows.
	K, V, F, PV, Reveal float64
	// KDraw is K for a screen that cannot slide: 0 or 1.
	KDraw float64
	// Rest is how far the ring is to the ring at rest: 1 once it is there (it stands, or is handed over to
	// the CPU's), 0 for a ring that is not on its way to it or from it.
	Rest float64

	// Page is the page the canvas is to hold, "" for the ground. Swap says it is not the page of the last
	// step: the display draws it into the canvas with this request. The machine only changes it when none
	// of the page shows (dockSwapAt).
	Page string
	Swap bool

	// Springs are k, f and pv for the GPU, from the moment At: it works out the rest for itself.
	Springs [3]dockSpringParams
	At      time.Time
	// Moving: some spring is not at its target, so a request has to be made for the ring to go on.
	Moving bool

	// HoldTimers: a page that is waited for is waited for while the talk lasts, so its time does not run.
	HoldTimers bool
	// HoldsPage: the page is there to be touched (pageIdle): a tap is the page's. Where it is not, and
	// the machine is in, a tap is the turn screen's.
	HoldsPage bool
	// Release: see dockRelease.
	Release dockRelease
	// Why says what moved the machine, in the step it did, for the log.
	Why string

	Night, GPU bool
}

// dockMachine is the dock. The zero value is a machine that is none.
type dockMachine struct {
	at      time.Time // the moment the springs are anchored at
	engaged bool

	k, f, pv dockSpring
	intent   bool   // the page is to stand and the ring to be in the corner
	rest     bool   // the ring is at rest or on its way to it or from it (dockRestF)
	page     string // the page the canvas holds ("" the ground), whatever it shows of it

	active  bool
	phase   string
	wanted  string    // the page wanted in the last step
	replyAt time.Time // the replying phase began
	endedAt time.Time // the talk was last over, past the gap

	sent string // the page of the last dockOut
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// start takes the screen for a talk: the ring in the middle and all there.
func (m *dockMachine) start() {
	m.engaged, m.intent, m.page = true, false, ""
	m.k = dockSpring{omega: dockOmega}
	m.f = dockSpring{x: 1, target: 1, omega: dockOmega}
	m.pv = dockSpring{x: 1, target: 1, omega: dockOmegaPage}
}

// startRest takes the screen for a talk from the ring at rest in the corner, which the CPU drew: the
// ring is there at rest and grows from it, to the middle.
func (m *dockMachine) startRest() {
	m.start()
	m.k = dockSpring{x: 1, omega: dockOmega}
	m.f = dockSpring{x: dockRestF, target: 1, omega: dockOmega}
	m.rest = true
}

// cut is the machine let go of at once: nothing of it is left, and nothing is slid.
func (m *dockMachine) cut() {
	m.engaged, m.intent, m.rest, m.page = false, false, false, ""
	m.k, m.f, m.pv = dockSpring{}, dockSpring{}, dockSpring{}
}

// state is where the machine is, from its springs and what they go to.
func (m *dockMachine) state(want string) string {
	switch {
	case !m.engaged:
		return dockNone
	case m.k.target == 0:
		switch {
		case m.k.x > dockLeft:
			return dockUndocking
		case m.f.target == 1:
			return dockFull
		}
		return dockFading
	case m.k.x < dockArrived:
		return dockDocking
	case m.f.target == 1:
		return dockDocked
	case m.resting():
		// The ring is on its way to rest, or there: it stands once it is as dim as it stays.
		if m.f.x != m.f.target {
			return dockFading
		}
		if m.pv.x >= dockArrived && m.page == want {
			return dockStanding
		}
	case m.f.x > dockGone:
		return dockFading
	case m.pv.x >= dockArrived && m.page == want:
		return dockStanding
	}
	return dockDocking // the page is changing under a ring that is out
}

// resting is whether the ring is going to rest (or is at it) rather than out.
func (m *dockMachine) resting() bool { return m.rest && m.f.target == dockRestF }

// restWeight is how far the ring is to the ring at rest (dockOut.Rest): from its full light to the rest's.
func (m *dockMachine) restWeight() float64 {
	if !m.rest {
		return 0
	}
	return clamp01((1 - m.f.x) / (1 - dockRestF))
}

// Step moves the machine on to now with what it is told, and says where it is. A time before the last
// is taken as the last.
func (m *dockMachine) Step(now time.Time, in dockIn) dockOut {
	if now.Before(m.at) {
		now = m.at
	}

	talking := in.Phase == "listening" || in.Phase == "thinking" || in.Phase == "replying"
	active := talking || (m.active && in.GapLeft > 0)
	rising, falling := active && !m.active, !active && m.active
	if falling {
		m.endedAt = now
	}
	if in.Phase == "replying" && m.phase != "replying" {
		m.replyAt = now
	}
	m.phase, m.active = in.Phase, active
	before := m.wanted
	m.wanted = in.Want

	if !in.Enabled || in.Blocked {
		m.cut()
		why := "off"
		if in.Blocked {
			why = "blocked"
		}
		return m.out(now, in, active, "", dockKeep, why)
	}

	if m.engaged {
		dt := now.Sub(m.at).Seconds()
		m.k.advance(dt)
		m.f.advance(dt)
		m.pv.advance(dt)
	}
	m.at = now

	want, release, why := in.Want, dockKeep, ""
	switch {
	case !m.engaged && active:
		m.start()
		if in.Rest && in.RestShown {
			m.startRest() // the ring at rest is there on the screen: it grows from it
		}
		if rising && want != "" && want == before {
			// A page nobody has put away from the talk before: this talk uses it up. One that came
			// with the talk's first step is this talk's.
			want, release, why = "", dockConsumed, "new talk"
		}
	case m.engaged && rising:
		// The microphones are open: the ring is all there at once, not coming back by a spring. (The ring at
		// rest is there already and comes up to its light, the way the rest has it.)
		if !m.rest {
			m.f.jump(1)
		}
		if m.intent && now.Sub(m.endedAt) >= dockFollow {
			m.intent, want, release, why = false, "", dockConsumed, "new talk"
		}
	}
	if !m.engaged {
		return m.out(now, in, active, "", release, why)
	}

	if in.Failed {
		if want != "" || m.intent {
			release, why = dockDropped, "failed"
		}
		want, m.intent = "", false
	}

	if m.intent && want == "" {
		m.intent, why = false, "page gone"
		if !active {
			// The talk is over and the page with it: there is nothing for the ring to go in the corner
			// of, and no turn to give way to; the display's own way takes over.
			m.cut()
			return m.out(now, in, active, "", release, why)
		}
	}
	if !m.intent && want != "" && m.page == want && in.Drawn == want {
		switch {
		case in.Phase == "replying" && in.Audio:
			m.intent, why = true, "replying+audio"
		case in.Phase == "replying" && now.Sub(m.replyAt) > dockNoTone:
			m.intent, why = true, "replying, no tone"
		case !active:
			m.intent, why = true, "after the talk"
		}
	}
	m.k.retarget(b2f(m.intent))
	switch {
	case in.Rest && !active && !in.Failed && (m.intent || want != ""):
		// The talk is over and a page is up or on its way: the ring does not go out, it goes to rest.
		m.rest = true
		m.f.retarget(dockRestF)
	default:
		if m.rest && (!active || m.f.x == 1) {
			m.rest = false // out the way it always went, or back to its full light
		}
		m.f.retarget(b2f(active || in.Failed))
	}

	if m.page != want {
		if m.state(want) == dockStanding {
			// The page that stands alone is another one: the display's own way has it, not the canvas.
			m.cut()
			return m.out(now, in, active, "", release, "page changed")
		}
		if dockReveal(m.k.x, m.pv.x) <= dockSwapAt {
			m.page = want
			if dockSmooth(0.30, 0.90, m.k.x) <= dockSwapAt {
				m.pv.jump(1) // nothing shows for the ring's own place, so no dip is needed
			}
		}
	}
	pvTarget := 1.0
	if m.k.target == 1 && (m.page != want || (m.page != "" && in.Drawn != m.page)) {
		pvTarget = 0 // the next page comes in from nothing
	}
	m.pv.retarget(pvTarget)

	if !active && m.k.target == 0 && m.k.x <= dockLeft && (m.f.x <= dockGone || in.Failed) {
		m.cut()
		return m.out(now, in, active, "", release, "done")
	}
	return m.out(now, in, active, want, release, why)
}

// out is what the machine says of itself.
func (m *dockMachine) out(now time.Time, in dockIn, active bool, want string, release dockRelease, why string) dockOut {
	o := dockOut{
		State: m.state(want), Active: active, At: now, Release: release, Why: why,
		Night: in.Night, GPU: in.GPU, HoldTimers: active && want != "",
	}
	o.Page = m.page
	o.Swap = o.Page != m.sent
	m.sent = o.Page
	if !m.engaged {
		return o
	}
	o.Overlay = o.State != dockStanding
	o.K, o.V = m.k.x, m.k.v
	o.F, o.PV = m.f.x, m.pv.x
	if m.rest && o.F < dockRestF {
		o.F = dockRestF // a spring that was turned round on its way may swing under it: the ring is never dimmer than at rest
	}
	o.Reveal = dockReveal(o.K, o.PV)
	o.Rest = m.restWeight()
	o.KDraw = b2f(o.K >= 0.5)
	if in.GPU {
		o.KDraw = o.K
	}
	o.Springs = [3]dockSpringParams{m.k.params(), m.f.params(), m.pv.params()}
	o.Moving = !m.k.settled() || !m.f.settled() || !m.pv.settled()
	o.HoldsPage = m.page != "" && m.page == want && o.K > dockTapAt && o.PV > dockTapAt
	return o
}
