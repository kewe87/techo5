//go:build linux && !dot && !spot

package display

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

// TestMain lets the stand-in helper (hardware/gpu/gputest) be started from this test binary.
func TestMain(m *testing.M) {
	gputest.Main()
	os.Exit(m.Run())
}

// The looks the animator makes are taken by the gpu package's own checks (rectangles, numbers, program slots,
// no overlap, the pixel total) and by a helper that draws surfaces: all of them drawn, then the renewals that
// send only the request. The panel is the Show 8's, the canvas turned.
func TestAnimLooksAreTakenByTheHelperAndRenewedWithoutTheCanvas(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	looks := rg.step()
	if len(looks) != 2 {
		t.Fatalf("%d looks", len(looks))
	}
	log := gputest.Use(t, gputest.Config{Panel: fmt.Sprintf("%dx%d", show8High, show8Wide), Surfaces: true})
	d, _, err := gpu.OpenDisplay(show8Wide, show8High, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	pass := gpu.FxProgram{Slot: 1, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"}

	res, err := d.FxPresentSurfaces(nil, &gpu.Overlay{Frame: pass, Surfaces: looks})
	if err != nil {
		t.Fatalf("the frame: %v", err)
	}
	for i, r := range res {
		if r.State != gpu.SurfaceDrawn || r.Err != nil {
			t.Errorf("surface %d: %v, %v", i, r.State, r.Err)
		}
	}
	for i := 0; i < 4; i++ {
		rg.now = rg.now.Add(250 * time.Millisecond)
		rg.a.mu.Lock()
		l := rg.a.requestLocked(rg.now)
		rg.a.mu.Unlock()
		if _, err := d.FxPresentSurfaces(nil, &gpu.Overlay{Frame: pass, Surfaces: l, Kept: true}); err != nil {
			t.Fatalf("renewal %d: %v", i, err)
		}
	}
	reqs := log.Ops("fxpresent")
	if len(reqs) != 5 || strings.Contains(reqs[0], "kept=true") {
		t.Fatalf("requests: %v", reqs)
	}
	for _, r := range reqs[1:] {
		if !strings.Contains(r, "kept=true") {
			t.Errorf("a renewal sends the canvas: %s", r)
		}
	}
	if n := len(log.Ops("present")); n != 0 {
		t.Errorf("%d plain presents: the page was presented again", n)
	}
}
