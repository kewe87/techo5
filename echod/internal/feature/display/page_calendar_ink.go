//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The pieces the calendar's views draw with, in the page's own inks. At night the page is drawn straight in
// the night's inks (pageInks(true)), and a calendar's color is taken to the night's tone where it is used:
// no frame is toned afterwards. The old page's helpers take their colors from the program's palette and so
// cannot be used here; these are their forms in the page's inks.

// tone is a color of the page: the calendar's own by day, its night's tone at night.
func (c *pageCal) tone(col color.RGBA) color.RGBA {
	if c.night {
		return nightTone(col)
	}
	return col
}

// col is a calendar's color on the page.
func (c *pageCal) col(cal string) color.RGBA { return c.tone(c.v.color(cal)) }

// fade is col faded toward the ground by t: a day that is over, a calendar turned off.
func (c *pageCal) fade(col color.RGBA, t float64) color.RGBA { return lerp(col, c.pg.In.Ground, t) }

// boxFill is an event's box in its calendar's color col (as the page has it): the color at half, so the words
// over it read in the text color.
func (c *pageCal) boxFill(col color.RGBA) color.RGBA {
	return color.RGBA{col.R / 2, col.G / 2, col.B / 2, 255}
}

// wash is the ground with a little light laid over it, a for how much: the shade of a box on the page.
func (c *pageCal) wash(a int) color.RGBA { return lerp(c.pg.In.Ground, c.pg.In.Hot, float64(a)/255) }

// chips draws a chip for each of cals from x, around cy: in its color while it is shown, an outline with a
// crossed-out eye while it is hidden, each name at most most wide. A tap on one turns it over. It says where
// it ended.
func (c *pageCal) chips(cals []string, x, cy int, inLine bool, most int) int {
	r, v, in := c.r, c.v, c.pg.In
	f, h := r.chipFace(inLine)
	dot, eye, gap := r.s(6), 16, r.s(30)
	if !r.compactChip(inLine) {
		dot, eye, gap = r.s(8), 20, r.s(36)
	}
	for _, cal := range cals {
		name := r.chipName(v, cal, inLine, most)
		w := r.chipWidth(v, cal, inLine, most)
		b := image.Rect(x, cy-h/2, x+w, cy-h/2+h)
		base := cy + capHeight(f)/2
		if slices.Contains(v.hidden, cal) {
			r.roundStroke(b, float64(h)/2, r.sf(3)/2, c.fade(in.Dim, 0.3))
			r.mdiAt("eye-off", b.Min.X+r.s(16), cy, eye, c.fade(in.Dim, 0.2))
			r.text(f, name, b.Min.X+gap, base, c.fade(in.Dim, 0.15))
		} else {
			col := c.col(cal)
			r.roundRect(b, h/2, lerp(in.Ground, col, 0.28))
			r.aaDisc(float64(b.Min.X+r.s(16)), float64(cy), float64(dot), col)
			r.text(f, name, b.Min.X+gap, base, in.Hot)
		}
		r.calHitAdd(calHit{r: b.Inset(-r.s(3)), kind: calChip, cal: cal})
		x += w + r.chipGap(inLine)
	}
	return x
}

// dayWeather draws a day's forecast with its right edge at right, its words' baseline at base: the icon, size
// tall, then the words. It says where its left edge is, or right when there is none.
func (c *pageCal) dayWeather(days []hass.Day, day time.Time, right, base int, f font.Face, size int, words bool) int {
	r := c.r
	d, ok := dayForecast(days, day)
	if !ok {
		return right
	}
	text := highLow(d)
	if words {
		if w := conditionWords(d.Condition); w != "" {
			text += "  " + w
		}
	}
	x := right - r.width(f, text)
	r.text(f, text, x, base, c.pg.In.Dim)
	name, col := weatherGlyph(d.Condition)
	cx := x - r.s(size)/2 - r.s(6)
	r.mdiAt(name, cx, base-capHeight(f)/2, size, c.tone(col))
	return cx - r.s(size)/2
}

