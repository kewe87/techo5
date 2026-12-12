//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// TestWriteJarvisTurnFrames renders the Jarvis turn screen's ring (turn_jarvis.go) as the frames of a
// turn.pack for the add-on that carries it. The ring's light is drawn on black and turned into
// transparency, so the frames lie on whatever ground the turn page has. It writes nothing unless
// JARVIS_FRAMES_OUT names a folder; JARVIS_FRAMES_SIDE sets the frames' side (336 by default).
//
// Each frame is the ring alone, square, with no header: the add-on's turn.json puts the heading under
// the ring itself (the phase's name, or J.A.R.V.I.S. for the answer), so a name drawn into the frame
// would be a second one and, on done and failed, would stay as a "Replying" the phase no longer is.
// The 29 frames:
//
//	spin_0..7   the coils turning against the segments by one dash: a loop for listening and replying,
//	            and spin_0 alone for the turn done
//	think_0..11 thinking, the arcs and the sweep making one turn, the coils turning with them
//	ear_0..3    listening, what the voice adds to the ring (the ticks rising, the inner ring swelling)
//	mouth_0..3  replying, what the answer adds (the main ring, the core and the ticks)
//	warn        a request that came to nothing
//
// The loud frames are only the light the voice adds to the ring at rest, so they lie over the looping
// frames without drawing it twice. Level 0 adds nothing and is a frame as small as is allowed.
func TestWriteJarvisTurnFrames(t *testing.T) {
	dir := os.Getenv("JARVIS_FRAMES_OUT")
	if dir == "" {
		t.Skip("JARVIS_FRAMES_OUT is not set")
	}
	side := 336
	if v, err := strconv.Atoi(os.Getenv("JARVIS_FRAMES_SIDE")); err == nil {
		side = v
	}
	w, h := side, side
	R := float64(side) / 2 / jarvisReach
	cx, cy := w/2, h/2
	grid := jarvisGridFor(int(R))
	black := color.RGBA{0, 0, 0, 255}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	blank := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
		return img
	}
	levels := func(l float64) []float64 {
		out := make([]float64, eqBands)
		for i := range out {
			out[i] = l
		}
		return out
	}
	ring := func(j jarvisRing, warn float64) *image.RGBA {
		img := blank()
		j.px, j.scale = 1/R, true
		j.prepare()
		line, hot, glows, gain := jarvisColors(false, warn, black)
		j.paint(img, grid, cx, cy, line, hot, glows, gain)
		return img
	}
	// toNRGBA turns light on black into a picture with transparency: the brightest channel is the
	// opacity, and the color is what is left of it.
	toNRGBA := func(img *image.RGBA) *image.NRGBA {
		out := image.NewNRGBA(img.Rect)
		for i := 0; i < len(img.Pix); i += 4 {
			r, g, b := img.Pix[i], img.Pix[i+1], img.Pix[i+2]
			a := max(r, g, b)
			if a == 0 {
				continue
			}
			out.Pix[i] = uint8(int(r) * 255 / int(a))
			out.Pix[i+1] = uint8(int(g) * 255 / int(a))
			out.Pix[i+2] = uint8(int(b) * 255 / int(a))
			out.Pix[i+3] = a
		}
		return out
	}
	save := func(name string, img *image.NRGBA) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	saveRing := func(name string, j jarvisRing, warn float64) {
		save(name, toNRGBA(ring(j, warn)))
	}
	// added is what the loud ring has over the same ring at rest, never less than none: the light only.
	added := func(loud, rest jarvisRing) *image.NRGBA {
		a, b := ring(loud, 0), ring(rest, 0)
		for i := 0; i < len(a.Pix); i += 4 {
			for c := range 3 {
				a.Pix[i+c] = uint8(max(int(a.Pix[i+c])-int(b.Pix[i+c]), 0))
			}
		}
		return toNRGBA(a)
	}

	const rotO, rotI = 0.1, 0.37
	for i := range 8 {
		saveRing(fmt.Sprintf("spin_%d", i), jarvisRing{
			rotO: rotO, rotI: rotI - 0.1*float64(i)/8, bright: 0.95, level: levels(0),
		}, 0)
	}
	th := jarvisFor("thinking", false)
	for i := range 12 {
		turn := float64(i) / 12
		saveRing(fmt.Sprintf("think_%d", i), jarvisRing{
			rotO: rotO, rotI: rotI - 0.3*turn, sweepAt: turn, sweep: th.sweep, bright: th.bright,
			think: th.think, rotT: turn, level: levels(0),
		}, 0)
	}
	rest := jarvisRing{rotO: rotO, rotI: rotI, bright: 0.95, level: levels(0)}
	ear, mouth := jarvisFor("listening", false), jarvisFor("replying", false)
	empty := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	save("ear_0", empty)
	save("mouth_0", empty)
	for k := 1; k < 4; k++ {
		l := float64(k) / 3
		save(fmt.Sprintf("ear_%d", k), added(jarvisRing{
			rotO: rotO, rotI: rotI, e: l * ear.voice, bright: 0.95, voice: ear.voice, level: levels(l), ear: ear.ear,
		}, rest))
		save(fmt.Sprintf("mouth_%d", k), added(jarvisRing{
			rotO: rotO, rotI: rotI, e: l * mouth.voice, bright: 0.95, voice: mouth.voice, level: levels(l),
			ear: mouth.ear, mouth: mouth.mouth,
		}, rest))
	}
	failed := jarvisFor("failed", true)
	saveRing("warn", jarvisRing{rotO: rotO, rotI: rotI, bright: failed.bright, level: levels(0)}, failed.warn)
}
