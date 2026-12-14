//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"strings"

	"golang.org/x/image/font"
)

// The frame the pages of the layout "command" are drawn in:
// every area at one place (pageFrame), the colors the skin in force and the night give (pageInks), and
// the drawing the pages share: the board's corners, the scale, the key with its two slanted corners, the
// row with its name and value, a text cut to fit. The blocks the column is made of are in page_blocks.go,
// where the use of all of it is shown.
//
// All sizes are in the package's units (drawnFor wide) and scaled with the panel; the text size (100% to
// 150%) makes the head and the foot taller, and the blocks of the column, which measure their own text,
// taller too: a column that is too short for them leaves the least important out.

// pageCol is how wide the column is: the forecast, the rain map and the calendar's Day and Agenda have the
// wide one, the Month and the Week the narrow one, for a broader board.
type pageCol int

const (
	pageWide pageCol = iota
	pageNarrow
)

// pageAreas are the areas of a page, in pixels, none over another. Inner is the board less its corners.
type pageAreas struct {
	Head   image.Rectangle // the title on the left, the clock or the calendar's keys on the right
	Column image.Rectangle // what holds now, from the top to above the ring's field
	Scale  image.Rectangle // the rule right of the column; its line at the right edge
	Board  image.Rectangle // the panel on the right, with the corners
	Inner  image.Rectangle // where the board's content is
	Foot   image.Rectangle // under the board: the key, the source, the frames; empty with none
	Ring   image.Rectangle // the small ring's field: nothing is drawn in it and no finger is the page's there
}

// pageFrame is the areas of a panel w by h, with a column of the width col, a foot under the board or none
// (the calendar takes the whole height), and the text size in percent (0 is 100). The column ends above
// the ring's field, and the board and the foot begin right of it.
func pageFrame(w, h int, col pageCol, foot bool, textPct int) pageAreas {
	p := &paint{sNum: w, sDen: drawnFor}
	s := p.s
	k := min(max(textPct, 100), 200)
	m := s(40)
	ring := ringFieldFor(w, h)
	bottom := h - s(20)

	head := image.Rect(m, s(22), w-m, s(22)+s(64)*(100+k)/200)
	top := max(s(92), head.Max.Y+s(6))

	edge, gap := s(232), s(27)
	if col == pageNarrow {
		edge, gap = s(140), s(14)
	}
	scale := image.Rect(edge-s(11), top, edge+s(2), bottom)
	column := image.Rect(m, top, scale.Min.X-s(6), min(s(470), ring.Min.Y-s(12)))

	board := image.Rect(edge+gap, top, w-m, bottom)
	var footer image.Rectangle
	if foot {
		footer = image.Rect(board.Min.X, bottom-s(84)*(100+k)/200, board.Max.X, bottom)
		board.Max.Y = footer.Min.Y - s(8)
	}
	return pageAreas{Head: head, Column: column, Scale: scale, Board: board, Inner: board.Inset(s(15)), Foot: footer, Ring: ring}
}

// The least width of a key, in units, by where it stands: in the head (the calendar's Done), in the foot (Radar,
// Forecast) and in a window (a pop-up's keys). A key is as wide as its label and its padding need, and not
// narrower than this; it grows to the left, and its tap area with it (pageKeyWidth).
const (
	pageHeadKeyMin   = 100
	pageFootKeyMin   = 150
	pageWindowKeyMin = 100
)

// pageKeyWidth is the width in pixels of a key h tall that has to show the longest of labels: the label in
// the key's face, the slanted corners' room (a quarter of h on each side, as pageButton leaves them) and a
// padding, and not less than min units.
func (r *renderer) pageKeyWidth(h, least int, labels ...string) int {
	most := 0
	for _, l := range labels {
		most = max(most, r.width(r.faces().button, l))
	}
	return max(r.s(least), most+h/2+2*r.s(12))
}

