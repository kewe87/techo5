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
// turn.pack for the add-on that carries it: the ring's light on black, turned into transparency, so the
// frames lie on whatever ground the turn page has. It writes nothing unless JARVIS_FRAMES_OUT names a
// folder; JARVIS_FRAMES_SIZE sets the side of a frame (320 by default).
//
//	ear_0..7    listening, the inner ring swelling with the voice heard, quiet to loud
//	think_0..11 thinking, the arcs and the sweep making one turn
//	mouth_0..7  replying, the main ring and the core swelling with the answer, quiet to loud
//	rest, warn  the turn done, and a request that came to nothing
func TestWriteJarvisTurnFrames(t *testing.T) {
	dir := os.Getenv("JARVIS_FRAMES_OUT")
	if dir == "" {
		t.Skip("JARVIS_FRAMES_OUT is not set")
	}
	side := 320
	if v, err := strconv.Atoi(os.Getenv("JARVIS_FRAMES_SIZE")); err == nil {
		side = v
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	R := float64(side) / 2 / jarvisReach
	black := color.RGBA{0, 0, 0, 255}
	levels := func(l float64) []float64 {
		out := make([]float64, eqBands)
		for i := range out {
			out[i] = l
		}
		return out
	}
	write := func(name string, j jarvisRing, warn float64) {
		img := image.NewRGBA(image.Rect(0, 0, side, side))
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
		j.px = 1 / R
		j.scale = true
		j.prepare()
		line, hot, glows, gain := jarvisColors(false, warn, black)
		j.paint(img, jarvisGridFor(int(R)), side/2, side/2, line, hot, glows, gain)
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
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, out); err != nil {
			t.Fatal(err)
		}
	}
	for k := range 8 {
		l := float64(k) / 7
		ear := jarvisFor("listening", false)
		write(fmt.Sprintf("ear_%d", k), jarvisRing{
			rotO: 0.1, rotI: 0.37, e: l * ear.voice, bright: ear.bright, voice: ear.voice,
			level: levels(l), ear: ear.ear,
		}, 0)
		mouth := jarvisFor("replying", false)
		write(fmt.Sprintf("mouth_%d", k), jarvisRing{
			rotO: 0.1, rotI: 0.37, e: l * mouth.voice, bright: mouth.bright, voice: mouth.voice,
			level: levels(l), ear: mouth.ear, mouth: mouth.mouth,
		}, 0)
	}
	for i := range 12 {
		turn := float64(i) / 12
		th := jarvisFor("thinking", false)
		write(fmt.Sprintf("think_%d", i), jarvisRing{
			rotO: 0.1, rotI: 0.37, sweepAt: turn, sweep: th.sweep, bright: th.bright,
			think: th.think, rotT: turn, level: levels(0),
		}, 0)
	}
	done := jarvisFor("done", false)
	write("rest", jarvisRing{rotO: 0.1, rotI: 0.37, bright: done.bright, level: levels(0)}, 0)
	failed := jarvisFor("failed", true)
	write("warn", jarvisRing{rotO: 0.1, rotI: 0.37, bright: failed.bright, level: levels(0)}, failed.warn)
}
