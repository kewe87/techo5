//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// The calendar page in the layout "command". The Month and the
// Week have the narrow column and a broad board, the Day and the Coming up the wide column; every view is
// drawn in the frame of page_frame.go, in its areas and nowhere else, with no foot (the board has the whole
// height). calendarPage (render_calendar.go) branches here, and the old drawing stays as it was for every
// other skin.
//
// What the finger can do is what it could: every tap area goes through calHitAdd, so calendarGesture
// (calendar.go) takes it as before, and the drawing of the Day and of the Coming up say, as the old ones did,
// how far they scroll. What is new in the Day is only that it is always on its hours: the list the "Day
// timeline" switch turned on is not drawn in this layout.
//
// The views are in page_calendar_month.go (Month), page_calendar_week.go (Week and Day on their hours),
// page_calendar_list.go (Coming up), the windows over the board (an event, the calendars) in
// page_calendar_window.go.

// pageCal is the calendar page in the making: the frame, what it shows, and the switches it is drawn by.
type pageCal struct {
	r  *renderer
	pg *pageBuilder
	v  calendarView
	l  calLook
	// doneKey is a window's own Done, which a press shows; the rest of the page round the window does not.
	doneKey image.Rectangle
	// night is whether the page is drawn in the night's inks (pageInks(true)): by the clock, not by a tone laid
	// over the finished frame.
	night bool
}

// pageCalendar draws the calendar page in the layout "command": the head, the column, the board, and over
// the board a window when an event or the list of calendars is open. At night the page is drawn in the
// night's inks (pageInks(true)) and the calendars' colors are taken to the night's tone where they are used
// (pageCal.col), so no frame is toned afterwards.
func (r *renderer) pageCalendar(v calendarView, l calLook) {
	press := r.press.on
	chips := v.chipsOpen && len(v.order) > 1
	// Under a window a finger is on the window, or beside it, where a tap only closes it.
	r.press.on = press && !chips && v.detail == nil
	week := !v.day.IsZero() && v.week && l.week
	day := !v.day.IsZero() && !week
	agenda := v.day.IsZero() && v.agenda
	col := pageNarrow
	if day || agenda {
		col = pageWide
	}
	night := nightNow(v.now)
	c := &pageCal{r: r, pg: newPageBuilder(r, col, false, night), v: v, l: l, night: night}
	if night {
		// The canvas under the page is the day's ground: at night it is the night's.
		r.pageFill(r.dst.Rect, c.pg.In.Ground, 1)
	}
	c.pg.Frame()
	switch {
	case week:
		c.week()
	case day:
		c.day()
	case agenda:
		c.agenda()
	default:
		c.month()
	}
	switch {
	case chips:
		r.press.on = press && v.detail == nil
		c.calendarsWindow()
	case v.detail != nil:
		r.press.on = press
		c.eventWindow(*v.detail)
	}
	c.pg.Done()
	r.press.on = press
	// A tap beside a window only closes it and shows no press, as the old page showed none.
	c.press()
}

// pageOutside marks the tap areas round a window (they are of the kind that closes it), which show no press.
const pageOutside = "outside"

// pageCalKey is something in the head a finger can use: a key, a tab of the Day, Week and Month switch, an
// arrow.
type pageCalKey struct {
	label  string
	icon   string // an arrow, drawn instead of the label
	kind   calHitKind
	tab    bool // a word of the switch, not a key
	chosen bool // the tab of the view shown: no key, and a tap on it does nothing
}

