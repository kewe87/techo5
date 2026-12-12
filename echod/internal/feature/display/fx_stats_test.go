//go:build !dot && !spot

package display

import (
	"image/color"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The ring's frames are tagged for the GPU's count only with the switch on; the tag is the state, and the
// turn's phase above it.
func TestRingFramesAreTaggedOnlyWithTheSwitch(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	line, hot, _, gain := jarvisColors(false, 0, color.RGBA{5, 8, 12, 255})
	tag := func(phase string) uint32 {
		jarvisNow(jarvisFor(phase, false), phase, now, 3)
		return jarvisGPUOverlay(640, 400, 190, jarvisGPUView(phase, 0.5), line, hot, gain, now).Tag
	}

	t.Setenv(gpu.StatsEnv, "")
	for _, phase := range []string{"listening", "thinking", "replying", "lingering", "idle"} {
		if got := tag(phase); got != 0 {
			t.Errorf("switch off, %s: tag %d, want none", phase, got)
		}
	}

	t.Setenv(gpu.StatsEnv, "1")
	for phase, want := range map[string]uint32{
		"listening": 7 | 0<<3, "thinking": 7 | 1<<3, "replying": 7 | 2<<3, "lingering": 7 | 3<<3, "idle": 7 | 4<<3,
	} {
		if got := tag(phase); got != want {
			t.Errorf("switch on, %s: tag %d, want %d", phase, got, want)
		}
	}
}
