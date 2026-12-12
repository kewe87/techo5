//go:build linux

package gpu

import "os"

// StatsEnv is the switch for counting the frames on the panel: set to 1 in the daemon's environment, the
// frames the display tags (Overlay.Tag) are counted by the helper (techo5-gpu's "frames" lines on stderr,
// which it has of the daemon) and by the screen (its "screen frames window" lines). Off, nothing is
// tagged, nothing counted and nothing said.
const StatsEnv = "TECHO5_FXSTATS"

// statsForced is set at link time (-ldflags "-X .../hardware/gpu.statsForced=1") for a test build that counts
// without the daemon's environment; "1" is on, anything else leaves it to StatsEnv.
var statsForced = ""

// StatsOn is whether the frames are to be counted (StatsEnv, or a build that forces it).
func StatsOn() bool { return statsForced == "1" || os.Getenv(StatsEnv) == "1" }
