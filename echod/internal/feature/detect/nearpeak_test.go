package detect

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/lib/wake"
)

// nearRig is an engine with a wake word in slot 0 judged against cutoff.
func nearRig(t *testing.T, cutoff float64) *Engine {
	t.Helper()
	fakes(t)
	e := New(StopSlot+1, nil)
	e.Threshold = func(int) float64 { return cutoff }
	if err := e.Use(0, model("hey_jarvis", wake.KindMicroWakeWord)); err != nil {
		t.Fatalf("Use(0): %v", err)
	}
	return e
}

func TestANearPeakIsKnownWhileTheWordIsStillSaid(t *testing.T) {
	e := nearRig(t, 0.7)
	at := time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC)
	judgeSlot(e, 0, 0.4, at)
	if _, _, _, ok := e.NearPeak(0, at); ok {
		t.Fatal("a score under NearMiss is no near miss")
	}
	judgeSlot(e, 0, 0.547, at.Add(20*time.Millisecond))
	judgeSlot(e, 0, 0.3, at.Add(40*time.Millisecond))
	// Well before the near miss line, which waits NearMissSettle from the peak.
	peak, cutoff, when, ok := e.NearPeak(0, at.Add(100*time.Millisecond))
	if !ok || peak != 0.547 || cutoff != 0.7 || !when.Equal(at.Add(20*time.Millisecond)) {
		t.Fatalf("NearPeak = %v against %v at %v, %v; want 0.547 against 0.7 at the peak", peak, cutoff, when, ok)
	}
	if _, _, _, ok := e.NearPeak(0, when.Add(nearRecall+time.Millisecond)); ok {
		t.Error("a peak older than nearRecall is still offered")
	}
}

// A higher score from a while ago does not hide a lower, newer word.
func TestANewNearPeakReplacesAStaleOne(t *testing.T) {
	e := nearRig(t, 0.7)
	at := time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC)
	judgeSlot(e, 0, 0.65, at)
	judgeSlot(e, 0, 0.55, at.Add(2*time.Second))
	peak, _, _, ok := e.NearPeak(0, at.Add(2*time.Second))
	if !ok || peak != 0.55 {
		t.Fatalf("NearPeak = %v, %v; want the newer 0.55", peak, ok)
	}
}

func TestAWordThatFiredIsNoNearPeak(t *testing.T) {
	e := nearRig(t, 0.7)
	at := time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC)
	judgeSlot(e, 0, 0.6, at)
	judgeSlot(e, 0, 0.9, at.Add(20*time.Millisecond))
	if _, _, _, ok := e.NearPeak(0, at.Add(30*time.Millisecond)); ok {
		t.Error("offered while the detection is held")
	}
	judgeSlot(e, 0, 0.6, at.Add(Hold+40*time.Millisecond)) // the hold ends: detected
	if _, _, _, ok := e.NearPeak(0, at.Add(Hold+50*time.Millisecond)); ok {
		t.Error("offered after the word fired")
	}
}

func TestATakenNearPeakSettlesTheSlot(t *testing.T) {
	e := nearRig(t, 0.7)
	at := time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC)
	judgeSlot(e, 0, 0.6, at)
	e.TakeNear(0, at.Add(300*time.Millisecond))
	if _, _, _, ok := e.NearPeak(0, at.Add(310*time.Millisecond)); ok {
		t.Error("offered again after it was taken")
	}
	judgeSlot(e, 0, 0.95, at.Add(320*time.Millisecond))
	e.mu.Lock()
	holding := e.slots[0].holding
	e.mu.Unlock()
	if holding {
		t.Error("the rest of the same utterance fired a second turn")
	}
}

func TestAMutedSlotOffersNoNearPeak(t *testing.T) {
	e := nearRig(t, 0.7)
	at := time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC)
	judgeSlot(e, 0, 0.6, at)
	e.Quiet(true)
	if _, _, _, ok := e.NearPeak(0, at); ok {
		t.Error("offered with the microphones cut")
	}
}

func TestOnlyAnIdleDeviceJoinsOnANearMiss(t *testing.T) {
	idle := heard{}
	if !mayJoinNear(0, idle, false) {
		t.Fatal("an idle device does not join")
	}
	for name, c := range map[string]struct {
		slot  int
		h     heard
		muted bool
	}{
		"muted":                   {0, idle, true},
		"ringing":                 {0, heard{ringing: true}, false},
		"in a turn":               {0, heard{turnOpen: true}, false},
		"on a call":               {0, heard{phase: phone.Talking, callWake: true}, false},
		"talking through":         {0, heard{talkBack: true}, false},
		"recording takes":         {0, heard{takes: true}, false},
		"speaking, replies off":   {0, heard{speaking: true}, false},
		"the stop word":           {StopSlot, idle, false},
		"the hang-up word's slot": {HangupSlot, idle, false},
	} {
		if mayJoinNear(c.slot, c.h, c.muted) {
			t.Errorf("%s: joins", name)
		}
	}
}
