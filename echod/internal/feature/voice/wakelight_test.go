package voice

import (
	"sync"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/wakeword"
)

// drawn collects the states whatever draws a turn would act on: the ones not marked Unshown.
type drawn struct {
	mu     sync.Mutex
	states []State
	all    []State
}

func watchDrawn(t *testing.T) *drawn {
	t.Helper()
	d := &drawn{}
	cancel := Changed.Listen(func(s State) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.all = append(d.all, s)
		if !s.Unshown {
			d.states = append(d.states, s)
		}
	})
	t.Cleanup(cancel)
	return d
}

func (d *drawn) phases() (out []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.states {
		out = append(out, s.Phase)
	}
	return out
}

// heldRig opens a checked wake's turn by driving handle directly, and fails unless the ring has an
// animation to show at all, or a dark ring would prove nothing.
func heldRig(t *testing.T) (*wakeRig, *chimeRecorder, *drawn) {
	t.Helper()
	_, r, rec, _ := setupCheckedWakeRig(t)
	if wakeword.Effect(0) == "" {
		t.Fatal("slot 1 has no ring effect in this setup")
	}
	d := watchDrawn(t)
	r.handle(event{kind: evStart, slot: 0, woke: true, at: r.at})
	if r.phase != phaseListening {
		t.Fatalf("phase = %s, want listening", r.phase)
	}
	return r, rec, d
}

func lit(r *wakeRig) bool { return r.claim.Showing().Effect != "" }

func assertDark(t *testing.T, r *wakeRig, d *drawn) {
	t.Helper()
	if lit(r) {
		t.Fatalf("ring shows %q, want dark", r.claim.Showing().Effect)
	}
	if got := d.phases(); len(got) != 0 {
		t.Fatalf("screen was told %v, want nothing", got)
	}
}

func assertShown(t *testing.T, r *wakeRig, d *drawn) {
	t.Helper()
	if !lit(r) {
		t.Fatal("ring is dark, want the listening effect")
	}
	if got := d.phases(); len(got) != 1 || got[0] != phaseListening.String() {
		t.Fatalf("screen was told %v, want [listening]", got)
	}
}

func TestWakeLightTurnedDownShowsNothing(t *testing.T) {
	r, rec, d := heldRig(t)
	assertDark(t, r, d)
	// Whatever is told that a turn is open hears it at once.
	if r.Phase() != phaseListening || len(d.all) != 1 || d.all[0].Phase != phaseListening.String() {
		t.Fatalf("phase=%s states=%v, want listening told unshown", r.Phase(), d.all)
	}
	r.handle(event{kind: evWakeRejected})
	if r.phase != phaseIdle {
		t.Fatalf("phase = %s, want idle", r.phase)
	}
	assertDark(t, r, d)
	r.handle(event{kind: evChimeFallback})
	assertDark(t, r, d)
	if r.lookTimer != nil || rec.count.Load() != 0 {
		t.Fatalf("lookTimer=%v chimes=%d after rejection", r.lookTimer != nil, rec.count.Load())
	}
}

func TestWakeLightShownWithTheChimeOnAccept(t *testing.T) {
	r, rec, d := heldRig(t)
	assertDark(t, r, d)
	r.handle(event{kind: evSTTStart})
	assertShown(t, r, d)
	if rec.count.Load() != 1 {
		t.Fatalf("chimes = %d, want 1 with the light", rec.count.Load())
	}
}

// The real timer, through Run, with a wake sound and without one.
func TestWakeLightShownAfterTheWait(t *testing.T) {
	for _, tone := range []config.Tone{config.ToneChirp, config.ToneNone} {
		t.Run(string(tone), func(t *testing.T) {
			was := wakeChimeFallback
			wakeChimeFallback = 150 * time.Millisecond
			t.Cleanup(func() { wakeChimeFallback = was })
			_, r, _, _ := setupCheckedWakeRig(t)
			if err := config.Set().Wake(0).Tone(tone); err != nil {
				t.Fatal(err)
			}
			d := watchDrawn(t)
			startChimeLoop(t, r)
			start := time.Now()
			r.post(event{kind: evStart, slot: 0, woke: true, at: r.at})
			waitPhase(t, r.conversation, phaseListening)
			for len(d.phases()) == 0 && time.Since(start) < 2*time.Second {
				time.Sleep(time.Millisecond)
			}
			if got := d.phases(); len(got) != 1 || got[0] != phaseListening.String() {
				t.Fatalf("screen was told %v, want [listening]", got)
			}
			if took := time.Since(start); took < wakeChimeFallback {
				t.Fatalf("shown after %v, before the %v wait was over", took, wakeChimeFallback)
			}
		})
	}
}

