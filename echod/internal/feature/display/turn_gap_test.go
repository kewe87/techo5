//go:build !dot && !spot

package display

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// useTurnStyle sets the turn screen for a test and puts it back.
func useTurnStyle(t *testing.T, style string) {
	t.Helper()
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	t.Cleanup(func() { _ = config.Set().Screen().TurnStyle("") })
	if err := config.Set().Screen().TurnStyle(style); err != nil {
		t.Fatal(err)
	}
}

// The idle between a turn and the follow-up that opens 30 to 50 ms after it is not the turn being over:
// a page asked for waits turnGap after the last change of the state before it takes the screen.
func TestAPageWaitsOutTheIdleBetweenFollowUps(t *testing.T) {
	useTurnStyle(t, "jarvis")
	now := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	until := now.Add(weatherShow)

	for _, c := range []struct {
		name  string
		since time.Duration // the last change of state, before now
		left  time.Duration
	}{
		{"a frame after it", 30 * time.Millisecond, turnGap - 30*time.Millisecond},
		{"the longest gap in the log", 50 * time.Millisecond, turnGap - 50*time.Millisecond},
		{"just short of the gap", turnGap - time.Millisecond, time.Millisecond},
		{"the gap over", turnGap, 0},
		{"long after", time.Minute, 0},
	} {
		if got := turnGapLeft(now, now.Add(-c.since)); got != c.left {
			t.Errorf("%s: %v of the gap left, want %v", c.name, got, c.left)
		}
	}
	if got := turnGapLeft(now, time.Time{}); got != 0 {
		t.Errorf("no turn yet: %v of the gap left, want none", got)
	}

	for _, c := range []struct {
		name  string
		phase string
		until time.Time
		left  time.Duration
		owns  bool
	}{
		{"idle after the gap", "idle", until, 0, true},
		{"lingering after the gap", "lingering", until, 0, true},
		{"idle inside the gap", "idle", until, turnGap / 2, false},
		{"lingering inside the gap", "lingering", until, turnGap / 2, false},
		{"listening", "listening", until, 0, false},
		{"thinking", "thinking", until, 0, false},
		{"replying", "replying", until, 0, false},
		{"idle past its time", "idle", now, 0, false},
	} {
		if got := pageOwns(c.phase, now, c.until, c.left); got != c.owns {
			t.Errorf("%s: owns %v, want %v", c.name, got, c.owns)
		}
	}
}

// Under a cue the page is up through the whole turn, so no page is held back for a gap.
func TestACueLeavesAPageNoGap(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	for _, style := range []string{"jarvis", "orb", ""} {
		useTurnStyle(t, style)
		if got := turnGapLeft(now, now.Add(-30*time.Millisecond)); got == 0 {
			t.Errorf("turn screen %q: no gap for a page, want one", style)
		}
	}
	for _, style := range []string{"cue", "captions", "rainbow"} {
		if style == "rainbow" && !hasRainbow {
			continue
		}
		useTurnStyle(t, style)
		if got := turnGapLeft(now, now.Add(-30*time.Millisecond)); got != 0 {
			t.Errorf("turn screen %q: %v of a gap for a page, want none", style, got)
		}
	}
}

// A weather question's turn and the two follow-ups after it, as the log has them. At each end of a turn
// the state is idle for a moment, and the forecast asked for is up from the first of them: it shows at
// the last only. The times are the test's own, set on the state the way changed() records them.
func TestAWeatherQuestionsFollowUpsKeepTheTurnScreen(t *testing.T) {
	useTurnStyle(t, "jarvis")
	d := &Display{poke: make(chan struct{}, 1)}
	t0 := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	asked := "what is the weather tonight"

	// at is the state as changed() recorded it, stamped t0 plus off.
	at := func(st voice.State, off time.Duration) {
		d.changed(st)
		d.mu.Lock()
		d.viewAt = t0.Add(off)
		d.mu.Unlock()
	}
	shows := func(off time.Duration) bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return pageOwns("lingering", t0.Add(off), d.weatherUntil, turnGapLeft(t0.Add(off), d.viewAt))
	}
	sec := time.Second
	ms := time.Millisecond

	at(voice.State{Phase: "listening"}, 0)
	at(voice.State{Phase: "thinking", Heard: asked}, 6*sec)
	at(voice.State{Phase: "replying", Heard: asked, Reply: "Rain. Shall I show it?"}, 8*sec)
	at(voice.State{Phase: "idle", Heard: asked, Reply: "Rain. Shall I show it?"}, 22*sec)
	d.mu.Lock()
	armed := !d.weatherUntil.IsZero()
	// changed() counts weatherShow from the real clock; the test's is its own.
	d.weatherUntil = t0.Add(22*sec + weatherShow)
	d.mu.Unlock()
	if !armed {
		t.Fatal("the question did not bring the forecast up at the end of its turn")
	}
	if shows(22*sec + 40*ms) {
		t.Error("the forecast showed in the 40 ms before the first follow-up")
	}
	at(voice.State{Phase: "listening"}, 22*sec+40*ms)
	at(voice.State{Phase: "idle", Heard: "yes", Reply: "On the screen."}, 31*sec)
	if shows(31*sec + 30*ms) {
		t.Error("the forecast showed in the 30 ms before the second follow-up")
	}
	at(voice.State{Phase: "listening"}, 31*sec+30*ms)
	at(voice.State{Phase: "idle", Heard: "no", Reply: "Fine."}, 38*sec)
	if shows(38*sec + turnGap - ms) {
		t.Error("the forecast showed before the last turn had been over for the gap")
	}
	if !shows(38*sec + turnGap) {
		t.Error("the forecast did not come once the last turn had been over for the gap")
	}
}

// The calendar a voice command opened is the same page: held back in the idle between turns, up once the
// gap is over. (The forecast's frame is display.frame(), which has no seam to test through; its test is
// pageOwns above.)
func TestTheCalendarWaitsOutTheGapToo(t *testing.T) {
	useTurnStyle(t, "jarvis")
	now := time.Date(2026, 12, 12, 8, 32, 0, 0, time.Local)
	d := &Display{poke: make(chan struct{}, 1), calUntil: now.Add(time.Minute), calMonth: firstOfMonth(now)}
	for _, c := range []struct {
		since time.Duration
		up    bool
	}{{30 * time.Millisecond, false}, {turnGap, true}} {
		d.viewAt = now.Add(-c.since)
		s := scene{now: now, phase: "lingering"}
		d.calendarScene(&s, now)
		if s.showCalendar != c.up {
			t.Errorf("%v after the last change of state: calendar up %v, want %v", c.since, s.showCalendar, c.up)
		}
	}
}
