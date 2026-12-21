//go:build !dot && !spot

package display

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// With Show what was heard the words stand under the ring, clear of it, on every panel: not while it still
// listens, at any length, and never the answer. HEARD_PREVIEW names a folder for the pictures.
func TestJarvisShowsWhatWasHeardWhenAsked(t *testing.T) {
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	at := time.Date(2026, 12, 10, 20, 0, 0, 0, time.Local)
	l, p := eqVoice(0.6, 2)
	long := "Turn on the porch light and the light in the hall, close the blinds in the living room, and then tell me how warm it is going to be tomorrow in the afternoon"
	for _, panel := range showPanels() {
		draw := func(on bool, phase, heard, reply, failed string, night bool) *image.RGBA {
			if err := config.Set().Screen().TurnHeard(on); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rect(0, 0, panel.wide, panel.high))
			jarvisState.set = false
			newRenderer(img).draw(scene{now: at, phase: phase, heard: heard, reply: reply, failed: failed,
				eq: &eqView{level: l, peak: p, style: "jarvis", phase: phase, night: night}})
			return img
		}
		for _, c := range []struct{ name, phase, heard, failed string }{
			{"short", "thinking", "Turn on the porch light", ""}, {"long", "replying", long, ""},
			{"failed", "lingering", long, voice.FailedTimeout}, {"night", "thinking", "Turn on the porch light", ""},
		} {
			night := c.name == "night"
			with, without := draw(true, c.phase, c.heard, "It is on.", c.failed, night), draw(false, c.phase, c.heard, "It is on.", c.failed, night)
			top := panel.high
			for y := 0; y < panel.high && top == panel.high; y++ {
				if !bytes.Equal(with.Pix[y*with.Stride:(y+1)*with.Stride], without.Pix[y*with.Stride:(y+1)*with.Stride]) {
					top = y
				}
			}
			r := newRenderer(with)
			band := r.jarvisBand(failedLine(c.failed))
			under := (band.Min.Y+band.Max.Y)/2 + int(float64(band.Dy())*jarvisBandOf*jarvisScale)
			if top == panel.high || top < under {
				t.Errorf("%s %s: the words begin at %d, the ring ends at %d of %d", panel.name, c.name, top, under, panel.high)
			}
			if dir := os.Getenv("HEARD_PREVIEW"); dir != "" {
				f, err := os.Create(filepath.Join(dir, panel.name+"-"+c.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				_ = png.Encode(f, with)
				f.Close()
			}
		}
		if !bytes.Equal(draw(true, "listening", "before", "", "", false).Pix, draw(false, "listening", "before", "", "", false).Pix) {
			t.Errorf("%s: words while it listens", panel.name)
		}
		if !bytes.Equal(draw(true, "replying", "", "It is on.", "", false).Pix, draw(false, "replying", "", "It is on.", "", false).Pix) {
			t.Errorf("%s: the answer is on the page", panel.name)
		}
	}
}