// head writes the title in the head's left, in the accent (the first of titles that fits), and the keys
// along its right, from the last of them: the title gives way to the keys, which take smaller words where
// the head is not wide enough for both. Every key's tap area is the key.
func (c *pageCal) head(titles []string, keys []pageCalKey) {
	r, in := c.r, c.pg.In
	h := c.pg.F.Head
	kh := min(r.s(42)*(100+min(max(r.textSize, 100), 200))/200, h.Dy())
	top := h.Min.Y + (h.Dy()-kh)/2
	gap := r.s(14)

	// The keys and the tabs are the same size and stand in the same places in every view: the tabs' face is
	// the page's tiny one at every text size (it grows with it, never shrinks), the keys' widths are their
	// labels' and the least a key has. What gives way where the head is short is the title, which takes a
	// shorter form (below), never the tabs.
	type item struct {
		key pageCalKey
		w   int
	}
	tab := r.tiny
	var items []item
	for _, k := range keys {
		w := 0
		switch {
		case k.icon != "":
			w = max(kh, r.s(52))
		case k.tab:
			w = r.width(tab, k.label) + r.s(16)
		default:
			// The same height as the window's key is, not the head's cut one: Done is as wide in both.
			w = r.pageKeyWidth(r.s(42)*(100+min(max(r.textSize, 100), 200))/200, pageHeadKeyMin, k.label)
		}
		items = append(items, item{k, w})
	}
	x := h.Max.X
	left := h.Max.X
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		b := image.Rect(x-it.w, top, x, top+kh)
		switch {
		case it.key.icon != "":
			r.mdiAt(it.key.icon, (b.Min.X+b.Max.X)/2, (b.Min.Y+b.Max.Y)/2, 26, in.Hot)
		case it.key.tab:
			tb := top + (kh+capHeight(tab))/2
			ink := in.Dim
			if it.key.chosen {
				ink = in.Accent
				r.pageFill(image.Rect(b.Min.X+r.s(8), tb+r.s(9), b.Max.X-r.s(8), tb+r.s(9)+max(2, r.s(3)/2)), in.Accent, 1)
			}
			r.text(tab, it.key.label, b.Min.X+(b.Dx()-r.width(tab, it.key.label))/2, tb, ink)
		default:
			r.pageButton(b, it.key.label, pageKeyNormal, in)
		}
		if !(it.key.tab && it.key.chosen) {
			r.calHitAdd(calHit{r: b, kind: it.key.kind})
		}
		left = b.Min.X
		x -= it.w + gap
		if i > 0 && items[i-1].key.tab && !it.key.tab {
			x -= r.s(10)
		}
	}
	tf, title := r.headTitle(titles, left-gap-h.Min.X)
	r.text(tf, title, h.Min.X, h.Min.Y+(h.Dy()+capHeight(tf))/2, in.Accent)
}

// monthTitles are the ways the Month's title is said, the longest first: month and year, the short month and
// year, this year's month alone, the short month alone ("Dec", "Dez."). Where the keys leave little room the
// title says less; it is not cut (headTitle).
func monthTitles(month, now time.Time, lang string) []string {
	titles := []string{locale.MonthYear(month, lang), locale.ShortMonthYear(month, lang)}
	if m, _, ok := strings.Cut(locale.MonthYear(month, lang), " "); ok && month.Year() == now.Year() {
		titles = append(titles, m)
	}
	if m, _, ok := strings.Cut(locale.ShortMonthYear(month, lang), " "); ok {
		titles = append(titles, m)
	}
	return titles
}

// weekTitles are the ways the Week's title is said, the longest first, the days' numbers last: "14.–20.".
func weekTitles(first time.Time) []string {
	last := first.AddDate(0, 0, 6)
	days := fmt.Sprintf("%d–%d", first.Day(), last.Day())
	if screenLang() == "de" {
		days = fmt.Sprintf("%d.–%d.", first.Day(), last.Day())
	}
	return []string{weekTitle(first, false), weekTitle(first, true), days}
}

// dayTitles are the ways the Day's title is said, the longest first: the long date, the short one with the
// weekday's two letters, the date alone, the day's number.
func dayTitles(day time.Time, lang string) []string {
	return []string{locale.LongDate(day, lang), locale.ShortDate(day, lang), locale.ShortMonthDay(day, lang), day.Format("2")}
}

// headTitle is the title for a head that has room for it: the first of titles (the longest first, the last a
// short one) that fits in the page's small face, else in its tiny one, else in its micro one; and where not
// even the last does, that one cut. Where the keys leave little room the title says less, it is not cut.
func (r *renderer) headTitle(titles []string, room int) (font.Face, string) {
	for _, f := range []font.Face{r.small, r.tiny, r.micro} {
		for _, t := range titles {
			if r.width(f, t) <= room {
				return f, t
			}
		}
	}
	return r.micro, r.pageFit(r.micro, titles[len(titles)-1], room)
}

// outside makes the tap areas round a window: everything but the ring's field, in the kind that closes the
// window, so no finger is the page's where the ring is.
func (c *pageCal) outside(kind calHitKind) {
	r, f := c.r, c.pg.F.Ring
	for _, b := range []image.Rectangle{
		image.Rect(0, 0, r.w, f.Min.Y),
		image.Rect(f.Max.X, f.Min.Y, r.w, r.h),
		image.Rect(0, f.Min.Y, f.Min.X, r.h),
		image.Rect(f.Min.X, f.Max.Y, f.Max.X, r.h),
	} {
		if !b.Empty() {
			r.calHitAdd(calHit{r: b, kind: kind, cal: pageOutside})
		}
	}
}

