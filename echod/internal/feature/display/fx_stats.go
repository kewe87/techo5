//go:build !dot && !spot

package display

import "github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"

// fxStateRing is the state a frame of the ring is counted under (gpu.Overlay.Tag, in the low three bits;
// the turn's phase is above them) while the ring has no states of its own.
const fxStateRing = 7

// fxStatsTag is the tag the GPU counts a frame of the ring under: state, and the turn's phase above it
// (0 listening, 1 thinking, 2 replying, 3 lingering, 4 any other). 0, which counts nothing, unless the
// frames are being counted (gpu.StatsOn).
func fxStatsTag(state uint32, phase string) uint32 {
	if !gpu.StatsOn() {
		return 0
	}
	p := uint32(4)
	switch phase {
	case "listening":
		p = 0
	case "thinking":
		p = 1
	case "replying":
		p = 2
	case "lingering":
		p = 3
	}
	return state&7 | p<<3
}