// countChip draws a countdown chip with its right edge at right, around cy, in f: filled in the accent for the
// next event, a box of the page's shade for the rest. It says where its left edge is.
func (c *pageCal) countChip(text string, right, cy int, filled bool, f font.Face) int {
	r, in := c.r, c.pg.In
	w := r.width(f, text) + r.s(20)
	h := r.s(26)
	if f != r.micro {
		h = r.s(30)
	}
	h = max(h, capHeight(f)+r.s(10))
	b := image.Rect(right-w, cy-h/2, right, cy-h/2+h)
	fill, ink := c.wash(22), in.Hot
	if filled {
		fill, ink = in.Accent, in.Ground
	}
	r.roundRect(b, h/2, fill)
	r.text(f, text, b.Min.X+r.s(10), cy+capHeight(f)/2, ink)
	return b.Min.X
}

// pill draws one of the compact controls in b (the day's Later pill, a week's off-hours marker), its words
// centered in the page's micro face.
func (c *pageCal) pill(b image.Rectangle, label string) {
	r, in := c.r, c.pg.In
	r.roundRect(b, b.Dy()/2, in.Key)
	r.roundStroke(b, float64(b.Dy())/2, r.sf(3)/2, c.fade(in.Accent, 0.5))
	m := r.micro.Metrics()
	r.text(r.micro, label, b.Min.X+(b.Dx()-r.width(r.micro, label))/2, b.Min.Y+(b.Dy()+m.Ascent.Ceil()-m.Descent.Ceil())/2, in.Accent)
}

// weekMarker is a day's events before or after the week's hours, at the top or the foot of its column: the
// one's title, or how many; a tap opens the day, which has all its hours.
func (c *pageCal) weekMarker(evs []hass.Event, day time.Time, b image.Rectangle, arrow string) {
	if len(evs) == 0 {
		return
	}
	r := c.r
	text := evs[0].Summary
	if len(evs) > 1 {
		text = strconv.Itoa(len(evs)) + " " + tr("ui_cal_more")
	}
	lead := arrow + " "
	room := b.Dx() - r.s(12) - r.width(r.micro, lead)
	c.pill(b, lead+clipText(r, r.micro, text, room))
	r.calHitAdd(calHit{r: b, kind: calDay, day: day})
}

// trouble says, in a box at the middle of area, why the page has no events to show, when it is more than a
// read still under way: no token to read them with, or every calendar failed. It is whether it said so.
func (c *pageCal) trouble(area image.Rectangle) bool {
	r, v, in := c.r, c.v, c.pg.In
	var msg string
	switch {
	case v.loaded:
		return false
	case v.trouble == home.CalendarNoAccess:
		msg = tr("calendar_needs_a_token")
	case v.trouble == home.CalendarFailed:
		msg = tr("calendar_read_failed")
	default:
		return false
	}
	face, lineH, pad := r.small, r.s(42), r.s(28)
	w := min(area.Dx()-r.s(32), r.s(640))
	lines := r.calWrap(face, msg, w-2*pad)
	h := len(lines)*lineH + 2*pad - r.s(6)
	x, y := area.Min.X+(area.Dx()-w)/2, area.Min.Y+(area.Dy()-h)/2
	box := image.Rect(x, y, x+w, y+h)
	r.roundRect(box, r.s(18), lerp(in.Ground, in.Accent, 0.1))
	for i, line := range lines {
		r.text(face, line, box.Min.X+(w-r.width(face, line))/2, box.Min.Y+pad+r.s(28)+i*lineH, in.Hot)
	}
	return true
}

// press shows the finger that is down on the page, on the tap area it is on, in the page's text color:
// nothing for a tap that only closes a window.
func (c *pageCal) press() {
	r := c.r
	if !r.press.on || r.press.shown {
		return
	}
	h, ok := r.calendarHit(r.press.at)
	if !ok || h.cal == pageOutside {
		return
	}
	switch h.kind {
	case calNone, calOutside, calInside:
		return
	case calViewDay, calViewWeek, calMonthView:
		// A tab of the switch: the press is round its word.
		in := h.r.Inset(r.s(6))
		r.pressOver(in, float64(in.Dy())/2, c.pg.In.Hot)
		return
	}
	r.pressOver(h.r, r.sf(10), c.pg.In.Hot)
}

