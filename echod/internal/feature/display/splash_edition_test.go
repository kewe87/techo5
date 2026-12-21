//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// splashFrame draws the splash of a panel w by h at elapsed, and where the edition line goes under it.
func splashFrame(t *testing.T, w, h int, elapsedSeconds float64) (*renderer, *splash) {
	t.Helper()
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, w, h)))
	s := newSplash(w, h)
	if s == nil {
		t.Fatal("the splash has no mark")
	}
	r.drawSplash(s, time.Duration(elapsedSeconds*float64(time.Second)))
	return r, s
}

// editionInk counts the pixels in a band of rows, across the middle of the panel, that are not the splash's ground
// and are near the color given (or any color, for nil).
func editionInk(r *renderer, y0, y1 int, near *color.RGBA) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := r.w/2 - r.s(140); x < r.w/2+r.s(140); x++ {
			c := r.dst.RGBAAt(x, y)
			if c == navy {
				continue
			}
			if near != nil && !editionNear(c, *near, 40) {
				continue
			}
			n++
		}
	}
	return n
}

func editionNear(a, b color.RGBA, d int) bool {
	diff := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return diff(a.R, b.R) <= d && diff(a.G, b.G) <= d && diff(a.B, b.B) <= d
}

// Under the mark's wordmark there is a line of text, in the splash's teal, and nothing else: on the
// Show 8's and the Show 5's panels.
func TestTheSplashNamesTheEditionUnderTheWordmark(t *testing.T) {
	for _, p := range []struct {
		name string
		w, h int
	}{{"Show 8", 1280, 800}, {"Show 5", 960, 480}} {
		t.Run(p.name, func(t *testing.T) {
			r, s := splashFrame(t, p.w, p.h, 0)
			markBottom := s.at.Y + s.img.Bounds().Dy()
			base, end := r.editionRows(s)
			if end > r.h {
				t.Fatalf("the edition line ends at %d, off a panel %d high", end, r.h)
			}
			if got := editionInk(r, markBottom, end+1, &teal); got < 200 {
				t.Errorf("only %d teal pixels under the wordmark (rows %d to %d), want a line of text", got, markBottom, end)
			}
			if got := editionInk(r, markBottom, base-r.tiny.Metrics().Ascent.Ceil(), nil); got != 0 {
				t.Errorf("%d pixels between the wordmark and the line, want none", got)
			}
			if got := editionInk(r, end+1, r.h, nil); got != 0 {
				t.Errorf("%d pixels below the line, want none until the waiting message", got)
			}
		})
	}
}

// The line wears the Jarvis skin's cyan when that skin is on.
func TestTheEditionLineIsCyanInTheJarvisSkin(t *testing.T) {
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	if got := editionColor(); got != teal {
		t.Errorf("no skin: %v, want the splash's teal %v", got, teal)
	}
	if err := config.Set().Screen().Skin("jarvis"); err != nil {
		t.Fatal(err)
	}
	if got := editionColor(); got != jarvisCyan {
		t.Errorf("Jarvis skin: %v, want %v", got, jarvisCyan)
	}
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, 1280, 800)))
	s := newSplash(1280, 800)
	r.drawSplash(s, 0)
	markBottom := s.at.Y + s.img.Bounds().Dy()
	_, end := r.editionRows(s)
	if got := editionInk(r, markBottom, end+1, &jarvisCyan); got < 200 {
		t.Errorf("only %d cyan pixels under the wordmark", got)
	}
}

// The waiting message goes under the edition line where both fit (the Show 8), and the line gives way
// to it where they do not (the Show 5), so the two are never drawn over each other.
func TestTheWaitingMessageAndTheEditionDoNotOverlap(t *testing.T) {
	r, s := splashFrame(t, 1280, 800, waitingAfter.Seconds())
	if !r.editionFits(s, true) {
		t.Fatal("a Show 8 has no room for the line and the message")
	}
	_, end := r.editionRows(s)
	if got := editionInk(r, end+1, end+r.s(waitingGap)-r.tiny.Metrics().Ascent.Ceil(), nil); got != 0 {
		t.Errorf("%d pixels between the edition line and the waiting message, want none", got)
	}
	if got := editionInk(r, end+r.s(waitingGap)-r.tiny.Metrics().Ascent.Ceil(), r.h, nil); got == 0 {
		t.Error("the waiting message is not drawn under the edition line")
	}

	r, s = splashFrame(t, 960, 480, 0)
	if !r.editionFits(s, false) || r.editionFits(s, true) {
		t.Errorf("a Show 5: the line fits alone %v and with the message %v, want true and false", r.editionFits(s, false), r.editionFits(s, true))
	}
}
