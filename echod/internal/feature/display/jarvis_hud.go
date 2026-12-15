//go:build !dot && !spot

package display

import (
	"hash/fnv"
	"image"
	"image/color"
	"strconv"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/lib/fonts"
)

// The Jarvis heads-up display's geometry: the header across the top of the page (the name, what the ring
// is doing, a rule with its brackets and marks) and the rules either side of the ring. One description
// for the two that draw it, the cores (jarvisBar, jarvisRules) and the GPU's program (the strip below and
// the numbers jarvisDockParams gives), so they cannot come apart.

// jarvisHUD is the header's layout for the word it says.
type jarvisHUD struct {
	title, said string
	face        font.Face
	font        string // what names the face
	sp          int    // the letters' spacing
	// The rule's two ends, the text's baseline and the rule's row; pad is how far in the name and the word
	// stand from them.
	x0, x1, base, y, pad int
	nameW, wordW         int
	nameX, wordX         int
	// lamp is the small square before the word.
	lamp image.Rectangle
	// end is how tall the brackets at the rule's ends are, mark how tall the marks along it are and step how
	// far apart; the rule is the brighter of the two lines' levels under the name and under the word.
	end, mark, step int
	// Where the rule is brighter, from x0 to brightFrom's left and from there to x1; the marks along it run
	// from markFrom to markTo.
	nameEnd, wordStart int
	markFrom, markTo   int
	// height is how tall the header is, which is the strip's.
	height int
}

// jarvisHUDLayout is the Jarvis header's layout in said, at this renderer's size.
func (r *renderer) jarvisHUDLayout(said string) jarvisHUD {
	return r.hudLayout(jarvisName, said, jarvisFace(r.s(17)), "jarvis")
}

// hudLayout is the layout of a header with title and said in face, which font names. Either may be empty: the
// rule is then even where it would be, and there is no lamp without a word.
func (r *renderer) hudLayout(title, said string, face font.Face, font string) jarvisHUD {
	h := jarvisHUD{title: title, said: said, face: face, font: font, sp: r.s(3)}
	h.x0, h.x1 = r.margin, r.w-r.margin
	h.base, h.y = r.s(27), r.s(38)
	h.pad = r.s(12)
	h.nameW = r.widthSpaced(h.face, title, h.sp)
	h.wordW = r.widthSpaced(h.face, said, h.sp)
	h.nameX, h.wordX = h.x0+h.pad, h.x1-h.pad-h.wordW
	sq := max(r.s(6), 3)
	lx, ly := h.x1-h.pad-h.wordW-r.s(10)-sq, h.base-r.s(6)-sq/2 // beside the capitals' middle
	h.lamp = image.Rect(lx, ly, lx+sq, ly+sq)
	h.end = r.s(10)
	h.step, h.mark = max(r.s(24), 6), max(r.s(4), 2)
	h.nameEnd = h.x0 + h.nameW + 2*h.pad
	h.wordStart = h.x1 - h.wordW - 2*h.pad - r.s(16) - sq
	if title == "" {
		h.nameEnd = h.x0 - 1
	}
	if said == "" {
		h.wordStart, h.lamp = h.x1+1, image.Rectangle{}
	}
	h.markFrom = h.nameEnd + h.step
	h.markTo = h.wordStart - h.step/2
	h.height = r.s(44)
	return h
}

// jarvisRuleLevels are the header rule's two levels, the quieter and the brighter, as a ring that glows
// has them or one of ink on a light ground.
func jarvisRuleLevels(glows bool) (quiet, bright float64) {
	if glows {
		return 0.3, 0.75
	}
	return 0.35, 0.8
}

// jarvisStrip is the header drawn once for the GPU: a picture the width of the screen and as tall as the
// header, whose four channels are masks, as the program reads them:
//
//	R  the name's letters      G  the word's letters
//	B  the rule, its brackets and its marks, at the level each is drawn at (0 to 1)
//	A  the lamp's square
//
// The colors, the blink and the fade are the program's. The picture is the same until the word, the
// screen's size or its fonts change, and its gen says when.
type jarvisStrip struct {
	pix  []byte
	w, h int
	gen  uint64
	hud  jarvisHUD
}

// jarvisStripFor is the Jarvis header's strip for said.
func (r *renderer) jarvisStripFor(said string, glows bool) *jarvisStrip {
	return r.hudStripFor(r.jarvisHUDLayout(said), glows)
}

// hudStripFor is the strip of the header h, drawn again only when something it is made of changed.
func (r *renderer) hudStripFor(h jarvisHUD, glows bool) *jarvisStrip {
	f := fnv.New64a()
	_, _ = f.Write([]byte(h.title + "|" + h.said + "|" + h.font + "|" + strconv.Itoa(r.w) + "x" + strconv.Itoa(r.h) + "|" + strconv.Itoa(h.height) + "|" +
		strconv.FormatUint(fonts.Generation(), 10) + "|" + strconv.Itoa(h.nameW) + "|" + strconv.Itoa(h.wordW) + "|" +
		strconv.FormatBool(glows)))
	gen := f.Sum64()
	if c := jarvisStrips.last; c != nil && c.gen == gen {
		c.hud = h
		return c
	}
	quiet, bright := jarvisRuleLevels(glows)
	w, ht := r.w, h.height
	st := &jarvisStrip{pix: make([]byte, w*ht*4), w: w, h: ht, gen: gen, hud: h}

	// The letters, white on nothing: what lands in the alpha is the share of each pixel they cover.
	scratch := image.NewRGBA(image.Rect(0, 0, w, ht))
	saved := r.dst
	r.dst = scratch
	defer func() { r.dst = saved }()
	letters := func(text string, x, channel int) {
		clear(scratch.Pix)
		r.textSpaced(h.face, text, x, h.base, color.White, h.sp)
		for i := 0; i < w*ht; i++ {
			st.pix[i*4+channel] = scratch.Pix[i*4+3]
		}
	}
	letters(h.title, h.nameX, 0)
	letters(h.said, h.wordX, 1)

	set := func(x, y int, channel int, v float64) {
		if x < 0 || y < 0 || x >= w || y >= ht {
			return
		}
		st.pix[(y*w+x)*4+channel] = byte(v*255 + 0.5)
	}
	for yy := h.lamp.Min.Y; yy < h.lamp.Max.Y; yy++ {
		for xx := h.lamp.Min.X; xx < h.lamp.Max.X; xx++ {
			set(xx, yy, 3, 1)
		}
	}
	for x := h.x0; x <= h.x1; x++ {
		a := quiet
		if (x >= h.x0 && x <= h.nameEnd) || (x >= h.wordStart && x <= h.x1) {
			a = bright
		}
		set(x, h.y, 2, a)
	}
	for _, x := range []int{h.x0, h.x1} {
		for yy := h.y - h.end; yy < h.y; yy++ {
			set(x, yy, 2, bright)
		}
	}
	for x := h.markFrom; x < h.markTo; x += h.step {
		for yy := h.y + 1; yy <= h.y+h.mark; yy++ {
			set(x, yy, 2, quiet)
		}
	}
	jarvisStrips.last = st
	return st
}

// jarvisStrips is the strip drawn last: the renderer is one, and a word comes back as often as it goes.
var jarvisStrips struct{ last *jarvisStrip }
