//go:build !dot && !panel

package screen

import (
	"errors"
	"image"
	"log/slog"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// Surfaces: small shaders the GPU draws over parts of the page (hardware/gpu fx_surfaces.go), which the helper
// goes on drawing by itself for a moment after a request. The page is not drawn again for them. The first
// frame with them is an ordinary Present with SetSurfaces before it (the canvas is copied then); the requests
// that keep them going are RenewSurfaces, which say the canvas is as that frame left it and send nothing but
// the request.

// surfacePass is the frame program that shows the canvas as it is, which the surfaces are drawn over: the
// helper needs a frame program in the slot for any overlay, and the ring's own (slot 0) is not asked for here.
// Slots below the add-ons' are echod's.
var surfacePass = gpu.FxProgram{Slot: 1, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"}

// SurfaceReport is what became of the last frame with surfaces (or of a renewal): Used is whether there was
// one, Results what the helper said of each surface (same positions as were given), Err why the frame has none
// (the helper's refusal, a set refused before anything was sent, ErrNoSurfaces for a helper from before them).
// A frame whose surfaces failed was shown without them.
type SurfaceReport struct {
	Used    bool
	Results []gpu.SurfaceResult
	Err     error
}

// ErrNoRenewal is RenewSurfaces' answer when the last thing on the panel was not a frame with surfaces (or the
// GPU does not draw it): nothing was sent.
var ErrNoRenewal = errors.New("screen: no frame with surfaces to renew")

// surfaceState is the surfaces' share of gpuState.
type surfaceState struct {
	next   []*gpu.AddonLook // for the next Present, once (SetSurfaces)
	live   bool             // the last thing shown was a frame with surfaces, whose canvas the helper holds
	src    *image.RGBA      // what that frame showed
	off    bool             // the helper cannot draw surfaces: none are asked of it again
	report SurfaceReport    // the last frame's, until taken
}

// SetSurfaces has the next Present, if the GPU draws the panel, draw s over the page, once; nil or none asks
// for none. It reports whether the GPU can: false where the cores draw the panel, the helper refused effects or
// cannot draw surfaces. s must have been checked (gpu.AddonLook): a set the helper's package refuses is shown
// as a frame without it, and the report says why.
func (d *Device) SetSurfaces(s []*gpu.AddonLook) bool {
	d.yieldMu.Lock()
	defer d.yieldMu.Unlock()
	sf := &d.gpuPath.surf
	if d.gpu == nil || d.gpuPath.fxOff || sf.off {
		sf.next = nil
		return false
	}
	sf.next = s
	return true
}

// TakeSurfaces is the report of the last frame with surfaces, once.
func (d *Device) TakeSurfaces() SurfaceReport {
	d.yieldMu.Lock()
	defer d.yieldMu.Unlock()
	r := d.gpuPath.surf.report
	d.gpuPath.surf.report = SurfaceReport{}
	return r
}

// RenewSurfaces asks the helper for the surfaces s again, over the canvas the last frame with surfaces gave it:
// the page is not drawn again and the canvas not sent. It says ErrNoRenewal (and sends nothing) when the last
// thing shown was not such a frame. The error of a failed request is in the report, and the surfaces are not
// asked for again until a frame with them is.
func (d *Device) RenewSurfaces(s []*gpu.AddonLook) SurfaceReport {
	d.yieldMu.Lock()
	defer d.yieldMu.Unlock()
	sf := &d.gpuPath.surf
	if d.gpu == nil || !sf.live || len(s) == 0 {
		return SurfaceReport{Err: ErrNoRenewal}
	}
	o := &gpu.Overlay{Frame: surfacePass, Surfaces: s, Kept: true}
	frame := sf.report // the last frame's, not yet taken by the display: a renewal leaves it be
	err := d.presentOverlay(sf.src, o)
	r := sf.report
	sf.report = frame
	switch {
	case err == nil:
	case surfaceRefusal(err):
		d.surfaceFailed(err)
		r.Err = err
	default:
		d.leaveGPU(err)
		r.Err = err
	}
	return r
}

// surfaceRefusal is whether err is the helper's (or the set's) refusal of surfaces, which leaves it running.
func surfaceRefusal(err error) bool {
	return errors.Is(err, gpu.ErrNoSurfaces) || errors.Is(err, gpu.ErrSurfaceSet) || isRefusal(err)
}

// withSurfaces is o with the surfaces s over it (a copy; o may be nil, then the frame is the canvas as it is).
func withSurfaces(o *gpu.Overlay, s []*gpu.AddonLook) *gpu.Overlay {
	if o == nil {
		return &gpu.Overlay{Frame: surfacePass, Surfaces: s}
	}
	c := *o
	c.Surfaces = s
	return &c
}

// surfaceFailed notes a frame whose surfaces the helper refused: it was shown without them.
func (d *Device) surfaceFailed(err error) {
	sf := &d.gpuPath.surf
	sf.live = false
	if errors.Is(err, gpu.ErrNoSurfaces) {
		sf.off = true
		slog.Info("screen: the GPU helper cannot draw surfaces; frames without them")
	}
}
