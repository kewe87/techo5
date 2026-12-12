//go:build !dot && !spot

package display

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The ring's frames are tagged for the GPU's count only with the switch on; the tag is the state, and the
// turn's phase above it.
func TestRingFramesAreTaggedOnlyWithTheSwitch(t *testing.T) {
	tag := func(state, phase string) uint32 { return dockTag(state, phase) }

	t.Setenv(gpu.StatsEnv, "")
	for _, phase := range []string{"listening", "thinking", "replying", "lingering", "idle"} {
		if got := tag(dockFull, phase); got != 0 {
			t.Errorf("switch off, %s: tag %d, want none", phase, got)
		}
	}

	t.Setenv(gpu.StatsEnv, "1")
	for phase, want := range map[string]uint32{
		"listening": 1 | 0<<3, "thinking": 1 | 1<<3, "replying": 1 | 2<<3, "lingering": 1 | 3<<3, "idle": 1 | 4<<3,
	} {
		if got := tag(dockFull, phase); got != want {
			t.Errorf("switch on, %s: tag %d, want %d", phase, got, want)
		}
	}
}

// The frames are counted under the machine's state: 1 to 5 for the ring's, 6 for the page alone, 7 for
// the ring as it is with no machine (a failure's, say).
func TestRingFramesAreTaggedByTheMachinesState(t *testing.T) {
	t.Setenv(gpu.StatsEnv, "1")
	for state, want := range map[string]uint32{
		dockFull: 1, dockDocking: 2, dockDocked: 3, dockFading: 4, dockUndocking: 5, dockStanding: 6, dockNone: 7, "": 7,
	} {
		if got := dockTag(state, "replying"); got != want|2<<3 {
			t.Errorf("state %q: tag %d, want %d", state, got, want|2<<3)
		}
	}
}