// pageFootKeyFor is the key at the right end of the wide frame's foot, as tall as the text size lets it be, in
// the foot's middle: Radar and Forecast, as draft C has them. As wide as the longest of labels needs (the
// least is pageFootKeyMin units), growing to the left from the foot's right end, up to half of the foot.
func (r *renderer) pageFootKeyFor(labels ...string) image.Rectangle {
	a := pageFrame(r.w, r.h, pageWide, true, r.textSize)
	k := min(max(r.textSize, 100), 200)
	kh := min(r.s(42)*(100+k)/200, a.Foot.Dy())
	y := a.Foot.Min.Y + (a.Foot.Dy()-kh)/2
	w := min(r.pageKeyWidth(kh, pageFootKeyMin, labels...), a.Foot.Dx()/2)
	return image.Rect(a.Foot.Max.X-w, y, a.Foot.Max.X, y+kh)
}

// pageInk is the colors a page draws in: the skin in force's five (the ground, the accent, the text, the dim
// and the rules) and what is made of them, so a skin's page is in the skin's colors and nothing else's. At
// night each is taken to the night's own tone.
type pageInk struct {
	Ground color.RGBA // the page's ground
	Faint  color.RGBA // the rules: the lines between rows
	Line   color.RGBA // the scale, the ticks: the rules a third of the way to the accent
	Accent color.RGBA // the corners, the title, the keys' edges
	Hot    color.RGBA // the words that matter: the text color
	Dim    color.RGBA // the words that wait
	Warm   color.RGBA // what is on: the pack's "on" color, the accent where it has none
	Alert  color.RGBA // the notes and the warnings' words: the warm by day, the text color (the brightest) by night
	Panel  color.RGBA // the board's fill, a little lit
	Key    color.RGBA // a key's fill
}

// pageInks is the colors for the skin and the theme in force (theme.go), at night or by day.
func pageInks(night bool) pageInk {
	warm := amber
	if p := skinPack(); p != nil && p.Colors.OnSet {
		warm = rgb(p.Colors.On)
	}
	in := pageInk{
		Ground: walnut, Faint: ember, Line: lerp(ember, amber, 0.3), Accent: amber, Hot: cream, Dim: dim, Warm: warm,
		Panel: lerp(walnut, amber, 0.05), Key: lerp(walnut, amber, 0.1),
	}
	in.Alert = in.Warm
	if night {
		for _, c := range []*color.RGBA{&in.Ground, &in.Faint, &in.Line, &in.Accent, &in.Hot, &in.Dim, &in.Warm, &in.Panel, &in.Key} {
			*c = nightTone(*c)
		}
		// The words that wait are not dimmer than half of the text's brightness (they were unreadable in the
		// night's red), and a note or a warning is in the brightest, the text's.
		if 2*pageLum(in.Dim) < pageLum(in.Hot) {
			in.Dim = color.RGBA{(in.Hot.R + 1) / 2, (in.Hot.G + 1) / 2, in.Hot.B / 2, 255}
		}
		in.Alert = in.Hot
	}
	return in
}

// pageLum is the brightness of c, in thousandths of 255.
func pageLum(c color.RGBA) int { return 299*int(c.R) + 587*int(c.G) + 114*int(c.B) }

// pageRole is which of the colors a word is in.
type pageRole int

const (
	inkHot pageRole = iota
	inkDim
	inkAccent
	inkWarm
	inkLine
)

func (in pageInk) of(role pageRole) color.RGBA {
	switch role {
	case inkDim:
		return in.Dim
	case inkAccent:
		return in.Accent
	case inkWarm:
		return in.Warm
	case inkLine:
		return in.Line
	}
	return in.Hot
}

// pageBuilder is a page in the making: its areas, its colors, and the places for animations its blocks have
// named (pageSlot). Made by newPageBuilder, ended by Done.
type pageBuilder struct {
	r     *renderer
	F     pageAreas
	In    pageInk
	slots []pageSlot
}