// fitsIn is whether a line of f with its baseline at base is wholly inside b: a box cut by the board's edge
// keeps its fill and has words only where its line is whole.
func fitsIn(b image.Rectangle, base int, f font.Face) bool {
	return base-capHeight(f) >= b.Min.Y && base+f.Metrics().Descent.Ceil() <= b.Max.Y
}

// pageTitleFaces are the faces an event's title is tried in on the hours, from the page's micro down to 70% of
// it: a title is made smaller before it is broken or cut.
func (r *renderer) pageTitleFaces() []font.Face {
	return []font.Face{r.micro, r.textFace(false, 15), r.textFace(false, 13)}
}

// fitTitle is how a title goes into a box tw wide with room lines: in one line in the largest face it fits;
// else on as many lines as the box has, in the largest face that needs no more; at last the smallest face,
// the last line cut.
func (r *renderer) fitTitle(title string, tw, room int) (font.Face, []string) {
	faces := r.pageTitleFaces()
	for _, f := range faces {
		if r.width(f, title) <= tw {
			return f, []string{title}
		}
	}
	// A line is never wider than the box: a word of its own that is wider than the box (calWrap cannot break
	// it) is no fit in that face.
	within := func(f font.Face, lines []string) bool {
		for _, l := range lines {
			if r.width(f, l) > tw {
				return false
			}
		}
		return true
	}
	if room >= 2 {
		for _, f := range faces {
			if lines := r.calWrap(f, title, tw); len(lines) <= room && within(f, lines) {
				return f, lines
			}
		}
	}
	f := faces[len(faces)-1]
	lines := r.calWrap(f, title, tw)
	if len(lines) > room {
		lines = lines[:room]
		lines[room-1] = clipText(r, f, restOf(title, lines[:room-1]), tw)
	} else if len(lines) == 0 {
		lines = []string{clipText(r, f, title, tw)}
	}
	for i, l := range lines {
		if r.width(f, l) > tw {
			lines[i] = clipText(r, f, l, tw)
		}
	}
	return f, lines
}

// timeWords are the ways an event's time is said, the longest first: the whole span, then its start. Where
// none fits, none is shown (pageWord), never a time cut short.
func timeWords(e hass.Event) []string {
	if !e.End.After(e.Start) {
		return []string{clockText(e.Start), shortClock(e.Start)}
	}
	return []string{clockText(e.Start) + " – " + clockText(e.End), shortClock(e.Start) + " – " + shortClock(e.End), clockText(e.Start), shortClock(e.Start)}
}

