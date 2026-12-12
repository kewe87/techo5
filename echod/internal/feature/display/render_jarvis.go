//go:build !dot && !spot

package display

import (
	"image/color"
	"math"
)

// jarvisTurn draws the whole turn page in the Jarvis style (turn_jarvis.go): the ring in the middle of
// the page under a heads-up display's header that says what it is doing, with no words of the turn's,
// as an add-on's look that asks for none is drawn (packTurn2). A request that failed still says why, in
// one line under the ring, as every turn screen does (turn_failed.go).
//
// Where the GPU takes effects the page is the ground alone (and the line of a failure), and the header, the
// rules and the ring are the GPU's (jarvis_gpu.go, the compositor), at the place and with the dock's
// springs the machine says; the cores draw them as they always did where it cannot.
func (r *renderer) jarvisTurn(s scene) {
	ground := turnGround(s)
	fillCanvas(r.dst, ground)
	line := failedLine(s.failed)
	band := r.jarvisBand(line)
	c := composeIn{springs: s.dock.springs(), tag: dockTag(s.dock.out.State, s.eq.phase)}
	if r.jarvisCompose(s, s.eq, band, ground, c) {
		if !jarvisHUDTexture {
			r.jarvisBar(s, ground)
		}
	} else {
		drawJarvis(r.dst, band, s.eq, s.failed != "", s.now, ground)
		r.jarvisBar(s, ground)
	}
	if line == "" {
		return
	}
	// In the accent by day, as the reason's line is under the other pictures (eqWords); the night's own
	// red at night.
	col := amber
	if s.eq.night {
		col = color.RGBA{255, 90, 70, 255}
	}
	r.text(r.body, line, (r.w-r.width(r.body, line))/2, r.h-r.s(14)-r.s(24), col)
}

// jarvisTurnPct is the band the ring is drawn in, as a share of the screen's height: the ring itself
// reaches jarvisBandOf times jarvisReach of it either side of the middle.
const jarvisTurnPct = 58

// jarvisBar is the page's header during a turn, as a heads-up display has one: the name small on the
// left and what the ring is doing on the right (jarvisWord), in spaced capitals, over a thin rule with
// brackets at its ends, a mark every so often, and a brighter stretch under each. A lamp before the word
// blinks while it listens and is steady after. Its layout is jarvisHUD's, which the GPU's strip is drawn
// from too.
func (r *renderer) jarvisBar(s scene, ground color.RGBA) {
	name, word, rule, glows := jarvisInks(s.eq.night, ground)
	said := jarvisWord(s.eq.phase, s.failed != "", s.now)
	h := r.jarvisHUDLayout(said)
	r.textSpaced(h.face, jarvisName, h.nameX, h.base, name, h.sp)
	r.textSpaced(h.face, said, h.wordX, h.base, word, h.sp)
	// The lamp: a small square before the word.
	lamp := 1.0
	if s.eq.phase == "listening" {
		lamp = 0.55 + 0.45*math.Sin(float64(s.now.UnixMilli())/160)
	}
	for yy := h.lamp.Min.Y; yy < h.lamp.Max.Y; yy++ {
		for xx := h.lamp.Min.X; xx < h.lamp.Max.X; xx++ {
			jarvisPutLine(r.dst, xx, yy, lamp, word, glows)
		}
	}
	// The rule, its brackets and marks, brighter under the name and the word.
	quiet, bright := jarvisRuleLevels(glows)
	for x := h.x0; x <= h.x1; x++ {
		a := quiet
		if (x >= h.x0 && x <= h.nameEnd) || (x >= h.wordStart && x <= h.x1) {
			a = bright
		}
		jarvisPutLine(r.dst, x, h.y, a, rule, glows)
	}
	for _, x := range []int{h.x0, h.x1} {
		for yy := h.y - h.end; yy < h.y; yy++ {
			jarvisPutLine(r.dst, x, yy, bright, rule, glows)
		}
	}
	for x := h.markFrom; x < h.markTo; x += h.step {
		for yy := h.y + 1; yy <= h.y+h.mark; yy++ {
			jarvisPutLine(r.dst, x, yy, quiet, rule, glows)
		}
	}
}
