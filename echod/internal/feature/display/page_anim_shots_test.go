//go:build linux && !dot && !spot

package display

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// With PAGES_ANIM_SHOTS (a directory) and PAGES_ANIM_HELPER (the real techo5-gpu, built for this machine) set,
// the animations are drawn by the real helper on the software renderer over the stills of the sample pages,
// and written as PNGs: six frames of each animation (and of each sky), and the frames of a three second GIF
// (ten a second) in a directory of its own, to be put together outside. The helper's panel is a file
// (TECHO5_GPU_FB_TEST), so what is read back is what the panel would show. The time of each draw is logged.

// animPass is the frame program that shows the canvas as it is, which the surfaces are drawn over.
var animPass = gpu.FxProgram{Slot: 1, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"}

type shotRig struct {
	t      *testing.T
	disp   *gpu.Display
	canvas *image.RGBA
	fb     string
	w, h   int
	dir    string
}

func newShotRig(t *testing.T, dir string) *shotRig {
	t.Helper()
	w, h := show8Wide, show8High
	fb := filepath.Join(t.TempDir(), "fb")
	if err := os.WriteFile(fb, make([]byte, w*h*4), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TECHO5_GPU_FB_TEST", fmt.Sprintf("%dx%d:%s", w, h, fb))
	t.Setenv("LIBGL_ALWAYS_SOFTWARE", "1")
	t.Setenv("TECHO5_GPU_CLOCK", "off")
	gpu.SetHelperPath(os.Getenv("PAGES_ANIM_HELPER"))
	t.Cleanup(func() { gpu.Stop(nil); gpu.SetHelperPath("/nonexistent/techo5-gpu") })
	d, canvas, err := gpu.OpenDisplay(w, h, false)
	if err != nil {
		t.Fatalf("the real helper: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return &shotRig{t: t, disp: d, canvas: canvas, fb: fb, w: w, h: h, dir: dir}
}

// panel reads what the panel shows now.
func (s *shotRig) panel() *image.RGBA {
	b, err := os.ReadFile(s.fb)
	if err != nil {
		s.t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, s.w, s.h))
	for i := 0; i+3 < s.w*s.h*4; i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = b[i+2], b[i+1], b[i], 255
	}
	return img
}

// show presents the canvas with the looks over it and says the panel and what the helper said of each.
func (s *shotRig) show(looks ...*gpu.AddonLook) (*image.RGBA, []gpu.SurfaceResult) {
	s.t.Helper()
	res, err := s.disp.FxPresentSurfaces(s.canvas, &gpu.Overlay{Frame: animPass, Surfaces: looks})
	if err != nil {
		s.t.Fatalf("present: %v (%+v)", err, res)
	}
	for i, r := range res {
		if r.Err != nil || r.State != gpu.SurfaceDrawn {
			s.t.Fatalf("surface %d: state %v, %v", i, r.State, r.Err)
		}
	}
	return s.panel(), res
}

func (s *shotRig) save(img image.Image, name string) {
	s.t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		s.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(s.dir, name)), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, name), b.Bytes(), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// crop is the part of img around at, pad pixels more on each side, scaled up by k (nearest).
func crop(img *image.RGBA, at image.Rectangle, pad, k int) *image.RGBA {
	r := at.Inset(-pad).Intersect(img.Rect)
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			out.SetRGBA(x, y, img.RGBAAt(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// sideBySide is a above b, for a frame that shows the still and the animation together.
func sideBySide(a, b image.Image) *image.RGBA {
	w := a.Bounds().Dx() + b.Bounds().Dx() + 8
	out := image.NewRGBA(image.Rect(0, 0, w, max(a.Bounds().Dy(), b.Bounds().Dy())))
	draw.Draw(out, out.Rect, image.NewUniform(image.Black), image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, a.Bounds().Dx(), a.Bounds().Dy()), a, a.Bounds().Min, draw.Src)
	draw.Draw(out, image.Rect(a.Bounds().Dx()+8, 0, w, b.Bounds().Dy()), b, b.Bounds().Min, draw.Src)
	return out
}

func TestPageAnimShots(t *testing.T) {
	dir, helper := os.Getenv("PAGES_ANIM_SHOTS"), os.Getenv("PAGES_ANIM_HELPER")
	if dir == "" || helper == "" {
		t.Skip("PAGES_ANIM_SHOTS and PAGES_ANIM_HELPER are not set")
	}
	useCommand(t)
	rig := newShotRig(t, dir)
	r := newRenderer(rig.canvas)
	ink := pageInks(false)
	names := []string{"clear", "cloudy", "rain", "heavy-rain", "snow", "sleet", "fog", "storm", "wind"}

	var worst time.Duration
	note := func(what string, res []gpu.SurfaceResult) {
		for _, s := range res {
			worst = max(worst, s.Drawn.Last)
			t.Logf("%s: draw %v", what, s.Drawn.Last)
		}
	}

	// The sky: each state in the place for now, six frames 0.9 s apart over the still, the still beside them,
	// and thirty frames of a GIF.
	for state := skyClear; state <= skyWind; state++ {
		pg := animSampleWeather(r, [6]int{state, skyRain, skySnow, skyClear, skyCloudy, skyFog})
		at := slotAt(t, r, "weather.now")
		still, _ := rig.show()
		if state == skyClear {
			rig.save(still, "sample-weather.png")
		}
		stillCrop := crop(still, at, 12, 3)
		base := 10 * time.Second
		if state == skyStorm {
			base = 23 * time.Second // the glow of the lightning, for the start value 7, comes between 23 and 30 s
		}
		for k := 0; k < 6; k++ {
			img, res := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: "sky"}, state, 7, at, pg.In, false, base+time.Duration(k)*900*time.Millisecond, 1))
			note(fmt.Sprintf("sky %s %d", names[state], k), res)
			rig.save(sideBySide(stillCrop, crop(img, at, 12, 3)), fmt.Sprintf("sky-%s-%d.png", names[state], k+1))
		}
		var means []float64
		gifBase := 20 * time.Second
		if state == skyStorm {
			gifBase = 23 * time.Second
		}
		for k := 0; k < 30; k++ {
			img, _ := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: "sky"}, state, 7, at, pg.In, false, gifBase+time.Duration(k)*100*time.Millisecond, 1))
			rig.save(crop(img, at, 12, 3), fmt.Sprintf("gif/sky-%s/%02d.png", names[state], k))
			means = append(means, meanLuma(img, at))
		}
		t.Logf("sky %s: the mean brightness of the place swings by %.2f within any second (of 255)", names[state], swing(means, 10))
	}
	_ = ink

	// The pulse, over the rain map's home point; the glow, along the calendar's next appointment.
	for _, c := range []struct {
		name, anim string
		sample     func(*renderer) (*pageBuilder, image.Rectangle)
	}{{"pulse", "pulse", animSampleRadar}, {"glow", "glow", animSampleCalendar}} {
		pg, at := c.sample(r)
		still, _ := rig.show()
		stillCrop := crop(still, at, 12, 3)
		for k := 0; k < 6; k++ {
			img, res := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: c.anim}, 0, 7, at, pg.In, false, time.Duration(k)*time.Second, 1))
			note(c.name+" "+fmt.Sprint(k), res)
			rig.save(sideBySide(stillCrop, crop(img, at, 12, 3)), fmt.Sprintf("%s-%d.png", c.name, k+1))
		}
		var means []float64
		for k := 0; k < 30; k++ {
			img, _ := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: c.anim}, 0, 7, at, pg.In, false, 20*time.Second+time.Duration(k)*100*time.Millisecond, 1))
			rig.save(crop(img, at, 12, 3), fmt.Sprintf("gif/%s/%02d.png", c.name, k))
			means = append(means, meanLuma(img, at))
		}
		t.Logf("%s: the mean brightness of the place swings by %.2f within any second (of 255)", c.name, swing(means, 10))
	}
	t.Logf("the slowest draw of a frame: %v (the budget %v)", worst, gpu.AddonBudget)

	// The time of a draw at 120x120 and at 64x64 pixels, by the helper's own meter: the median of 40 draws, the
	// slowest of the states for the sky, the first draw (which compiles) left out.
	for _, side := range []int{120, 64} {
		at := image.Rect(100, 100, 100+side, 100+side)
		for _, c := range []struct {
			name  string
			state int
		}{{"sky", skyClear}, {"sky", skyCloudy}, {"sky", skyRain}, {"sky", skyPour}, {"sky", skySnow}, {"sky", skySleet}, {"sky", skyFog}, {"sky", skyStorm}, {"sky", skyWind}, {"pulse", 0}, {"glow", 0}} {
			var ds []time.Duration
			for k := 0; k < 41; k++ {
				_, res := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: c.name}, c.state, 7, at, ink, false, time.Duration(k)*137*time.Millisecond+23*time.Second, 1))
				if k > 0 {
					ds = append(ds, res[0].Drawn.Last)
				}
			}
			slices.Sort(ds)
			t.Logf("draw %dx%d %s state %d: median %v, slowest %v", side, side, c.name, c.state, ds[len(ds)/2], ds[len(ds)-1])
		}
	}
}

// meanLuma is the mean brightness (0 to 255) of the pixels of at.
func meanLuma(img *image.RGBA, at image.Rectangle) float64 {
	sum, n := 0.0, 0
	for y := at.Min.Y; y < at.Max.Y; y++ {
		for x := at.Min.X; x < at.Max.X; x++ {
			c := img.RGBAAt(x, y)
			sum += 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			n++
		}
	}
	return sum / float64(n)
}

// swing is the most the series moves, highest less lowest, within any run of n values: the flicker, which the
// animations hold to a change a second can show.
func swing(v []float64, n int) float64 {
	worst := 0.0
	for i := 0; i+n <= len(v); i++ {
		lo, hi := v[i], v[i]
		for _, x := range v[i : i+n] {
			lo, hi = min(lo, x), max(hi, x)
		}
		worst = max(worst, hi-lo)
	}
	return worst
}

// slotAt is the place name of the renderer's last frame.
func slotAt(t *testing.T, r *renderer, name string) image.Rectangle {
	t.Helper()
	for _, s := range r.pageSlotsAt() {
		if s.Name == name {
			return s.At
		}
	}
	t.Fatalf("no place %s in %v", name, r.pageSlotsAt())
	return image.Rectangle{}
}