// Without a wake sound the light still waits.
func TestWakeLightHeldWithNoTone(t *testing.T) {
	_, r, _, _ := setupCheckedWakeRig(t)
	if err := config.Set().Wake(0).Tone(config.ToneNone); err != nil {
		t.Fatal(err)
	}
	d := watchDrawn(t)
	r.handle(event{kind: evStart, slot: 0, woke: true, at: r.at})
	assertDark(t, r, d)
	r.handle(event{kind: evSTTStart})
	assertShown(t, r, d)
}

func TestWakeLightAtOnceWithoutACheck(t *testing.T) {
	cases := map[string]struct {
		check bool
		start event
	}{
		"no voice support": {false, event{kind: evStart, woke: true}},
		"button":           {true, event{kind: evStart}},
		"follow-up":        {true, event{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, r, _, _ := setupCheckedWakeRig(t)
			r.wakeWordAudio.Store(tc.check)
			d := watchDrawn(t)
			if name == "follow-up" {
				r.start(nextTurn{slot: 0, followUp: true})
			} else {
				e := tc.start
				e.at = r.at
				r.handle(e)
			}
			assertShown(t, r, d)
			if r.lookHeld || r.lookTimer != nil {
				t.Fatal("an unchecked turn is held")
			}
		})
	}
}

// Ending a held turn leaves no light and no timer; a failure is still said.
func TestWakeLightAbortWhileHeld(t *testing.T) {
	cases := map[string]struct {
		exit event
		said bool
	}{
		"cancel":    {event{kind: evCancel}, false},
		"duplicate": {event{kind: evError, code: errDuplicate}, false},
		"run end":   {event{kind: evRunEnd}, false},
		"failed":    {event{kind: evError, code: "stt-failed"}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r, _, d := heldRig(t)
			r.handle(tc.exit)
			if r.phase != phaseIdle || r.lookHeld || r.lookTimer != nil {
				t.Fatalf("phase=%s held=%v timer=%v", r.phase, r.lookHeld, r.lookTimer != nil)
			}
			if lit(r) {
				t.Fatalf("ring still shows %q", r.claim.Showing().Effect)
			}
			if got := d.phases(); (len(got) != 0) != tc.said {
				t.Fatalf("screen was told %v, want something said: %v", got, tc.said)
			}
		})
	}
}

// A screen already drawing an announced question is told the turn ended, or it would keep it.
func TestWakeLightTurnedDownLetsGoOfAQuestion(t *testing.T) {
	_, r, _, _ := setupCheckedWakeRig(t)
	d := watchDrawn(t)
	r.handle(event{kind: evAnnouncing, reply: 1, text: "shall I?"})
	r.handle(event{kind: evStart, slot: 0, woke: true, at: r.at})
	r.handle(event{kind: evWakeRejected})
	got := d.phases()
	if len(got) != 2 || got[1] != phaseIdle.String() {
		t.Fatalf("screen was told %v, want [replying idle]", got)
	}
}

// Words heard or a reply mean the check is past, and an effect asked for meanwhile comes up with the turn.
func TestWakeLightShownByLaterSteps(t *testing.T) {
	r, _, d := heldRig(t)
	r.handle(event{kind: evHeard, text: "turn on the lights"})
	if got := d.phases(); len(got) < 2 || got[0] != phaseListening.String() || got[len(got)-1] != phaseThinking.String() {
		t.Fatalf("screen was told %v, want listening then thinking", got)
	}
	if !lit(r) || r.lookHeld {
		t.Fatalf("ring dark=%v held=%v", !lit(r), r.lookHeld)
	}

	r, _, _ = heldRig(t)
	r.showEffect(component.EffectNone)
	if !r.lookHeld || r.heldEffect != component.EffectNone {
		t.Fatalf("effect asked while held: held=%v effect=%q", r.lookHeld, r.heldEffect)
	}
	r.handle(event{kind: evSTTStart})
	if lit(r) {
		t.Fatalf("ring shows %q, want cleared as asked", r.claim.Showing().Effect)
	}
}

// A run that goes on to thinking before the verdict stays dark until it comes.
func TestWakeLightStaysDarkThroughThinking(t *testing.T) {
	r, _, d := heldRig(t)
	r.think()
	assertDark(t, r, d)
	r.handle(event{kind: evSTTStart})
	if got := d.phases(); len(got) != 2 || got[0] != phaseListening.String() || got[1] != phaseThinking.String() {
		t.Fatalf("screen was told %v, want [listening thinking]", got)
	}
	if !lit(r) {
		t.Fatal("ring is dark after acceptance")
	}
}
