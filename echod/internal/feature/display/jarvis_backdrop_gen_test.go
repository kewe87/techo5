//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestWriteJarvisBackdrop renders the Jarvis skin's home clock backdrop (skin_jarvis.go) to a PNG, for the
// add-on that carries the skin as a picture. It writes nothing unless JARVIS_BACKDROP_OUT names the file;
// JARVIS_BACKDROP_W and JARVIS_BACKDROP_H set the size (1280 by 800, the Show 8's, by default).
func TestWriteJarvisBackdrop(t *testing.T) {
	out := os.Getenv("JARVIS_BACKDROP_OUT")
	if out == "" {
		t.Skip("JARVIS_BACKDROP_OUT is not set")
	}
	w, h := 1280, 800
	if v, err := strconv.Atoi(os.Getenv("JARVIS_BACKDROP_W")); err == nil {
		w = v
	}
	if v, err := strconv.Atoi(os.Getenv("JARVIS_BACKDROP_H")); err == nil {
		h = v
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	ground := color.RGBA{0x05, 0x08, 0x0c, 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = ground.R, ground.G, ground.B, 255
	}
	r := newRenderer(img)
	R := float64(h) * 0.36
	r.jarvisGrid(w/2, h/2, int(R*jarvisReach))
	jarvisAtRest(r, time.Unix(0, 0), w/2, h/2, R, jarvisBackdropGain)
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