// pagePick is the first of texts that fits w wide in one of faces (the first text in each face, from the
// largest down, before the next text: the whole word in a smaller face before a short one in a larger), and
// the face; where none fits, the last text in the last face, cut.
func (r *renderer) pagePick(faces []font.Face, texts []string, w int) (font.Face, string) {
	for _, t := range texts {
		for _, f := range faces {
			if r.width(f, t) <= w {
				return f, t
			}
		}
	}
	f, t := faces[len(faces)-1], texts[len(texts)-1]
	return f, r.pageFit(f, t, w)
}

// pageWord is pagePick for a word that is never to be cut: the first of texts that fits w wide in one of
// faces, and the face; none (false) where no text fits, and the caller draws nothing.
func (r *renderer) pageWord(faces []font.Face, texts []string, w int) (font.Face, string, bool) {
	for _, t := range texts {
		for _, f := range faces {
			if t != "" && r.width(f, t) <= w {
				return f, t, true
			}
		}
	}
	return nil, "", false
}

// pageSmall are the faces of the words under a figure and of a line of a list: the page's tiny one, then its
// micro, never smaller. A word that does not fit in the micro face is not shown in a smaller one but left
// out (pageWord), or said by a shorter word.
func (r *renderer) pageSmall() []font.Face {
	return []font.Face{r.tiny, r.micro}
}

// weekdayWord is the weekday's name for the column under its number, w wide: the whole name in the page's tiny
// or micro face where it fits, else its two letters; never in a face smaller than micro and never cut (where
// not even the two letters fit, the face is the micro and the text is empty).
func (r *renderer) weekdayWord(day time.Time, lang string, w int) (font.Face, string) {
	if f, t, ok := r.pageWord(r.pageSmall(), []string{locale.Weekday(day, lang), locale.ShortWeekday(day, lang)}, w); ok {
		return f, t
	}
	return r.micro, ""
}

// pageBold are bold faces at the sizes given (the Show 5's units), as the headlines have them: past 125%
// text size they stop growing.
func (r *renderer) pageBold(units ...int) []font.Face {
	out := make([]font.Face, len(units))
	for i, n := range units {
		if r.textSize > headlineMost {
			n = n * headlineMost / r.textSize
		}
		out[i] = r.textFace(true, n)
	}
	return out
}

// focus is the day the column is about and its events, and whether the page has them: the Day's day, else
// today, whose events are there when the month, the week or the agenda shown holds today.
func (c *pageCal) focus() (day time.Time, evs []hass.Event, have bool) {
	v := c.v
	switch {
	case !v.day.IsZero() && !(v.week && c.l.week):
		day, have = v.day, v.loaded
	case !v.day.IsZero():
		day = v.now
		have = v.loaded && daysBetween(weekStart(v.day), v.now) >= 0 && daysBetween(weekStart(v.day), v.now) < 7
	case v.agenda:
		day, have = v.now, v.loaded
	default:
		day, have = v.now, v.loaded && sameMonth(v.month, v.now)
	}
	if have {
		evs = eventsOn(v.events, day)
	}
	return day, evs, have
}

// nextOf is the event the column's "next" says: on today, the first timed one that is not over, else
// (another day) the first timed one of the day.
func (c *pageCal) nextOf(day time.Time, evs []hass.Event) (hass.Event, bool) {
	for _, e := range evs {
		if e.AllDay {
			continue
		}
		if sameDay(day, c.v.now) && !e.End.After(c.v.now) && e.End.After(e.Start) {
			continue
		}
		return e, true
	}
	return hass.Event{}, false
}

// pageUpcoming is one line of the column's "upcoming": an event and the day it is on.
type pageUpcoming struct {
	ev  hass.Event
	day time.Time
}