// newPageBuilder is the page for the frame in hand: the areas for the column's width, with the foot or without,
// at the text size of the renderer, and the colors by day or by night.
func newPageBuilder(r *renderer, col pageCol, foot, night bool) *pageBuilder {
	return &pageBuilder{r: r, F: pageFrame(r.w, r.h, col, foot, r.textSize), In: pageInks(night)}
}

// Head writes the page's title in the head's left, in the accent, cut where the right half of the head
// begins: the clock and the keys are the page's own.
func (pg *pageBuilder) Head(title string) {
	r, h := pg.r, pg.F.Head
	r.text(r.small, r.pageFit(r.small, title, h.Dx()/2), h.Min.X, h.Min.Y+(h.Dy()+capHeight(r.small))/2, pg.In.Accent)
}

// Frame draws the scale and the board's panel with its corners.
func (pg *pageBuilder) Frame() {
	pg.r.pageScale(pg.F.Scale, pg.In)
	pg.r.pagePanel(pg.F.Board, pg.In)
}

// pageFit is s cut to fit width with an ellipsis, as much of it as does.
func (r *renderer) pageFit(f font.Face, s string, width int) string {
	return clipText(r, f, s, max(width, 0))
}

// pageSteps are the sizes, in percent of a face's own, that a text takes one after the other before it is
// cut: smaller first, cut only past the last.
var pageSteps = []int{100, 92, 85, 78, 70}

// pageFaceKey is a smaller face kept: the fonts it is in, whether bold, its size in units, and its percent.
type pageFaceKey struct {
	k     fontKey
	bold  bool
	units int
	pct   int
}

// sameFace is whether a and b are the one face; faces that cannot be compared are not.
func sameFace(a, b font.Face) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// pageSpecOf is how the renderer made f: bold or not, its size in units (the Show 5's pixels), and whether
// it is one of the large faces that stop growing at 125%. Not for a face the renderer did not make from its
// own list: ok is false.
func (r *renderer) pageSpecOf(f font.Face) (bold bool, units int, capped, ok bool) {
	fc := r.faces()
	for _, c := range []struct {
		f     font.Face
		bold  bool
		units int
		cap   bool
	}{
		{r.big, true, 100, true}, {r.title, true, 48, true}, {r.body, false, 42, false}, {r.small, false, 34, false},
		{r.tiny, false, 26, false}, {r.micro, false, 18, false},
		{fc.header, true, 36, false}, {fc.label, false, 29, false}, {fc.labelBold, true, 29, false}, {fc.sub, false, 21, false},
		{fc.value, false, 25, false}, {fc.nav, false, 24, false}, {fc.navBold, true, 24, false}, {fc.button, true, 23, false},
	} {
		if c.f != nil && sameFace(c.f, f) {
			return c.bold, c.units, c.cap, true
		}
	}
	return false, 0, false, false
}

// pageScaled is f at pct percent of its size, in the font it is in; f itself for 100 and for a face the
// renderer did not make from its own list (pageSpecOf). Made once and kept.
func (r *renderer) pageScaled(f font.Face, pct int) font.Face {
	if pct >= 100 {
		return f
	}
	bold, units, capped, ok := r.pageSpecOf(f)
	if !ok {
		return f
	}
	k := r.faceKey()
	if capped && k.size > headlineMost {
		k.size = headlineMost
	}
	key := pageFaceKey{k, bold, units, pct}
	r.pagePlaces.mu.Lock()
	defer r.pagePlaces.mu.Unlock()
	if g, ok := r.pagePlaces.faces[key]; ok {
		return g
	}
	g := k.face(bold, float64(r.s(units))*float64(pct)/100)
	if g == nil {
		return f
	}
	if r.pagePlaces.faces == nil || len(r.pagePlaces.faces) >= 48 {
		r.pagePlaces.faces = map[pageFaceKey]font.Face{}
	}
	r.pagePlaces.faces[key] = g
	return g
}

