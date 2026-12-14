//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The windows over the board: an event, and the list of every calendar. Each is over the board and over
// nothing else, the head, the column and the ring stay as they were; the page under a window takes no
// finger (its tap areas are dropped), and a tap anywhere outside the window, but on the ring's field, closes
// it, as it did when the window was over the whole page.

// window dims the board, drops the page's tap areas, makes those of the window's outside, and says the
// card: centered in the board, as wide and as tall as the board allows up to what the content wants.
func (c *pageCal) window(outside calHitKind, wide, high int) image.Rectangle {
	r, board := c.r, c.pg.F.Board
	r.pageFill(board, c.pg.In.Ground, 0.62)
	r.calMu.Lock()
	r.calHits = r.calHits[:0]
	r.calMu.Unlock()
	c.outside(outside)
	w, h := min(board.Dx()*88/100, wide), min(board.Dy()*88/100, high)
	card := image.Rect(board.Min.X+(board.Dx()-w)/2, board.Min.Y+(board.Dy()-h)/2, board.Min.X+(board.Dx()+w)/2, board.Min.Y+(board.Dy()+h)/2)
	in := c.pg.In
	r.pageCard(card, r.s(22), lerp(in.Ground, in.Accent, 0.1), in.Accent, r.sk()*1.1)
	r.calHitAdd(calHit{r: card, kind: calInside})
	return card
}

// pageCard draws the window's card: the key's shape (two opposite corners cut by cut) filled with fill and
// edged lw wide in edge. The straight parts are rectangles and only the two cuts are smoothed shapes, so a
// card as large as the board costs no more than a rectangle (the shape's own fill and outline would run
// over every pixel of its box).
func (r *renderer) pageCard(b image.Rectangle, cut int, fill, edge color.RGBA, lw float64) {
	x0, y0, x1, y1 := b.Min.X, b.Min.Y, b.Max.X, b.Max.Y
	r.pageFill(image.Rect(x0+cut, y0, x1, y0+cut), fill, 1)
	r.pageFill(image.Rect(x0, y0+cut, x1, y1-cut), fill, 1)
	r.pageFill(image.Rect(x0, y1-cut, x1-cut, y1), fill, 1)
	fx0, fy0, fx1, fy1, fc := float64(x0), float64(y0), float64(x1), float64(y1), float64(cut)
	r.pagePoly([]pagePt{{fx0, fy0 + fc}, {fx0 + fc, fy0}, {fx0 + fc, fy0 + fc}}, fill, 1)
	r.pagePoly([]pagePt{{fx1, fy1 - fc}, {fx1 - fc, fy1}, {fx1 - fc, fy1 - fc}}, fill, 1)
	t := max(1, int(math.Round(lw)))
	r.pageFill(image.Rect(x0+cut, y0, x1, y0+t), edge, 1)
	r.pageFill(image.Rect(x1-t, y0, x1, y1-cut), edge, 1)
	r.pageFill(image.Rect(x0, y1-t, x1-cut, y1), edge, 1)
	r.pageFill(image.Rect(x0, y0+cut, x0+t, y1), edge, 1)
	h := lw / 2
	r.pagePolyEdge([]pagePt{{fx0 + h, fy0 + fc + h}, {fx0 + fc + h, fy0 + h}}, lw, edge)
	r.pagePolyEdge([]pagePt{{fx1 - h, fy1 - fc - h}, {fx1 - fc - h, fy1 - h}}, lw, edge)
}

// windowKey is the window's own key at the card's bottom right (or its top right): size is how tall it is.
func (c *pageCal) windowKey(card image.Rectangle, label string, top bool) image.Rectangle {
	r := c.r
	kh := r.s(42) * (100 + min(max(r.textSize, 100), 200)) / 200
	kw := r.pageKeyWidth(kh, pageWindowKeyMin, label) // as wide as the same key in the head
	b := image.Rect(card.Max.X-r.s(24)-kw, card.Max.Y-r.s(24)-kh, card.Max.X-r.s(24), card.Max.Y-r.s(24))
	if top {
		b = image.Rect(card.Max.X-r.s(24)-kw, card.Min.Y+r.s(22), card.Max.X-r.s(24), card.Min.Y+r.s(22)+kh)
	}
	r.pageButton(b, label, pageKeyNormal, c.pg.In)
	c.doneKey = b
	return b
}

// eventWindow is one event's window: the title, when, the calendar, and the location and the description
// when it has them, and Close.
func (c *pageCal) eventWindow(e hass.Event) {
	r, v, in := c.r, c.v, c.pg.In
	card := c.window(calOutside, r.s(640), r.s(520))
	col := c.col(e.Calendar)
	r.pageFill(image.Rect(card.Min.X+r.s(18), card.Min.Y+r.s(24), card.Min.X+r.s(24), card.Min.Y+r.s(76)), col, 1)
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
	r.text(r.tiny, r.pageFit(r.tiny, dayLine, textW), x, y, in.Hot)
	y += lh
	r.text(r.tiny, r.pageFit(r.tiny, atLine, textW), x, y, in.Hot)
	y += lh
	r.text(r.micro, r.pageFit(r.micro, v.name(e.Calendar), textW), x, y, col)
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
func (c *pageCal) calendarsWindow() {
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
	wide := max(cols*colW-gap+r.s(56), r.width(r.small, title)+r.s(100)+r.pageKeyWidth(r.s(42)*(100+min(max(r.textSize, 100), 200))/200, pageWindowKeyMin, tr("done")))
	card := c.window(calChipsDone, wide, headH+min(len(v.order), perCol)*rowH+r.s(24))
	r.text(r.small, r.pageFit(r.small, title, card.Dx()/2), card.Min.X+r.s(28), card.Min.Y+r.s(22)+capHeight(r.small), in.Accent)
	done := c.windowKey(card, tr("done"), true)
	r.calHitAdd(calHit{r: done, kind: calChipsDone})
	for i, cal := range v.order {
		x := card.Min.X + r.s(28) + (i/perCol)*colW
		cy := card.Min.Y + headH + (i%perCol)*rowH + rowH/2
		c.chips([]string{cal}, x, cy, false, most)
	}
}