// upcoming are the events the wide column lists: the Day's, from now on where it is today, and the
// agenda's first.
func (c *pageCal) upcoming(day time.Time, evs []hass.Event) []pageUpcoming {
	var out []pageUpcoming
	if c.v.agenda && c.v.day.IsZero() {
		for _, row := range agendaRows(c.v.events, c.v.now) {
			if row.ev != nil {
				out = append(out, pageUpcoming{*row.ev, row.day})
			}
		}
		return out
	}
	var allDay []pageUpcoming
	for _, e := range evs {
		switch {
		case e.AllDay:
			allDay = append(allDay, pageUpcoming{e, day})
		case sameDay(day, c.v.now) && !e.End.After(c.v.now) && e.End.After(e.Start):
		default:
			out = append(out, pageUpcoming{e, day})
		}
	}
	return append(out, allDay...) // the ones with a time first
}

// column deals the column's blocks (skinpack.PageBlocks "calendar"): the day, how many events it has, the next
// one, and in the wide column the ones coming. The narrow column has the first three.
func (c *pageCal) column(wide bool) {
	r, pg, in := c.r, c.pg, c.pg.In
	day, evs, have := c.focus()
	lang := screenLang()
	numFaces := r.pageBold(72, 60, 48)
	if wide {
		numFaces = r.pageBold(84, 72, 60, 48)
	}

	dayBlock := pageBlock{Name: "day", Weight: 9}
	dayLayout := func(w int) (num font.Face, wd font.Face, name string) {
		n := strconv.Itoa(day.Day())
		for _, f := range numFaces {
			if num = f; r.width(f, n) <= w {
				break
			}
		}
		wd, name = r.weekdayWord(day, lang, w)
		return num, wd, name
	}
	dayBlock.Height = func(r *renderer, w int) int {
		num, wd, _ := dayLayout(w)
		return capHeight(num) + r.s(14) + capHeight(wd) + r.s(6)
	}
	dayBlock.Draw = func(pg *pageBuilder, at image.Rectangle) {
		num, wd, name := dayLayout(at.Dx())
		y := at.Min.Y + capHeight(num)
		r.text(num, strconv.Itoa(day.Day()), at.Min.X, y, in.Hot)
		r.text(wd, name, at.Min.X, y+r.s(14)+capHeight(wd), in.Accent)
	}

	// A figure and under it, in the dim, what it counts: the day's events, the next one's time.
	figure := func(name string, weight int, faces []font.Face, texts func() []string, label func() string, draw func(at image.Rectangle)) pageBlock {
		// The word under it is whole or not there: in the narrow column at a large text size it is left out.
		lay := func(w int) (f font.Face, text string, lf font.Face, lab string) {
			f, text = r.pagePick(faces, texts(), w)
			lf, lab, _ = r.pageWord(r.pageSmall(), []string{label()}, w)
			return
		}
		return pageBlock{Name: name, Weight: weight,
			Height: func(r *renderer, w int) int {
				f, _, lf, lab := lay(w)
				if lab == "" {
					return capHeight(f) + r.s(6)
				}
				return capHeight(f) + r.s(10) + capHeight(lf) + r.s(6)
			},
			Draw: func(pg *pageBuilder, at image.Rectangle) {
				f, text, lf, lab := lay(at.Dx())
				y := at.Min.Y + capHeight(f)
				r.text(f, text, at.Min.X, y, in.Hot)
				if lab != "" {
					r.text(lf, lab, at.Min.X, y+r.s(10)+capHeight(lf), in.Dim)
				}
				if draw != nil {
					draw(at)
				}
			}}
	}

	var blocks []pageBlock
	blocks = append(blocks, dayBlock)
	if have {
		count := figure("count", 6, r.pageBold(48, 40, 32), func() []string { return []string{strconv.Itoa(len(evs))} },
			func() string { return tr("ui_cal_events") }, nil)
		blocks = append(blocks, count)
		if e, ok := c.nextOf(day, evs); ok {
			at := []string{clockText(e.Start), shortClock(e.Start)}
			if !sameDay(day, c.v.now) {
				at = []string{locale.ShortWeekday(day, lang) + " " + clockText(e.Start), clockText(e.Start), shortClock(e.Start)}
			}
			next := figure("next", 5, r.pageBold(34, 28, 24), func() []string { return at },
				func() string { return tr("ui_cal_next_one") },
				func(rect image.Rectangle) { pg.Slot("calendar.next", rect) })
			blocks = append(blocks, next)
		}
	}
	if wide {
		if up := c.upcoming(day, evs); len(up) > 0 && have {
			blocks = append(blocks, c.upcomingBlock(up, blocks))
		}
	}
	pg.Column("calendar", blocks)
}

