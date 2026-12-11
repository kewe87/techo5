//go:build !dot && !spot

package display

import (
	"sync"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The GPU's effects over the page (hardware/gpu fx.go): a look the GPU draws this frame, where the helper
// takes effects, gives its overlay here as the page is drawn on the cores without it, and the frame's
// Present takes it. Where the GPU cannot (the cores draw the panel, or the helper refused an effect), a
// look is drawn on the cores as it always was.
var fxOverlay struct {
	mu      sync.Mutex
	ok      bool // the GPU draws the panel and takes effects
	pending *gpu.Overlay
}

// fxOverlayBegin starts a frame: whether the GPU can draw its effects, and an overlay given in a frame
// that was never presented is let go, so it does not show over another page.
func fxOverlayBegin(ok bool) {
	fxOverlay.mu.Lock()
	fxOverlay.ok, fxOverlay.pending = ok, nil
	fxOverlay.mu.Unlock()
}

// fxOverlayReady is whether a look can be given to the GPU in this frame.
func fxOverlayReady() bool {
	fxOverlay.mu.Lock()
	defer fxOverlay.mu.Unlock()
	return fxOverlay.ok
}

// fxOverlaySet gives the GPU this frame's overlay, drawn with the next present. The page under it is
// whatever the cores have drawn, copied afresh.
func fxOverlaySet(o *gpu.Overlay) {
	fxOverlay.mu.Lock()
	fxOverlay.pending = o
	fxOverlay.mu.Unlock()
}

// fxOverlayTake is the overlay for the frame being presented, once; nil when the frame has none.
func fxOverlayTake() *gpu.Overlay {
	fxOverlay.mu.Lock()
	defer fxOverlay.mu.Unlock()
	o := fxOverlay.pending
	fxOverlay.pending = nil
	return o
}
