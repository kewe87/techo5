//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

func jarvisGPUView(phase string, level float64) *eqView {
	l := make([]float64, eqBands)
	for i := range l {
		l[i] = level
	}
	return &eqView{level: l, peak: l, style: "jarvis", phase: phase}
}

// The ring's numbers for the GPU are the state jarvisNow worked out, in the places the program reads
// them, and the levels the ticks rise with.
func TestJarvisGPUOverlayGivesTheRingsNumbers(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("replying", 0.5)
	jarvisNow(jarvisFor("replying", false), "replying", now, 3)
	jarvisNow(jarvisFor("replying", false), "replying", now.Add(40*time.Millisecond), 3.04)
	st := jarvisState
	line, hot, _, gain := jarvisColors(false, 0, color.RGBA{5, 8, 12, 255})

	o := jarvisGPUOverlay(640, 400, 190, v, line, hot, gain, now.Add(40*time.Millisecond))
	if o.Frame.Slot != 0 || o.Frame.Kind != gpu.FxFrame || o.Frame.Src != jarvisFrameSource {
		t.Errorf("frame program: %+v", o.Frame)
	}
	if len(o.Params) != jarvisParams {
		t.Fatalf("%d lines of numbers, want %d", len(o.Params), jarvisParams)
	}
	if o.Every <= 0 || o.For < o.Every {
		t.Errorf("the GPU draws the frame again every %v for %v", o.Every, o.For)
	}
	p := o.Params
	if p[0] != [4]float32{640, 400, 190, float32(st.look.bright)} {
		t.Errorf("middle, scale and brightness: %v", p[0])
	}
	if p[1][0] != float32(st.rotO) || p[1][1] != float32(st.rotI) || p[1][2] != float32(st.rotT) {
		t.Errorf("the turns: %v, want %v %v %v", p[1], st.rotO, st.rotI, st.rotT)
	}
	if want := float32(turnEnergy(v) * st.look.voice); p[2][2] != want || want == 0 {
		t.Errorf("the voice: %v, want %v", p[2][2], want)
	}
	if p[4][0] != float32(st.look.mouth) || p[4][1] != float32(gain) || p[4][2] != 1 {
		t.Errorf("mouth, gain and the scale: %v", p[4])
	}
	if p[5][0] != float32(st.look.spin) || p[5][1] != float32(-1.8*st.look.spin) {
		t.Errorf("how fast the segments and the coils turn: %v", p[5])
	}
	if p[7][0] != float32(line.R)/255 || p[7][2] != float32(line.B)/255 || p[8][1] != float32(hot.G)/255 {
		t.Errorf("colors: %v %v", p[7], p[8])
	}
	// 18 levels the ticks rise with, each the voice's level times how far the rings follow it; the two
	// numbers after them are not levels.
	for i := range 18 {
		if got := p[9+i/4][i%4]; got != float32(0.5*st.look.voice) {
			t.Fatalf("level %d is %v, want %v", i, got, 0.5*st.look.voice)
		}
	}
	if p[13][2] != 0 || p[13][3] != 0 {
		t.Errorf("past the levels: %v", p[13])
	}
}

// With the GPU the page is drawn without the ring, which is asked of the GPU; without it the caller draws
// the ring on the cores.
func TestDrawJarvisGPUNeedsTheGPU(t *testing.T) {
	t.Cleanup(func() { fxOverlayBegin(false) })
	ground := color.RGBA{5, 8, 12, 255}
	band := image.Rect(0, 0, 640, 400)
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("listening", 0.4)

	fresh := func() *image.RGBA {
		img := image.NewRGBA(band)
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = ground.R, ground.G, ground.B, 255
		}
		return img
	}

	fxOverlayBegin(false)
	img := fresh()
	if drawJarvisGPU(img, band, v, false, now, ground) {
		t.Error("the GPU was said to draw the ring with no GPU")
	}
	if fxOverlayTake() != nil {
		t.Error("an overlay was given with no GPU")
	}

	fxOverlayBegin(true)
	img = fresh()
	if !drawJarvisGPU(img, band, v, false, now, ground) {
		t.Fatal("the ring was not left to the GPU")
	}
	if fxOverlayTake() == nil {
		t.Error("no overlay was given for the GPU")
	}
	// The page has the rules either side of the ring; the middle is left for the GPU.
	if img.RGBAAt(320, 200) != ground {
		t.Errorf("the ring's middle was drawn on the cores: %v", img.RGBAAt(320, 200))
	}
	rules := 0
	for x := 0; x < 640; x++ {
		if img.RGBAAt(x, 200) != ground {
			rules++
		}
	}
	if rules == 0 {
		t.Error("the page's rules were not drawn")
	}
}

// A light ground has dark lines with no glow, which the program does not draw: the cores do.
func TestDrawJarvisGPULeavesALightGroundToTheCores(t *testing.T) {
	t.Cleanup(func() { fxOverlayBegin(false) })
	fxOverlayBegin(true)
	band := image.Rect(0, 0, 640, 400)
	img := image.NewRGBA(band)
	if drawJarvisGPU(img, band, jarvisGPUView("listening", 0.4), false, time.Now(), color.RGBA{240, 240, 235, 255}) {
		t.Error("a light ground was left to the GPU")
	}
	if fxOverlayTake() != nil {
		t.Error("an overlay was given for a light ground")
	}
}

// An overlay given in a frame that was never presented does not show over the next page.
func TestAnOverlayNeverPresentedIsLetGo(t *testing.T) {
	t.Cleanup(func() { fxOverlayBegin(false) })
	fxOverlayBegin(true)
	fxOverlaySet(&gpu.Overlay{})
	fxOverlayBegin(true)
	if fxOverlayTake() != nil {
		t.Error("an overlay from an earlier frame was taken")
	}
}
