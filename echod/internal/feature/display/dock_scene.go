//go:build !dot && !spot

package display

import (
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The Jarvis dock in the frame: what the display tells the machine (dock.go) each frame, and what it does
// with what the machine says. The machine decides when a page is staged behind the ring, when it is docked
// to and when the talk is over; this file makes the frame agree, in the way the Cue turn screens have
// already worked out (turn_cue.go): while the canvas holds an answer's page the scene's phase is idle, so
// every page and every rule that is tied to idle goes on working unchanged, and the turn's own phase waits
// in the scene's dock.
//
// The canvas is the page's layer alone, and the compositor (jarvis_gpu.go) puts the screen together over
// it: the page faded in by the machine's springs, the header, the rules and the ring. So the page is drawn
// into the canvas when the machine has swapped it in, unseen (reveal is 0), and the frame says to the
// machine that it is there (dockCanvasRec): only then does the ring start to go into the corner. While the
// ring is on its way, and while one page waits for the next, the canvas is not drawn at all and not copied
// again (scene.dock.keep).
//
// Where the Jarvis look is not the turn screen, or the GPU is not there to draw it, the machine is out and
// nothing here changes anything.

const (
	// dockDrawTimeout is how long a page the machine asked the canvas for may stay undrawn before the
	// display gives it up: the page comes by the way it always has, after the talk.
	dockDrawTimeout = 3 * time.Second
	// dockHoldMax is the most of the time between two frames that a held page's time is put back: a
	// screen that was dark for an hour does not hold a page for an hour.
	dockHoldMax = 2 * time.Second
	// dockPageEvery is how often the page in the canvas is drawn again while it waits unseen: its clock and
	// its sky go on moving, a second at a time.
	dockPageEvery = time.Second
)

// dockState is the display's side of the dock. It is guarded by Display.mu, but for m, which only the
// frame touches.
type dockState struct {
	m   dockMachine
	out dockOut // what the machine said last

	// answer is the page the last answer asked for, which the dock is to take care of; "" when none.
	// shown is that the dock has had it on the screen.
	answer answerRef
	shown  bool

	pageUp  bool // the dock holds a page on the screen in this frame
	holds   bool // ... and a finger on it is the page's
	blocked bool // the last frame had something up that no turn's light goes over

	holdAt    time.Time // the frame before, while a page's time is being held
	waitSince time.Time // when the machine's page was first asked of the canvas and not drawn
	active    bool      // a talk was on in the last frame
	ran       bool      // the machine was in during the talk that is on or has just been
	paged     bool      // ... and had a page
	lastNow   time.Time // the last frame's time: what the canvas's record is looked up by
}

// dockView is what a frame's scene says of the dock.
type dockView struct {
	out dockOut
	// layer is that the canvas holds a page's layer for the compositor to fade in, page which page it is that
	// the scene draws into it ("" when the scene draws none: the canvas is kept, or is the ground), keep that
	// the canvas is as it was and is not drawn, ring the turn's view for the ring over the page, and pace
	// whether the frames are to come as fast as the ring's.
	layer, keep bool
	page        string
	ring        *eqView
	pace        bool
}

// dockHolds is dockState.holds for the touch side, which asks pageIdle without the display (turn_cue.go).
var dockHolds atomic.Bool

func init() { dockHoldsPage = dockHolds.Load }

// dockAsked is a page asked for by the voice assistant (showPage): the dock is to take care of it, if it
// came up.
func (d *Display) dockAsked(page string, ok bool) {
	if !ok {
		return
	}
	now := time.Now()
	if a, is := answerOf(page, now); is {
		d.mu.Lock()
		d.dock.answer, d.dock.shown = a, false
		d.mu.Unlock()
	}
}

// dockAskedLocked is the forecast or the rain map asked for by a question about them (changed()).
func (d *Display) dockAskedLocked(radar bool) {
	kind := "weather"
	if radar {
		kind = "radar"
	}
	d.dock.answer, d.dock.shown = answerRef{kind: kind, at: time.Now()}, false
}

// wantLocked is the page of the answer that the dock is to take care of, and its painter: the page asked
// for that is up or on its way, and "" when it was put away or has run out, which also forgets the answer.
func (dk *dockState) wantLocked(d *Display, now time.Time) (string, answerPainter) {
	a := dk.answer
	if a.kind == "" {
		return "", nil
	}
	if mk := answerPainters[a.kind]; mk != nil {
		p := mk(d, a)
		// A forecast that is armed has no time yet, and may wait for the talk to be over; once it has been
		// on the screen it is up or it is gone.
		if p.Up(now) || (p.Pending() && !dk.shown) {
			return a.want(), p
		}
	}
	dk.answer, dk.shown = answerRef{}, false
	return "", nil
}

// pageGapLocked is how much of the gap after the turn's last change of state a page waits out
// (turnGapLeft), none while the dock holds the page: the machine bridges the gaps itself.
func (d *Display) pageGapLocked(now time.Time) time.Duration {
	if d.dock.pageUp {
		return 0
	}
	return turnGapLeft(now, d.viewAt)
}

// dockNoTouchLocked is whether a page the frame drew is not to have the finger: the dock holds it, and
// the ring has not come so far into the corner that its buttons are all there. A tap there is the turn's,
// as it is on the turn screen.
func (d *Display) dockNoTouchLocked() bool { return d.dock.pageUp && !d.dock.holds }

// weatherScene says whether the forecast or the rain map is the page in this frame, and whether a page
// is asked for that has not come yet (the frame's own wait for it).
func (d *Display) weatherScene(s *scene, now time.Time) (asked bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s.showWeather = pageOwns(s.phase, now, d.weatherUntil, d.pageGapLocked(now))
	s.showRadar = s.showWeather && d.radar
	return now.Before(d.weatherUntil) || now.Before(d.calUntil)
}

// dockSeen is the end of a frame's scene: whether something is up that no turn's light goes over, for
// the next frame's dock (the one list of them is turnLightBlocked).
func (d *Display) dockSeen(s *scene) {
	blocked := turnLightBlocked(*s) || s.redClockFace()
	d.mu.Lock()
	d.dock.blocked = blocked
	d.mu.Unlock()
}

// dockScene steps the machine for this frame, with the turn as the voice has it (view, changed at at),
// and makes the scene say what the machine says. It runs before the pages' scenes, so what it does to the
// scene's phase and to the pages' times is what they find.
func (d *Display) dockScene(s *scene, view voice.State, at, now time.Time) {
	dk := &d.dock
	enabled := dockOffered(now)
	phase := view.Phase
	if s.phase == "idle" {
		phase = "idle" // a screen command's turn is no turn on the screen (quiet)
	}

	d.mu.Lock()
	want, p := dk.wantLocked(d, now)
	drawn := ""
	if dk.out.State == dockStanding && want != "" && dk.out.Page == want {
		drawn = want // the page stands alone, as the cores draw it, and the compositor is not in it
	} else if d.r != nil {
		// The page the canvas had in the last frame, as the compositor left it.
		if page, _, ok := dockCanvasWas(dk.lastNow); ok && page != "" && page == want && page == dk.out.Page {
			drawn = page
		}
	} else if p != nil && dk.out.Page == want && p.Ready(now) {
		drawn = want // with no renderer (a test): what the painter can draw is drawn
	}
	blocked := dk.blocked || s.call.Phase != phone.Idle || s.ring.any()
	before := dk.out
	rest, restShown := commandOn() && !restLookNow().none(), false
	if rest && d.r != nil {
		// The ring at rest the last frame drew in its field: a talk begins from it (page_ring.go).
		restShown = d.r.restSeenAt() == ringFieldFor(d.r.w, d.r.h)
	}
	d.mu.Unlock()

	out := dk.m.Step(now, dockIn{
		Enabled: enabled, Blocked: blocked, GPU: true, Night: nightNow(now),
		Phase: phase, Audio: view.Audio, GapLeft: turnGapLeft(now, at), Failed: view.Failed != "",
		Want: want, Drawn: drawn, Rest: rest, RestShown: restShown,
	})

	// The canvas is the page's layer while the machine has a page in it, whether it is wanted or on its way
	// out; and the page is drawn into it while it is the one wanted.
	layer := out.Overlay && out.Page != ""
	pageWanted := layer && want != "" && out.Page == want

	d.mu.Lock()
	if out.Release != dockKeep {
		// The page of the last talk is used up, or the request failed: the page and what it armed go, in
		// this frame, so that the scene below does not find them.
		if p != nil {
			p.Close()
		}
		dk.answer, dk.shown = answerRef{}, false
		want, p, pageWanted = "", nil, false
	}
	if out.HoldTimers && p != nil {
		var dt time.Duration
		if !dk.holdAt.IsZero() {
			dt = min(max(now.Sub(dk.holdAt), 0), dockHoldMax)
		}
		dk.holdAt = now
		p.Hold(now, dt, pageWanted)
	} else {
		dk.holdAt = time.Time{}
	}
	switch {
	case out.Page == "" || out.Page == drawn:
		dk.waitSince = time.Time{}
	case dk.waitSince.IsZero():
		dk.waitSince = now
	case now.Sub(dk.waitSince) > dockDrawTimeout:
		slog.Warn("jarvis dock: the page was not drawn in time, left to come as it does without the dock", "page", out.Page)
		dk.answer, dk.shown, dk.waitSince = answerRef{}, false, time.Time{}
	}
	if out.Active && !dk.active {
		dk.ran, dk.paged = false, false // a new talk
	}
	dk.active = out.Active
	if out.State != dockNone {
		dk.ran = true
	}

	// Whether the canvas has the page in it already, and so need not be drawn: while the ring is on its way
	// and while the page is not the one wanted (another is coming, or none), what is in the canvas is what the
	// compositor fades, and a page waiting unseen is drawn again only now and then.
	keep := false
	if layer {
		page, drewAt, ok := dockCanvasWas(dk.lastNow)
		has := ok && page == out.Page
		if !has && before.State == dockStanding && before.Page == out.Page {
			// The page that stood alone is in the canvas as the cores drew it. (With the ring at rest in it
			// the renderer takes the ring out of the canvas in this frame: restUnderPut.)
			has, drewAt = true, dk.lastNow
		}
		keep = has && (!pageWanted || out.Moving || (out.Reveal <= dockSwapAt && now.Sub(drewAt) < dockPageEvery))
	}
	dk.shown = dk.shown || (pageWanted && out.Reveal > dockSwapAt)
	dk.pageUp, dk.holds = pageWanted, pageWanted && out.HoldsPage
	dockHolds.Store(dk.holds)
	dk.out, dk.lastNow = out, now
	dk.paged = dk.paged || pageWanted
	// A look with the turn's words on its page leaves them there when it has gone out, unless a page came.
	ran := dk.ran && (dk.paged || turnCentered())
	d.mu.Unlock()

	if out.State != before.State && gpu.StatsOn() {
		slog.Info("jarvis dock", "state", out.State, "from", before.State, "k", out.K, "f", out.F, "page", out.Page, "why", out.Why)
	}

	s.dock = dockView{out: out, layer: layer, keep: keep}
	if layer {
		s.dock.ring = eqFor(dockRingPhase(s.phase), nightNow(now), now)
	}
	switch {
	case pageWanted:
		s.dock.page = want
		s.phase, s.heard, s.reply = "idle", "", ""
	case ran && !out.Active && !out.Overlay && s.phase == "lingering" && s.failed == "":
		// The ring has gone out with the machine; what it left on the screen is not to linger as the
		// turn screen the machine has no hand in. (A request that failed is to be read: it stays.)
		s.phase, s.heard, s.reply = "idle", "", ""
	}
	s.dock.pace = out.Overlay && (out.Active || out.Moving)
}

// dockRingPhase is the turn's phase for the ring drawn over a page: at rest once the talk is over.
func dockRingPhase(phase string) string {
	if phase == "idle" || phase == "" {
		return "lingering"
	}
	return phase
}
