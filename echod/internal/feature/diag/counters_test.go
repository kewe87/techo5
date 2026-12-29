package diag

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/activity"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/metrics"
)

func TestEveryWakeTurnIsCountedOnce(t *testing.T) {
	turn := func(by activity.Trigger, ended activity.Ending, why activity.Reason) activity.Report {
		return activity.Report{Trigger: by, Ended: ended, Reason: why}
	}
	for _, c := range []struct {
		name               string
		r                  activity.Report
		accepted, rejected float32
	}{
		{"answered", turn(activity.WakeWord, activity.Answered, ""), 1, 0},
		{"stopped", turn(activity.WakeWord, activity.Canceled, activity.Stopped), 1, 0},
		{"failed", turn(activity.WakeWord, activity.Failed, ""), 1, 0},
		{"nothing said", turn(activity.WakeWord, activity.NoSpeech, ""), 0, 1},
		{"said no", turn(activity.WakeWord, activity.Canceled, activity.WakeRejected), 0, 1},
		{"another device's", turn(activity.WakeWord, activity.Canceled, activity.AnsweredElsewhere), 0, 0},
		{"button", turn(activity.Button, activity.Answered, ""), 0, 0},
		{"follow-up with nothing said", turn(activity.FollowUp, activity.NoSpeech, ""), 0, 0},
		{"announcement's question", turn(activity.HomeAssistant, activity.Answered, ""), 0, 0},
	} {
		n := newCounters(true, true)
		n.turn(c.r)
		n.sample(metrics.Reader{Root: t.TempDir()}, func() uint64 { return 0 })
		if n.accepted.Get() != c.accepted || n.rejected.Get() != c.rejected {
			t.Errorf("%s: accepted %v, rejected %v; want %v and %v", c.name, n.accepted.Get(), n.rejected.Get(),
				c.accepted, c.rejected)
		}
	}
}

func TestCountersPublishWhatHappened(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sys/class/net/wlan0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := func(changes int, up string) {
		t.Helper()
		for name, body := range map[string]string{"carrier_changes": strconv.Itoa(changes), "carrier": up} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := newCounters(true, true)
	dropped := uint64(0)
	sample := func() { c.sample(metrics.Reader{Root: root}, func() uint64 { return dropped }) }

	link(2, "1")
	sample()
	c.turnedDown()
	dropped = 3
	link(4, "1") // gone and back between two samples
	sample()
	sample()
	if c.reconnects.Get() != 1 || c.dropouts.Get() != 3 || c.rejected.Get() != 1 || c.accepted.Get() != 0 {
		t.Errorf("reconnects %v, dropouts %v, rejected %v, accepted %v; want 1, 3, 1, 0",
			c.reconnects.Get(), c.dropouts.Get(), c.rejected.Get(), c.accepted.Get())
	}
}

// Each time the link comes back counts once, however the samples fall around it, and its first
// appearance does not.
func TestReconnectsAreTheTimesTheLinkCameBack(t *testing.T) {
	type at struct {
		changes uint64
		up      bool
		want    uint64
	}
	for name, steps := range map[string][]at{
		"seen down, then down and back": {{2, true, 0}, {3, false, 0}, {3, false, 0}, {4, true, 1}, {4, true, 1}},
		"twice between samples":         {{2, true, 0}, {6, true, 2}},
		"down at the next sample":       {{2, true, 0}, {5, false, 1}, {6, true, 2}},
		"not yet joined at the start":   {{0, false, 0}, {1, true, 0}, {3, true, 1}},
		"joined and lost in one gap":    {{0, false, 0}, {2, false, 0}, {3, true, 1}},
		"two joins before the second":   {{0, false, 0}, {3, true, 1}},
		"a new interface":               {{40, true, 0}, {1, true, 1}, {3, true, 2}},
		"a new interface, not yet back": {{40, true, 0}, {0, false, 0}, {1, true, 1}},
	} {
		var l linkCount
		for i, s := range steps {
			if got := l.sample(s.changes, s.up); got != s.want {
				t.Errorf("%s, step %d: %d reconnects, want %d", name, i, got, s.want)
				break
			}
		}
	}
}

func TestACountThatCannotBeToldIsNotOffered(t *testing.T) {
	if got := len(newCounters(false, false).entities()); got != 2 {
		t.Errorf("%d entities, want the two wake counts", got)
	}
	c := newCounters(true, true)
	if got := len(c.entities()); got != 4 {
		t.Errorf("%d entities, want 4", got)
	}
	if !c.accepted.DisabledByDefault || c.rejected.DisabledByDefault || c.reconnects.DisabledByDefault || c.dropouts.DisabledByDefault {
		t.Error("only the accepted wake words come disabled")
	}
}
