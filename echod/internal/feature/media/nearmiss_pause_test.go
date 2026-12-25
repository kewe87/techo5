package media

import (
	"path/filepath"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

// With music set to pause for a turn, a near miss only lowers the track: it is a guess, and a false one
// would cut a hole in the music. A turn that follows it pauses, and one that ends while a near miss
// still holds the music down leaves it playing, lowered.
func TestANearMissNeverPausesTheTrack(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	if err := config.Set().Media().OnTurn(config.OnTurnPause); err != nil {
		t.Fatal(err)
	}

	d := speaker.NewDriver(speaker.New())
	a := d.Backgrounds()
	s := NewStream(d, speaker.New(), func() {}, func(string) {})
	a.Took(s)

	state := func() (holds int, lowered bool) {
		s.mu.Lock()
		holds = s.holds
		s.mu.Unlock()
		s.write.Lock()
		defer s.write.Unlock()
		return holds, s.target < 1
	}
	step := func(what string, wantHolds int, wantLowered bool) {
		t.Helper()
		holds, lowered := state()
		// A paused track's level is nobody's business: it is set again before it is heard.
		if holds != wantHolds || (wantHolds == 0 && lowered != wantLowered) {
			t.Errorf("%s: holds=%d lowered=%v, want %d and %v", what, holds, lowered, wantHolds, wantLowered)
		}
	}

	a.Duck("near miss", true)
	step("a near miss", 0, true)
	a.Duck("turn", true)
	step("a turn after it", 1, false)
	a.Duck("turn", false)
	step("the turn over, the near miss not", 0, true)
	a.Duck("near miss", false)
	step("both over", 0, false)

	a.Duck("turn", true)
	a.Duck("near miss", true)
	a.Duck("near miss", false)
	step("a near miss during a turn", 1, false)
	a.Duck("turn", false)
	step("the turn over", 0, false)
}
