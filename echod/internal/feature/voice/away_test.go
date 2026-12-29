package voice

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

// awayRig is a device whose Home Assistant pipeline is gone, with what a wake word gets written down: the
// times Home Assistant was said to be away, and the moments opened for the device's own words.
type awayRig struct {
	*watcher
	said    [][]speaker.Note
	windows []time.Duration
	linked  bool
}

func newAwayRig(t *testing.T) *awayRig {
	t.Helper()
	r := &awayRig{watcher: newWatcher(t, config.OnHA{})}
	countChimes(t)

	wasSay, wasLinked := sayAway, homeLinked
	sayAway = func(notes []speaker.Note) { r.said = append(r.said, notes) }
	homeLinked = func() bool { return r.linked }
	t.Cleanup(func() { sayAway, homeLinked = wasSay, wasLinked })
	t.Cleanup(Away.Listen(func(d time.Duration) { r.windows = append(r.windows, d) }))

	r.ready = false
	r.homeListens(true)
	r.homeListens(false)
	return r
}

func (r *awayRig) wake() {
	r.handle(event{kind: evStart, woke: true, at: r.at})
}

func TestAWakeWordWithHomeAssistantGoneIsToldSo(t *testing.T) {
	r := newAwayRig(t)
	got := shownStates(t)
	r.at = r.at.Add(awayAfter)
	r.wake()
	if len(r.said) != 1 {
		t.Fatalf("said %d times, want once", len(r.said))
	}
	if len(r.windows) != 1 || r.windows[0] != speaker.Length(r.said[0])+awayListen {
		t.Errorf("windows %v, want one of the sentence and %v", r.windows, awayListen)
	}
	want := State{Phase: "idle", Failed: FailedNotReady}
	if last := lastShown(t, got); last != want {
		t.Errorf("the screen was told %+v, want %+v", last, want)
	}
}

// A restart of Home Assistant or a change of Wi-Fi is not an outage: the failure sound stands, and the
// words still listen. Home Assistant back and gone again starts the count over.
func TestAShortGapIsNotToldAsAnOutage(t *testing.T) {
	r := newAwayRig(t)
	r.at = r.at.Add(awayAfter - time.Second)
	r.wake()
	if len(r.said) != 0 {
		t.Fatalf("after a short gap it said Home Assistant is away")
	}
	if len(r.windows) != 1 || r.windows[0] != awayListen {
		t.Errorf("windows %v, want one of %v", r.windows, awayListen)
	}

	r.homeListens(true)
	r.homeListens(false)
	r.at = r.at.Add(time.Minute)
	r.wake()
	if len(r.said) != 0 {
		t.Errorf("the count did not start over when Home Assistant came back")
	}
}

// Home Assistant connected with no voice pipeline for the device is not away.
func TestAConnectedHomeAssistantIsNotAway(t *testing.T) {
	r := newAwayRig(t)
	r.linked = true
	r.at = r.at.Add(time.Hour)
	r.wake()
	if len(r.said) != 0 {
		t.Errorf("said Home Assistant is away with it connected")
	}
}

// Nothing is said, and nothing listens, for a turn nobody asked for with a wake word: a button, a
// follow-up.
func TestOnlyAWakeWordIsToldHomeAssistantIsGone(t *testing.T) {
	r := newAwayRig(t)
	r.at = r.at.Add(time.Hour)
	r.handle(event{kind: evStart, at: r.at})
	r.start(nextTurn{followUp: true, woke: true, at: r.at})
	if len(r.said) != 0 || len(r.windows) != 0 {
		t.Errorf("said %d, windows %v, want none", len(r.said), r.windows)
	}
}

func TestWithHomeAssistantThereNothingChanges(t *testing.T) {
	r := newAwayRig(t)
	r.at = r.at.Add(time.Hour)
	r.ready = true
	r.homeListens(true)
	r.ha.start = func(string) error { return nil }
	r.ha.stop = func() error { return nil }
	r.wake()
	if r.phase != phaseListening {
		t.Errorf("phase %s, want listening", r.phase)
	}
	if len(r.said) != 0 || len(r.windows) != 0 {
		t.Errorf("said %d, windows %v, want none", len(r.said), r.windows)
	}
}

func TestTheHelpTurnedOffLeavesTheFailureSound(t *testing.T) {
	r := newAwayRig(t)
	if err := config.Set().AwayHelp(false); err != nil {
		t.Fatal(err)
	}
	r.at = r.at.Add(time.Hour)
	r.wake()
	if len(r.said) != 0 || len(r.windows) != 0 {
		t.Errorf("turned off: said %d, windows %v, want none", len(r.said), r.windows)
	}
}

// The sentence waits for a wake sound that is still playing: sounds are mixed, not queued.
func TestTheSentenceComesAfterTheWakeSound(t *testing.T) {
	r := newAwayRig(t)
	r.at = r.at.Add(time.Hour)
	r.wake()
	if len(r.said) != 1 {
		t.Fatalf("said %d times", len(r.said))
	}
	wait := r.wakeSoundLeft(nextTurn{})
	if first := r.said[0][0]; wait <= 0 || first.Clip != nil || first.Freq != 0 || first.Ms != int(wait/time.Millisecond) {
		t.Errorf("first note %+v, want a rest of %v", first, wait)
	}
	if left := r.wakeSoundLeft(nextTurn{chimed: r.at.Add(-time.Minute)}); left != 0 {
		t.Errorf("a wake sound long over leaves %v to wait", left)
	}
}

// The sentence is there in English and German, and goes by the screen's language; another language gets
// the notes.
func TestTheSentenceGoesByTheScreenLanguage(t *testing.T) {
	config.Use(t.TempDir() + "/state.json")
	length := map[string]time.Duration{}
	for _, lang := range []string{"", "en", "de", "fr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		length[lang] = speaker.Length(noHomeSpeech())
	}
	if length["en"] < time.Second || length["de"] < time.Second || length[""] != length["en"] || length["de"] == length["en"] {
		t.Errorf("lengths %v", length)
	}
	if length["fr"] != 0 || speaker.Length(speaker.NoHomeSound()) != speaker.Length(speaker.ToneNoHome) {
		t.Errorf("a language with no sentence: %v, and the sound is %v long", length["fr"], speaker.Length(speaker.NoHomeSound()))
	}
}