// timeBlock draws an event's box on the hours in b: its title and, where there is room, when and where. nt is
// where the box begins before the board's edge cut it: the words stand where they would, and a line is drawn
// only where it is whole inside what shows. week says it is in the week's narrow columns, where the title is
// made smaller, then broken over lines, before it is cut.
func (c *pageCal) timeBlock(e hass.Event, b image.Rectangle, nt int, week bool) {
	r, in := c.r, c.pg.In
	if b.Dx() < r.s(12) {
		return
	}
	col := c.col(e.Calendar)
	fill := c.boxFill(col)
	r.roundRect(b, r.s(min(8, b.Dy()/2)), fill)
	sub := lerp(in.Hot, fill, 0.3)
	if week {
		r.roundRect(image.Rect(b.Min.X+r.s(4), b.Min.Y+r.s(4), b.Min.X+r.s(8), b.Max.Y-r.s(4)), r.s(2), col)
	} else {
		r.roundRect(image.Rect(b.Min.X+r.s(6), b.Min.Y+r.s(6), b.Min.X+r.s(11), b.Max.Y-r.s(6)), r.s(2), col)
	}
	r.calHitAdd(calHit{r: b, kind: calEvent, ev: e})
	icon := ""
	if c.l.icons {
		icon = keywordIcon(e.Summary)
	}
	nh := b.Max.Y - nt
	mid := (nt + b.Max.Y) / 2
	if week {
		tx := b.Min.X + r.s(13)
		tw := b.Max.X - tx - r.s(4)
		lh := r.weekLine()
		withIcon := icon != "" && tw > r.s(60)
		if withIcon {
			tx += r.s(18)
			tw -= r.s(18)
		}
		if nh < r.s(30) {
			f, t := r.pagePick(r.pageTitleFaces(), []string{e.Summary}, tw)
			base := mid + capHeight(f)/2
			if fitsIn(b, base, f) {
				if withIcon {
					r.mdiAt(icon, tx-r.s(11), mid, 15, in.Hot)
				}
				r.text(f, t, tx, base, in.Hot)
			}
			return
		}
		room := max((nh-r.s(6))/lh, 1)
		f, lines := r.fitTitle(strings.Join(strings.Fields(e.Summary), " "), tw, room)
		y := nt + lh
		for i, ln := range lines {
			if fitsIn(b, y, f) {
				if i == 0 && withIcon {
					r.mdiAt(icon, tx-r.s(11), y-lh*6/19, 15, in.Hot)
				}
				r.text(f, ln, tx, y, in.Hot)
			}
			y += lh
		}
		left := room - len(lines)
		if left > 0 {
			if wf, w, ok := r.pageWord([]font.Face{r.micro}, timeWords(e), tw); ok && fitsIn(b, y, wf) {
				r.text(wf, w, tx, y, sub)
				y += lh
				left--
			}
		}
		if left > 0 && e.Location != "" && fitsIn(b, y, r.micro) {
			r.text(r.micro, clipText(r, r.micro, e.Location, tw), tx, y, sub)
		}
		return
	}

	tx := b.Min.X + r.s(20)
	tw := b.Max.X - tx - r.s(8)
	// Two lines where the second one, down to its tails, is inside the box with a little under it: the lines
	// are at 27 and 48 and only as much lower as larger words need to stay clear of the box's top and of each
	// other.
	first := max(r.s(27), r.s(5)+capHeight(r.tiny))
	second := first + max(r.s(21), capHeight(r.micro)+r.tiny.Metrics().Descent.Ceil()+r.s(1))
	// The span with the place after it where that fits whole, else the span, else the start.
	withLoc := func() []string {
		out := timeWords(e)
		if e.Location != "" {
			out = append([]string{out[0] + "  ·  " + e.Location}, out...)
		}
		return out
	}
	if nh >= second+r.micro.Metrics().Descent.Ceil()+r.s(3) {
		if icon != "" {
			if fitsIn(b, nt+first, r.tiny) {
				r.mdiAt(icon, tx+r.s(9), nt+first-r.s(8), 20, in.Hot)
			}
			tx += r.s(24)
			tw -= r.s(24)
		}
		if fitsIn(b, nt+first, r.tiny) {
			r.text(r.tiny, clipText(r, r.tiny, e.Summary, tw), tx, nt+first, in.Hot)
		}
		if fitsIn(b, nt+second, r.micro) {
			if wf, w, ok := r.pageWord([]font.Face{r.micro}, withLoc(), b.Max.X-r.s(28)-b.Min.X); ok {
				r.text(wf, w, b.Min.X+r.s(20), nt+second, sub)
			}
		}
		return
	}
	base := mid + capHeight(r.micro)/2
	if !fitsIn(b, base, r.micro) {
		return
	}
	tx = b.Min.X + r.s(18)
	if icon != "" {
		r.mdiAt(icon, tx+r.s(7), mid, 15, in.Hot)
		tx += r.s(18)
		tw -= r.s(16)
	}
	title := clipText(r, r.micro, e.Summary, tw)
	r.text(r.micro, title, tx, base, in.Hot)
	if rest := tw - r.width(r.micro, title) - r.s(12); rest > r.s(40) {
		if wf, w, ok := r.pageWord([]font.Face{r.micro}, timeWords(e), rest); ok {
			r.text(wf, w, tx+r.width(r.micro, title)+r.s(12), base, sub)
		}
	}
}