// pageShrink is the first of f and its smaller sizes (pageSteps) that fits says; the smallest if none does,
// for the text to be cut then.
func (r *renderer) pageShrink(f font.Face, fits func(font.Face) bool) font.Face {
	return r.pageShrinkWith(f, pageSteps, fits)
}

// pageStateSteps are the sizes a page's state (loading, not available) takes before its words are cut: down to
// 60%, so a single long word is made smaller instead of losing its end.
var pageStateSteps = []int{100, 92, 85, 78, 70, 65, 60}

// pageShrinkWith is pageShrink over the sizes steps.
func (r *renderer) pageShrinkWith(f font.Face, steps []int, fits func(font.Face) bool) font.Face {
	g := f
	for _, pct := range steps {
		if g = r.pageScaled(f, pct); fits(g) {
			return g
		}
	}
	return g
}

// pageFaceIn is the first of faces, each taken down over steps, in which text is in w in at most most lines with
// no word cut; the last, at its smallest, where none does, for the text to be cut then.
func (r *renderer) pageFaceIn(steps []int, text string, w, most int, faces ...font.Face) font.Face {
	text = strings.TrimSpace(text)
	whole := func(g font.Face) bool {
		lines := r.wrap(g, text, w)
		if len(lines) > most {
			return false
		}
		for _, l := range lines {
			if r.width(g, l) > w {
				return false
			}
		}
		return true
	}
	var g font.Face
	for _, f := range faces {
		if g = r.pageShrinkWith(f, steps, whole); whole(g) {
			return g
		}
	}
	return g
}

// Clock writes the time at the head's right, on the title's line, in the text color: the same on every page.
func (pg *pageBuilder) Clock(text string) {
	r, h := pg.r, pg.F.Head
	r.text(r.small, text, h.Max.X-r.width(r.small, text), h.Min.Y+(h.Dy()+capHeight(r.small))/2, pg.In.Hot)
}

// ---- the warning's chip, one for the forecast and the rain map

// pageChipH is the height of a warning's chip: the same on every page.
func (r *renderer) pageChipH() int { return max(r.s(34), capHeight(r.tiny)+r.s(18)) }

// pageChipRoom is the width of a label in a chip w wide that has the badge "+more" at its right end (none for
// more of 0): what is left after the indent, the slanted corner and the badge.
func (r *renderer) pageChipRoom(w, more int) int {
	room := w - r.s(12) - r.pageChipH()/4
	if more > 0 {
		room -= r.width(r.tiny, "+"+itoa(more)) + r.s(22)
	}
	return room
}

// pageChipFace is the face the labels of chips are set in, one for all of them: the page's tiny one at every
// text size (it grows with the text size), so a chip's words are as large in the forecast as on the rain map.
// A label that is too wide in it is set in the largest whole percent of it, down to pageChipLeast, in which it
// is whole ("Sturmwarnung" on the rain map), and so are all the chips; where it is not whole at pageChipLeast
// either, the face stays the tiny one and the label is cut (pageChip), never set smaller.
func (r *renderer) pageChipFace(room int, labels ...string) font.Face {
	least := 100
	for _, l := range labels {
		if r.width(r.tiny, l) <= room {
			continue
		}
		for pct := 99; pct >= pageChipLeast; pct-- {
			if r.width(r.pageScaled(r.tiny, pct), l) <= room {
				least = min(least, pct)
				break
			}
		}
	}
	return r.pageScaled(r.tiny, least)
}

// pageChipLeast is the least size of a chip's words, in percent of the tiny face, where a label is made smaller
// to be whole.
const pageChipLeast = 80

// pageChipLook is the colors of a chip: its fill, the ink of its words, its edge (the fill's own by day, so none
// shows), and the badge's fill, darker than the chip in every color, with the ink that reads on that fill.
type pageChipLook struct{ Fill, Ink, Edge, Badge, BadgeInk color.RGBA }

