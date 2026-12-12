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

// A build that forces the count (-X statsForced=1) counts with no environment; any other value leaves it to
// the environment.
func TestStatsForcedAtLinkTime(t *testing.T) {
	t.Cleanup(func() { gpu.SetStatsForced("") })
	for _, c := range []struct {
		forced, env string
		want        bool
	}{
		{"", "", false}, {"", "1", true}, {"1", "", true}, {"1", "0", true}, {"0", "", false}, {"true", "", false}, {"0", "1", true},
	} {
		gpu.SetStatsForced(c.forced)
		t.Setenv(gpu.StatsEnv, c.env)
		if got := gpu.StatsOn(); got != c.want {
			t.Errorf("forced %q, %s=%q: %v, want %v", c.forced, gpu.StatsEnv, c.env, got, c.want)
		}
	}
}
