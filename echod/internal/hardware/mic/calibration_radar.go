//go:build dot && !donut && !cannoli

package mic

import (
	"sync"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// boardCalibration is the factory's per-microphone gains on the Echo 2nd gen (radar), read once. The
// Echo Dot 2nd gen shares this build and is left as it was: nil, nothing applied.
var boardCalibration = sync.OnceValue(func() []int32 {
	if !layout.Radar() {
		return nil
	}
	return readCalibration(Mics, layout.Idme)
})
