//go:build linux

package gpu_test

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The frames are counted only when the daemon's environment says 1.
func TestStatsOnlyWithTheSwitch(t *testing.T) {
	for value, want := range map[string]bool{"": false, "0": false, "true": false, "1": true} {
		t.Setenv(gpu.StatsEnv, value)
		if got := gpu.StatsOn(); got != want {
			t.Errorf("%s=%q: %v, want %v", gpu.StatsEnv, value, got, want)
		}
	}
}
