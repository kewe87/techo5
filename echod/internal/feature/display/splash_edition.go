//go:build !dot && !spot

package display

import (
	"image/color"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/brand"
)

const (
	// The edition under the wordmark, in the Show 5's pixels: the gap below the mark's picture, the
	// extra space between its letters, and the gap before the waiting message when that follows it.
	editionGap   = 6
	editionTrack = 3
	waitingGap   = 34
)

// editionColor is the edition line's: the Jarvis skin's cyan (jarvisCyan, the accent of
// skinpacks/jarvis.json) when that skin is on, and the splash's own teal, the arcs' color, otherwise.
func editionColor() color.RGBA {
	if config.Get().Screen.Skin == "jarvis" {
		return jarvisCyan
	}
	return teal
}

// editionRows is where the edition line goes under the mark's picture: its baseline, and the bottom of
// its letters.
func (r *renderer) editionRows(s *splash) (baseline, end int) {
	m := r.tiny.Metrics()
	baseline = s.at.Y + s.img.Bounds().Dy() + r.s(editionGap) + m.Ascent.Ceil()
	return baseline, baseline + m.Descent.Ceil()
}

// editionFits is whether the edition line fits under the mark, and, when the waiting message is up too
// (splashWaiting), whether that still fits under it. Where it does not, the line gives way: on a Show 5
// the mark leaves about seventy pixels, room for one of the two.
func (r *renderer) editionFits(s *splash, waiting bool) bool {
	_, end := r.editionRows(s)
	if waiting {
		end += r.s(waitingGap) + r.s(32)
	}
	return end <= r.h-r.s(6)
}

// splashEdition draws the edition line, small and spaced out, centered under the mark.
func (r *renderer) splashEdition(s *splash) {
	baseline, _ := r.editionRows(s)
	r.editionAt(s.at.X+s.img.Bounds().Dx()/2, baseline)
}

// editionAt draws the edition line centered on cx, on the baseline.
func (r *renderer) editionAt(cx, baseline int) {
	text, track := brand.Edition, r.s(editionTrack)
	width := -track
	for _, c := range text {
		width += r.width(r.tiny, string(c)) + track
	}
	x := cx - width/2
	col := editionColor()
	for _, c := range text {
		g := string(c)
		r.text(r.tiny, g, x, baseline, col)
		x += r.width(r.tiny, g) + track
	}
}
