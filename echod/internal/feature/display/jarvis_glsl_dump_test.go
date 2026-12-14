//go:build !dot && !spot

package display

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// JARVIS_GLSL_DUMP names a folder to write what tools/gpu/test_fxshader.c needs to run the compositor's
// program on a software GL and check it against refCompose: the program, the header's strip, a page's
// layer, and, for each case, the numbers and the pixels to compare (what refCompose says, and how exact it
// is: "exact", or "atleast" for the ring's line, which the rest of the ring's glow lies over).
//
//	JARVIS_GLSL_DUMP=/tmp/glsl go test -run TestDumpCompositor ./internal/feature/display
func TestDumpCompositor(t *testing.T) {
	dir := os.Getenv("JARVIS_GLSL_DUMP")
	if dir == "" {
		t.Skip("JARVIS_GLSL_DUMP names the folder to write the program's inputs to")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	useTurnStyle(t, "jarvis")
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const w, h = show8Wide, show8High
	page := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			page.SetRGBA(x, y, color.RGBA{uint8(40 + x*180/w), uint8(30 + y*150/h), uint8((x*7 + y*3) % 200), 255})
		}
	}
	ground := color.RGBA{8, 10, 16, 255}
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, w, h)))
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("replying", 0)
	jarvisVoice.set = false
	jarvisNow(jarvisFor("replying", false), "replying", now, 3)
	in := jarvisTestIn(v, now)
	in.ground, in.corner, in.layer = ground, r.dockCorner(), true
	in.band = r.jarvisBand("")
	in.R = math.Round(float64(keptBand(in.band).Dy()) * jarvisBandOf)
	in.cx, in.cy = (in.band.Min.X+in.band.Max.X)/2, (in.band.Min.Y+in.band.Max.Y)/2
	in.strip = r.jarvisStripFor("RESPONDING", true)

	write("frame.glsl", []byte(jarvisFrameSource))
	write("page.rgba", page.Pix)
	write("strip.rgba", in.strip.pix)
	write("meta.txt", []byte(fmt.Sprintf("%d %d %d %d %d\n", w, h, in.strip.w, in.strip.h, jarvisParams)))

	still := func(k float64) [3]dockSpringParams {
		return [3]dockSpringParams{{Target: k, Omega: dockOmega}, {Target: 1, Omega: dockOmega}, {Target: 1, Omega: dockOmegaPage}}
	}
	type cs struct {
		springs [3]dockSpringParams
		t       float64
	}
	moving := [3]dockSpringParams{{Target: 1, A: -1, B: -dockOmega, Omega: dockOmega, X0: 0, V0: 0},
		{Target: 1, Omega: dockOmega}, {Target: 1, Omega: dockOmegaPage}}
	cases := []cs{
		{still(0), 0}, {still(0.25), 0}, {still(0.5), 0}, {still(0.75), 0}, {still(1), 0},
		{moving, 0.05}, {moving, 0.1}, {moving, 0.3},
	}
	for i, c := range cases {
		in.springs = c.springs
		o := jarvisGPUOverlay(in)
		pb := make([]byte, len(o.Params)*16)
		for j, p := range o.Params {
			for m, f := range p {
				binary.LittleEndian.PutUint32(pb[(j*4+m)*4:], math.Float32bits(f))
			}
		}
		write(fmt.Sprintf("case%d.params", i), pb)
		write(fmt.Sprintf("case%d.t", i), []byte(fmt.Sprintf("%.6f\n", c.t)))
		k, _, _ := refShown(o, c.t)
		cx, cy, R := refPlace(o, k)
		var probes []byte
		add := func(class string, x, y int) {
			if x < 0 || y < 0 || x >= w || y >= h {
				return
			}
			if class == "exact" && math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) <= 1.5*R {
				return // the ring, its shade and its glow are not what refCompose has
			}
			ref := refCompose(o, c.t, x, y, page)
			probes = append(probes, fmt.Sprintf("%s %d %d %.6f %.6f %.6f\n", class, x, y, ref[0], ref[1], ref[2])...)
		}
		for y := 0; y < in.strip.h; y++ {
			for x := 0; x < w; x += 3 {
				add("exact", x, y)
			}
		}
		for y := int(cy) - 15; y <= int(cy)+15; y++ {
			for x := 0; x < w; x += 2 {
				if math.Abs(float64(x)-cx) > 1.3*R {
					add("exact", x, y)
				}
			}
		}
		for y := 60; y < h; y += 37 {
			for x := 0; x < w; x += 41 {
				if math.Hypot(float64(x)-cx, float64(y)-cy) > 1.5*R && y > in.strip.h+16 && math.Abs(float64(y)-cy) > 16 {
					add("exact", x, y)
				}
			}
		}
		// The ring's line at 0.56 R, to the right and to the left of the middle, and straight up.
		add("atleast", int(cx+0.56*R), int(cy))
		add("atleast", int(cx-0.56*R), int(cy))
		add("atleast", int(cx), int(cy-0.56*R))
		write(fmt.Sprintf("case%d.probes", i), probes)
	}
	t.Logf("%d cases written to %s", len(cases), dir)
}