// pageChipInks is the chip's look for a warning's color c: by day the color and the ink that reads on it, by
// night the color's night tone, a little darker for the fill and whole for a fine edge, so that the chip is a
// key on the dark ground, and the brightest ink. The night's brightest is the night red, so no ink is more than
// about 2.2 to 1 against anything: that is as much as the night has, and the badge is the ground itself, where
// the ink has all of it. By day the badge is the chip's color half way to the ground, and its ink is chosen by
// that, not by the chip: a dark word on a light chip stands on a darkened badge as a light one.
func pageChipInks(c color.RGBA, in pageInk, night bool) pageChipLook {
	if !night {
		badge := lerp(c, in.Ground, 0.5)
		return pageChipLook{c, inkOn(c), c, badge, inkOn(badge)}
	}
	t := nightTone(c)
	fill := color.RGBA{uint8(int(t.R) * 7 / 10), uint8(int(t.G) * 7 / 10), 0, 255}
	return pageChipLook{fill, in.Hot, t, in.Ground, in.Hot}
}

// pageChip draws a warning's chip in b: the key's shape in fill, the label at its left in face f, and, where
// there are more warnings than the chip shows, the badge "+more" at its right end, which is never cut: the
// label gives way to it.
func (r *renderer) pageChip(b image.Rectangle, f font.Face, label string, more int, look pageChipLook) {
	if b.Empty() || r.over.record {
		return
	}
	ink := look.Ink
	r.pagePoly(pageKeyShape(b, 0), look.Fill, 1)
	if look.Edge != look.Fill {
		lw := r.sk() * 1.1
		r.pagePolyEdge(pageKeyShape(b, lw/2), lw, look.Edge)
	}
	base := b.Min.Y + (b.Dy()+capHeight(f))/2
	r.text(f, r.pageFit(f, label, r.pageChipRoom(b.Dx(), more)), b.Min.X+r.s(12), base, ink)
	if more <= 0 {
		return
	}
	t := "+" + itoa(more)
	bw, bh := r.width(f, t)+r.s(14), b.Dy()-r.s(12)
	x1 := b.Max.X - r.s(6) - b.Dy()/8
	badge := image.Rect(x1-bw, b.Min.Y+(b.Dy()-bh)/2, x1, b.Min.Y+(b.Dy()+bh)/2)
	r.pageFill(badge, look.Badge, 1)
	r.text(f, t, badge.Min.X+(bw-r.width(f, t))/2, base, look.BadgeInk)
}

// pageFill lays c over b with the opacity a.
func (r *renderer) pageFill(b image.Rectangle, c color.RGBA, a float64) {
	if r.over.record || a <= 0 {
		return
	}
	washOver(r.dst, b, color.NRGBA{c.R, c.G, c.B, uint8(math.Round(255 * min(a, 1)))})
}

// pagePanel is the board: its fill, a little lit, and the four corners (an arm of 25 units, 2 thick, in the
// accent) inside its edge.
func (r *renderer) pagePanel(b image.Rectangle, in pageInk) {
	if b.Empty() {
		return
	}
	r.pageFill(b, in.Panel, 0.8)
	arm, t := r.s(51)/2, max(2, r.s(9)/4)
	for _, c := range []struct{ x, y, dx, dy int }{
		{b.Min.X, b.Min.Y, 1, 1}, {b.Max.X, b.Min.Y, -1, 1}, {b.Min.X, b.Max.Y, 1, -1}, {b.Max.X, b.Max.Y, -1, -1},
	} {
		hx, vy := c.x, c.y
		if c.dx < 0 {
			hx -= arm
		}
		if c.dy < 0 {
			vy -= t
		}
		r.pageFill(image.Rect(hx, vy, hx+arm, vy+t), in.Accent, 1)
		vx, hy := c.x, c.y
		if c.dx < 0 {
			vx -= t
		}
		if c.dy < 0 {
			hy -= arm
		}
		r.pageFill(image.Rect(vx, hy, vx+t, hy+arm), in.Accent, 1)
	}
}