// upcomingBlock is the wide column's list of the coming events: as many rows as the column has room for
// under the blocks before it (at most four), each its start and its title beside a bar of the calendar's
// color. A tap on a row opens the event.
func (c *pageCal) upcomingBlock(up []pageUpcoming, before []pageBlock) pageBlock {
	r, in := c.r, c.pg.In
	rowH := func() int { return r.tiny.Metrics().Height.Ceil() + r.small.Metrics().Height.Ceil() + r.s(14) }
	return pageBlock{Name: "upcoming", Weight: 8,
		Height: func(r *renderer, w int) int {
			used := 0
			for _, b := range before {
				used += b.Height(r, w) + r.s(14)
			}
			n := min(len(up), 4, max((c.pg.F.Column.Dy()-used+r.s(14))/rowH(), 1))
			return n*rowH() - r.s(14)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			for i, u := range up {
				row := image.Rect(at.Min.X, at.Min.Y+i*rowH(), at.Max.X, at.Min.Y+(i+1)*rowH()-r.s(14))
				if row.Max.Y > at.Max.Y {
					break
				}
				col := c.col(u.ev.Calendar)
				r.pageFill(image.Rect(row.Min.X, row.Min.Y+r.s(3), row.Min.X+max(2, r.s(4)), row.Max.Y-r.s(3)), col, 1)
				tx := row.Min.X + r.s(14)
				whens := []string{tr("all_day")}
				if !u.ev.AllDay {
					whens = []string{clockText(u.ev.Start), shortClock(u.ev.Start)}
				}
				if !sameDay(u.day, c.v.now) {
					wd := locale.ShortWeekday(u.day, screenLang()) + " "
					whens = append([]string{wd + whens[0]}, whens...)
				}
				// Whole or not there: a time cut short says nothing.
				if wf, when, ok := r.pageWord(r.pageSmall(), whens, row.Max.X-tx); ok {
					r.text(wf, when, tx, row.Min.Y+capHeight(r.tiny)+r.s(2), in.Dim)
				}
				f, name := r.pagePick(append([]font.Face{r.small}, r.pageSmall()...), []string{u.ev.Summary}, row.Max.X-tx)
				r.text(f, name, tx, row.Min.Y+r.tiny.Metrics().Height.Ceil()+capHeight(f)+r.s(4), in.Hot)
				r.calHitAdd(calHit{r: row, kind: calEvent, ev: u.ev})
			}
		},
	}
}

// filters draws the calendars' chips in a row across the top of in (a "+N" key at the end for those that
// do not fit, which opens the list of them all), and says where under it the board's content begins. It
// draws nothing with a single calendar.
func (c *pageCal) filters(in image.Rectangle) int {
	r, v := c.r, c.v
	if len(v.order) < 2 {
		return in.Min.Y
	}
	_, ch := r.chipFace(true)
	cy := in.Min.Y + ch/2
	most := r.s(chipNameMost)
	moreW := max(r.s(70), r.width(r.faces().button, "+"+strconv.Itoa(len(v.order)))+r.s(36))
	x, shown := in.Min.X, 0
	for i, cal := range v.order {
		w := r.chipWidth(v, cal, true, most)
		end := in.Max.X
		if i < len(v.order)-1 {
			end -= r.chipGap(true) + moreW
		}
		if x+w > end {
			break
		}
		x += w + r.chipGap(true)
		shown++
	}
	c.chips(v.order[:shown], in.Min.X, cy, true, most)
	if shown < len(v.order) {
		b := image.Rect(x, in.Min.Y, x+moreW, in.Min.Y+ch)
		r.pageButton(b, "+"+strconv.Itoa(len(v.order)-shown), pageKeyNormal, c.pg.In)
		r.calHitAdd(calHit{r: b, kind: calChipsMore})
	}
	return in.Min.Y + ch + r.s(10)
}

// reading says, where the events have not come yet, that they are coming; or, where they will not, why: the
// box of the old page, in the middle of the board. It is whether it said the why.
func (c *pageCal) reading(area image.Rectangle) {
	r, v := c.r, c.v
	if c.trouble(area) || v.loaded {
		return
	}
	msg := tr("reading_the_calendar")
	r.text(r.tiny, r.pageFit(r.tiny, msg, area.Dx()), area.Min.X+(area.Dx()-min(r.width(r.tiny, msg), area.Dx()))/2, area.Min.Y+area.Dy()/2, c.pg.In.Dim)
}
