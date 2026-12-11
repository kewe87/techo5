//go:build spot

package display

import (
	"image"
	"time"
)

// fxTurnDraw: the Spot draws an add-on's turn look on the cores.
func fxTurnDraw(band image.Rectangle, side int, energy float64, phase string, now time.Time) bool {
	return false
}