// pageScale is the rule down b's right edge, with its ticks to the left: one in every five long.
func (r *renderer) pageScale(b image.Rectangle, in pageInk) {
	if b.Empty() || r.over.record {
		return
	}
	lw := max(1, r.s(3)/2)
	r.pageFill(image.Rect(b.Max.X-lw, b.Min.Y, b.Max.X, b.Max.Y), in.Line, 1)
	step, long, short := float64(r.s(387))/20, r.s(21)/2, r.s(21)/4
	for i := 0; ; i++ {
		y := b.Min.Y + lw + int(math.Round(float64(i)*step))
		if y+lw > b.Max.Y {
			return
		}
		n := short
		if i%5 == 0 {
			n = long
		}
		r.pageFill(image.Rect(b.Max.X-lw-n, y, b.Max.X-lw, y+lw), in.Line, 0.8)
	}
}

// pageKeyState is how a key is shown.
type pageKeyState int

const (
	pageKeyNormal pageKeyState = iota
	pageKeyDown                // under a finger
	pageKeyChosen              // the one of a few that is on: the calendar's Day, Week or Month
)

// pageButton draws a key in b: a rectangle with the top left and the bottom right corner cut slanted, a
// quarter of its height, its label in the middle, in a smaller face (down to 70%) where it is too wide for the
// key and cut only past that. The edge stays inside b, which is also the tap area. It says the label shown.
func (r *renderer) pageButton(b image.Rectangle, label string, state pageKeyState, in pageInk) (shown string) {
	if b.Empty() || r.over.record {
		return ""
	}
	fill, edge, ink, lw := in.Key, in.Accent, in.Hot, r.sk()*1.1
	switch state {
	case pageKeyDown:
		fill, edge = lerp(in.Ground, in.Accent, 0.3), in.Hot
	case pageKeyChosen:
		fill, ink, lw = lerp(in.Ground, in.Accent, 0.2), in.Accent, r.sk()*2.2
	}
	r.pagePoly(pageKeyShape(b, 0), fill, 1)
	r.pagePolyEdge(pageKeyShape(b, lw/2), lw, edge)
	room := b.Dx() - b.Dy()/2
	f := r.pageShrink(r.faces().button, func(g font.Face) bool { return r.width(g, label) <= room })
	text := r.pageFit(f, label, room)
	r.text(f, text, b.Min.X+(b.Dx()-r.width(f, text))/2, b.Min.Y+(b.Dy()+capHeight(f))/2, ink)
	return text
}

// pageKeyShape is the key's six corners in b drawn in by in.
func pageKeyShape(b image.Rectangle, in float64) []pagePt {
	x0, y0, x1, y1 := float64(b.Min.X)+in, float64(b.Min.Y)+in, float64(b.Max.X)-in, float64(b.Max.Y)-in
	c := float64(b.Dy()) / 4
	return []pagePt{{x0 + c, y0}, {x1, y0}, {x1, y1 - c}, {x1 - c, y1}, {x0, y1}, {x0, y0 + c}}
}

// pageRow writes a name at the left of b and a value at its right, on one line in b's middle: the name in
// the dim, the value in the text color. Where both do not fit they take a smaller face together, down to
// 70%; only then the name is cut to what the value leaves, the value to b if it alone is wider (the name is
// then left out). It says what it wrote.
func (r *renderer) pageRow(b image.Rectangle, nameFace, valueFace font.Face, name, value string, in pageInk) (shownName, shownValue string) {
	// Both in a smaller face, down to 70%, before either is cut.
	gap := r.s(12)
	nf, vf := nameFace, valueFace
	for _, pct := range pageSteps {
		nf, vf = r.pageScaled(nameFace, pct), r.pageScaled(valueFace, pct)
		need := r.width(vf, value)
		if name != "" && value != "" {
			need += gap + r.width(nf, name)
		}
		if need <= b.Dx() {
			break
		}
	}
	nameFace, valueFace = nf, vf
	base := b.Min.Y + (b.Dy()+capHeight(valueFace))/2
	shownValue = r.pageFit(valueFace, value, b.Dx())
	vw := r.width(valueFace, shownValue)
	r.text(valueFace, shownValue, b.Max.X-vw, base, in.Hot)
	room := b.Dx() - vw
	if shownValue != "" {
		room -= gap
	}
	if shownValue == value && room > r.width(nameFace, "…") {
		shownName = r.pageFit(nameFace, name, room)
		r.text(nameFace, shownName, b.Min.X, base, in.Dim)
	}
	return shownName, shownValue
}

