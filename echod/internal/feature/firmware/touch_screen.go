//go:build !dot

package firmware

import (
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
)

// watchTouch notes every time a finger lands or lifts, so a tap between two looks is not missed, until
// stop is called.
func watchTouch() (stop func()) {
	return touch.Get().Down.Listen(func(bool) {
		now := time.Now()
		touchedAt.Store(&now)
	})
}

func fingerDown() bool { return touch.Get().Touched() }
