//go:build !dot && !spot

package display

import (
	"image"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The windows over the board: an event, and the list of every calendar. Each is over the board and over
// nothing else, the head, the column and the ring stay as they were; the page under a window takes no
// finger (its tap areas are dropped), and a tap anywhere outside the window, but on the ring's field, closes
// it, as it did when the window was over the whole page.

// window dims the board, drops the page's tap areas, makes those of the window's outside, and says the
// card: centered in the board, as wide and as tall as the board allows up to what the content wants.
func (c *visuCal) window(outside calHitKind, wide, high int) image.Rectangle {
	r, board := c.r, c.pg.F.Board
	r.visuFill(board, c.pg.In.Ground, 0.62)
	r.calMu.Lock()
	r.calHits = r.calHits[:0]
	r.calMu.Unlock()
	c.outside(outside)
	w, h := min(board.Dx()*88/100, wide), min(board.Dy()*88/100, high)
	card := image.Rect(board.Min.X+(board.Dx()-w)/2, board.Min.Y+(board.Dy()-h)/2, board.Min.X+(board.Dx()+w)/2, board.Min.Y+(board.Dy()+h)/2)
	in := c.pg.In
	lw := c.r.sk() * 1.1
	c.r.visuPoly(visuCardShape(card, float64(r.s(22)), 0), lerp(in.Ground, in.Accent, 0.1), 1)
	c.r.visuPolyEdge(visuCardShape(card, float64(r.s(22)), lw/2), lw, in.Accent)
	c.r.calHitAdd(calHit{r: card, kind: calInside})
	return card
}

// visuCardShape is the window's six corners in b drawn in by in: the key's shape, with its two corners cut by
// c where the key's are a quarter of its height.
func visuCardShape(b image.Rectangle, c, in float64) []visuPt {
	x0, y0, x1, y1 := float64(b.Min.X)+in, float64(b.Min.Y)+in, float64(b.Max.X)-in, float64(b.Max.Y)-in
	return []visuPt{{x0 + c, y0}, {x1, y0}, {x1, y1 - c}, {x1 - c, y1}, {x0, y1}, {x0, y0 + c}}
}

// windowKey is the window's own key at the card's bottom right (or its top right): size is how tall it is.
func (c *visuCal) windowKey(card image.Rectangle, label string, top bool) image.Rectangle {
	r := c.r
	kh := r.s(42) * (100 + min(max(r.textSize, 100), 200)) / 200
	kw := max(r.s(130), r.width(r.faces().button, label)+r.s(36))
	b := image.Rect(card.Max.X-r.s(24)-kw, card.Max.Y-r.s(24)-kh, card.Max.X-r.s(24), card.Max.Y-r.s(24))
	if top {
		b = image.Rect(card.Max.X-r.s(24)-kw, card.Min.Y+r.s(22), card.Max.X-r.s(24), card.Min.Y+r.s(22)+kh)
	}
	r.visuKey(b, label, visuKeyNormal, c.pg.In)
	c.doneKey = b
	return b
}

// eventWindow is one event's window: the title, when, the calendar, and the location and the description
// when it has them, and Close.
func (c *visuCal) eventWindow(e hass.Event) {
	r, v, in := c.r, c.v, c.pg.In
	card := c.window(calOutside, r.s(640), r.s(520))
	col := v.color(e.Calendar)
	r.visuFill(image.Rect(card.Min.X+r.s(18), card.Min.Y+r.s(24), card.Min.X+r.s(24), card.Min.Y+r.s(76)), col, 1)
	x, textW := card.Min.X+r.s(40), card.Dx()-r.s(64)
	closeB := c.windowKey(card, tr("close"), false)
	c.r.calHitAdd(calHit{r: closeB, kind: calClose})

	titleFace := r.title
	if r.width(titleFace, e.Summary) > textW {
		titleFace = r.small
	}
	lh := max(r.s(32), r.tiny.Metrics().Height.Ceil()+r.s(2))
	y := card.Min.Y + r.s(22) + capHeight(titleFace)
	for _, line := range r.calendarDetailLines(titleFace, e.Summary, textW, 3) {
		r.text(titleFace, line, x, y, in.Hot)
		y += titleFace.Metrics().Height.Ceil() + r.s(2)
	}
	dayLine, atLine := eventWhenFull(e)
	y += r.s(4)
	r.text(r.tiny, r.visuFit(r.tiny, dayLine, textW), x, y, in.Hot)
	y += lh
	r.text(r.tiny, r.visuFit(r.tiny, atLine, textW), x, y, in.Hot)
	y += lh
	r.text(r.micro, r.visuFit(r.micro, v.name(e.Calendar), textW), x, y, col)
	y += r.s(28)
	bottom := closeB.Min.Y - r.s(12)
	if e.Location != "" {
		room := min(2, calendarDetailRoom(bottom, y, lh))
		for _, line := range r.calendarDetailLines(r.tiny, e.Location, textW, room) {
			r.text(r.tiny, line, x, y, in.Dim)
			y += lh
		}
	}
	if e.Description != "" {
		for _, line := range r.calendarDetailLines(r.tiny, e.Description, textW, calendarDetailRoom(bottom, y, lh)) {
			r.text(r.tiny, line, x, y, in.Dim)
			y += lh
		}
	}
}

// calendarsWindow is the list of every calendar, from the "+N" chip: a chip each, in as many columns as they
// need, and Done. A tap on a chip turns it over and leaves the list up; Done, or a tap outside it, puts it
// away.
func (c *visuCal) calendarsWindow() {
	r, v, in := c.r, c.v, c.pg.In
	board := c.pg.F.Board
	// As many columns as the calendars need, each as wide as the widest chip with a gap after it; where that
	// is more than the board has room for, the names are cut to the columns that fit. The card is as big as
	// that and the title and Done want, no bigger.
	kh := r.s(42) * (100 + min(max(r.textSize, 100), 200)) / 200
	headH, rowH, gap := r.s(22)+kh+r.s(14), r.s(48), r.s(16)
	perCol := max((board.Dy()*88/100-headH-r.s(16))/rowH, 1)
	cols := (len(v.order) + perCol - 1) / perCol
	widest := 0
	for _, cal := range v.order {
		widest = max(widest, r.chipWidth(v, cal, false, r.s(chipNameMost)))
	}
	colW := widest + gap
	room := board.Dx()*88/100 - r.s(56)
	most := r.s(chipNameMost)
	if cols*colW-gap > room {
		colW = (room + gap) / cols
		most = max(colW-gap-r.chipPad(false), r.s(40))
	}
	title := tr("ui_calendars")
	wide := max(cols*colW-gap+r.s(56), r.width(r.small, title)+r.s(100)+max(r.s(130), r.width(r.faces().button, tr("done"))+r.s(36)))
	card := c.window(calChipsDone, wide, headH+min(len(v.order), perCol)*rowH+r.s(24))
	r.text(r.small, r.visuFit(r.small, title, card.Dx()/2), card.Min.X+r.s(28), card.Min.Y+r.s(22)+capHeight(r.small), in.Accent)
	done := c.windowKey(card, tr("done"), true)
	r.calHitAdd(calHit{r: done, kind: calChipsDone})
	for i, cal := range v.order {
		x := card.Min.X + r.s(28) + (i/perCol)*colW
		cy := card.Min.Y + headH + (i%perCol)*rowH + rowH/2
		r.calChips(v, []string{cal}, x, cy, false, most)
	}
}