// pagePt is a point of a shape, in pixels and not whole.
type pagePt struct{ x, y float64 }

// pagePoly fills the shape pts (a convex or not, closed polygon) with c at the opacity a, the edge
// smoothed: four rows of samples a pixel row and the exact cover along each.
func (r *renderer) pagePoly(pts []pagePt, c color.RGBA, a float64) {
	if len(pts) < 3 || r.over.record {
		return
	}
	lo, hi := pts[0].y, pts[0].y
	left, right := pts[0].x, pts[0].x
	for _, p := range pts {
		lo, hi = min(lo, p.y), max(hi, p.y)
		left, right = min(left, p.x), max(right, p.x)
	}
	x0, x1 := int(math.Floor(left)), int(math.Ceil(right))
	cover := make([]float64, x1-x0+1)
	const sub = 4
	for y := int(math.Floor(lo)); y < int(math.Ceil(hi)); y++ {
		clear(cover)
		for k := 0; k < sub; k++ {
			sy := float64(y) + (float64(k)+0.5)/sub
			var xs []float64
			for i, p := range pts {
				q := pts[(i+1)%len(pts)]
				if (p.y <= sy) != (q.y <= sy) {
					xs = append(xs, p.x+(sy-p.y)/(q.y-p.y)*(q.x-p.x))
				}
			}
			for i := 1; i < len(xs); i++ {
				for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
					xs[j], xs[j-1] = xs[j-1], xs[j]
				}
			}
			for i := 0; i+1 < len(xs); i += 2 {
				for x := int(math.Floor(xs[i])); x < int(math.Ceil(xs[i+1])); x++ {
					in := min(xs[i+1], float64(x+1)) - max(xs[i], float64(x))
					if x-x0 >= 0 && x-x0 < len(cover) {
						cover[x-x0] += max(in, 0) / sub
					}
				}
			}
		}
		for i, v := range cover {
			r.blendAt(x0+i, y, c, v*a)
		}
	}
}

// pagePolyEdge draws the outline of the closed shape pts, w wide, in c, the edge smoothed.
func (r *renderer) pagePolyEdge(pts []pagePt, w float64, c color.RGBA) {
	if len(pts) < 2 || r.over.record {
		return
	}
	left, right, lo, hi := pts[0].x, pts[0].x, pts[0].y, pts[0].y
	for _, p := range pts {
		left, right, lo, hi = min(left, p.x), max(right, p.x), min(lo, p.y), max(hi, p.y)
	}
	pad := w/2 + 1
	for y := int(math.Floor(lo - pad)); y <= int(math.Ceil(hi+pad)); y++ {
		for x := int(math.Floor(left - pad)); x <= int(math.Ceil(right+pad)); x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			d := math.Inf(1)
			for i, p := range pts {
				d = min(d, pageSegDist(px, py, p, pts[(i+1)%len(pts)]))
			}
			r.blendAt(x, y, c, max(0, min(1, w/2+0.5-d)))
		}
	}
}

// pageSegDist is how far (x, y) is from the segment p to q.
func pageSegDist(x, y float64, p, q pagePt) float64 {
	dx, dy := q.x-p.x, q.y-p.y
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = max(0, min(1, ((x-p.x)*dx+(y-p.y)*dy)/l))
	}
	return math.Hypot(x-(p.x+t*dx), y-(p.y+t*dy))
}
