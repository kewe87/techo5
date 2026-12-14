//go:build linux && !dot && !panel

package screen

import (
	"errors"
	"image"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

func surfaceLook(slot int, at image.Rectangle) *gpu.AddonLook {
	return &gpu.AddonLook{
		Program: gpu.FxProgram{Slot: slot, Kind: gpu.FxAddon, Src: "vec4 shade(vec2 p) { return vec4(0.0); }\n"},
		Rect:    at, Every: gpu.AddonEveryMin, For: gpu.AddonForMax,
	}
}

func opsOf(log *gputest.Log, op string) int { return len(log.Ops(op)) }

// The frame with surfaces copies the canvas once; the renewals after it send the request and nothing else, and
// say the canvas is the one the helper has. Any other frame ends them.
func TestSurfacesFirstFrameCarriesTheCanvasAndRenewalsOnlyTheRequest(t *testing.T) {
	d, log := gpuDevice(t, gputest.Config{Panel: "4x8", Surfaces: true})
	look := []*gpu.AddonLook{surfaceLook(gpu.AddonSlot0, image.Rect(0, 0, 2, 2))}

	if r := d.RenewSurfaces(look); !errors.Is(r.Err, ErrNoRenewal) || opsOf(log, "fxpresent") != 0 {
		t.Fatalf("a renewal before any frame: %v, %d requests", r.Err, opsOf(log, "fxpresent"))
	}
	if !d.SetSurfaces(look) {
		t.Fatal("the GPU does not take surfaces")
	}
	if err := d.Present(); err != nil {
		t.Fatal(err)
	}
	rep := d.TakeSurfaces()
	if !rep.Used || rep.Err != nil || len(rep.Results) != 1 || rep.Results[0].State != gpu.SurfaceDrawn {
		t.Fatalf("report of the frame: %+v", rep)
	}
	if again := d.TakeSurfaces(); again.Used {
		t.Error("the report is given twice")
	}
	if n := opsOf(log, "fxpresent"); n != 1 || strings.Contains(log.Ops("fxpresent")[0], "kept=true") {
		t.Fatalf("the frame's request: %v", log.Ops("fxpresent"))
	}
	frames := opsOf(log, "present")

	for i := 0; i < 5; i++ {
		if r := d.RenewSurfaces(look); r.Err != nil || len(r.Results) != 1 {
			t.Fatalf("renewal %d: %+v", i, r)
		}
	}
	reqs := log.Ops("fxpresent")
	if len(reqs) != 6 {
		t.Fatalf("%d requests, want 1 + 5: %v", len(reqs), reqs)
	}
	for _, r := range reqs[1:] {
		if !strings.Contains(r, "kept=true") {
			t.Errorf("a renewal that sends the canvas again: %s", r)
		}
	}
	if opsOf(log, "present") != frames {
		t.Errorf("the page was presented again for the renewals: %d, was %d", opsOf(log, "present"), frames)
	}

	// Any other frame ends them: the helper's canvas is no longer the page.
	if err := d.Present(); err != nil {
		t.Fatal(err)
	}
	n := opsOf(log, "fxpresent")
	if r := d.RenewSurfaces(look); !errors.Is(r.Err, ErrNoRenewal) || opsOf(log, "fxpresent") != n {
		t.Errorf("a renewal after a plain frame: %v, %d requests", r.Err, opsOf(log, "fxpresent")-n)
	}
}

// A decoder's frame between two frames with surfaces: it carries none, ends the renewals as any other frame
// does, and surfaces given for the next frame are not kept for the one after it.
func TestSurfacesEndedByADecodersFrame(t *testing.T) {
	d, log := gpuDevice(t, gputest.Config{Panel: "4x8", Surfaces: true})
	look := []*gpu.AddonLook{surfaceLook(gpu.AddonSlot0, image.Rect(0, 0, 2, 2))}
	video := func() {
		t.Helper()
		b := d.canvas.Bounds()
		f := gpu.MM21{BufW: 8, BufH: 4, Crop: image.Rect(0, 0, 8, 4), Dst: b, Linear: true}
		if err := d.PresentMM21(make([]byte, 8*4*3/2), f, image.Rectangle{}); err != nil {
			t.Fatal(err)
		}
	}
	d.SetSurfaces(look)
	if err := d.Present(); err != nil {
		t.Fatal(err)
	}
	if r := d.RenewSurfaces(look); r.Err != nil {
		t.Fatalf("a renewal after the frame with surfaces: %v", r.Err)
	}
	n := opsOf(log, "fxpresent")
	video()
	if opsOf(log, "nv12") != 1 {
		t.Fatalf("the decoder's frame was not shown: %v", log.Lines())
	}
	if r := d.RenewSurfaces(look); !errors.Is(r.Err, ErrNoRenewal) || opsOf(log, "fxpresent") != n {
		t.Errorf("a renewal over a decoder's frame: %v, %d requests", r.Err, opsOf(log, "fxpresent")-n)
	}
	// Given for the next frame and a decoder's comes first: the frame after it is a plain one.
	d.SetSurfaces(look)
	video()
	if err := d.Present(); err != nil {
		t.Fatal(err)
	}
	if got := opsOf(log, "fxpresent"); got != n {
		t.Errorf("surfaces given before a decoder's frame were drawn over the frame after it: %d requests, was %d", got, n)
	}
}

// A helper from before surfaces, a refusal of the set: the frame is shown without them, the GPU stays, and the
// report says why.
func TestSurfacesFailedLeaveTheFrameAndTheGPU(t *testing.T) {
	t.Run("old helper", func(t *testing.T) {
		d, log := gpuDevice(t, gputest.Config{Panel: "4x8"})
		look := []*gpu.AddonLook{surfaceLook(gpu.AddonSlot0, image.Rect(0, 0, 2, 2))}
		if !d.SetSurfaces(look) {
			t.Fatal("not taken before the helper was asked")
		}
		if err := d.Present(); err != nil {
			t.Fatal(err)
		}
		if rep := d.TakeSurfaces(); !errors.Is(rep.Err, gpu.ErrNoSurfaces) {
			t.Errorf("report: %+v", rep)
		}
		if d.gpu == nil {
			t.Error("the GPU was left for a helper that cannot draw surfaces")
		}
		if opsOf(log, "present") == 0 {
			t.Error("the frame was not shown plainly")
		}
		if d.SetSurfaces(look) {
			t.Error("surfaces are asked of a helper that said it cannot")
		}
	})
	t.Run("set refused", func(t *testing.T) {
		d, log := gpuDevice(t, gputest.Config{Panel: "4x8", Surfaces: true})
		over := []*gpu.AddonLook{
			surfaceLook(gpu.AddonSlot0, image.Rect(0, 0, 2, 2)),
			surfaceLook(gpu.AddonSlot0, image.Rect(1, 1, 3, 3)),
		}
		d.SetSurfaces(over)
		if err := d.Present(); err != nil {
			t.Fatal(err)
		}
		rep := d.TakeSurfaces()
		if !errors.Is(rep.Err, gpu.ErrSurfaceSet) || !errors.Is(rep.Err, gpu.ErrSurfaceOverlap) {
			t.Errorf("report: %+v", rep)
		}
		if d.gpu == nil || opsOf(log, "present") == 0 {
			t.Error("the frame was not shown plainly on the GPU")
		}
		if r := d.RenewSurfaces(over); !errors.Is(r.Err, ErrNoRenewal) {
			t.Errorf("a renewal after the failed frame: %v", r.Err)
		}
	})
}
