//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// month is the Month: the narrow column, and on the board a row of the calendars' chips (with more than
// one calendar), the days' names, and the weeks (five or six) as a grid, each day its number, a dot for
// each calendar that has an event on it, and the names of its events, as many as the cell has lines for.
// A cell with events shows at least one name, whatever the number of weeks and the text size; what does not
// fit is counted ("+2") by the number. An event of several days, or all day, is on every day it covers, on a
// tint of its calendar. A tap on an event opens it, a tap on the rest of the cell the day.
func (c *visuCal) month() {
	r, v, l, pg := c.r, c.v, c.l, c.pg
	lang := screenLang()
	titles := []string{locale.MonthYear(v.month, lang), locale.ShortMonthYear(v.month, lang)}
	if m, _, ok := strings.Cut(locale.MonthYear(v.month, lang), " "); ok && v.month.Year() == v.now.Year() {
		titles = append(titles, m)
	}
	// Today's key stands before the tabs, so the tabs, the arrows and Done are where they are in the week.
	var keys []visuCalKey
	if !sameMonth(v.month, v.now) {
		keys = append(keys, visuCalKey{label: tr("today"), kind: calToday})
	}
	keys = append(keys, visuCalKey{label: tr("day"), kind: calViewDay, tab: true})
	if l.week {
		keys = append(keys, visuCalKey{label: tr("week"), kind: calViewWeek, tab: true})
	}
	keys = append(keys, visuCalKey{label: tr("month"), kind: calMonthView, tab: true, chosen: true},
		visuCalKey{icon: "chevron-left", kind: calPrev}, visuCalKey{icon: "chevron-right", kind: calNext},
		visuCalKey{label: tr("done"), kind: calDone})
	c.head(titles, keys)
	c.column(false)

	// The board is drawn at 125% at most, where the old month was: at 150% a day holds no event.
	defer r.calendarFaces()()
	in := pg.F.Inner
	top := c.filters(in)

	first := v.month
	lead := intoWeek(first)
	start := first.AddDate(0, 0, -lead)
	days := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.Local).Day()
	weeks := (lead + days + 6) / 7
	colW := in.Dx() / 7

	label := r.micro
	wdBase := top + capHeight(label) + r.s(4)
	for i := range 7 {
		name := locale.ShortWeekday(start.AddDate(0, 0, i), lang)
		r.text(label, r.visuFit(label, name, colW-r.s(12)), in.Min.X+i*colW+r.s(10), wdBase, pg.In.Dim)
	}
	gridTop := wdBase + r.s(8)
	rowH := (in.Max.Y - gridTop) / weeks
	today := time.Date(v.now.Year(), v.now.Month(), v.now.Day(), 0, 0, 0, 0, time.Local)

	for w := range weeks {
		r.visuFill(image.Rect(in.Min.X, gridTop+w*rowH, in.Max.X, gridTop+w*rowH+1), pg.In.Faint, 1)
		for col := range 7 {
			day := start.AddDate(0, 0, 7*w+col)
			cell := image.Rect(in.Min.X+col*colW, gridTop+w*rowH, in.Min.X+(col+1)*colW, gridTop+(w+1)*rowH)
			r.calHitAdd(calHit{r: cell, kind: calDay, day: day})
			c.monthCell(day, cell, day.Month() == first.Month(), day.Before(today), sameDay(day, today))
		}
	}
	r.visuFill(image.Rect(in.Min.X, gridTop+weeks*rowH, in.Max.X, gridTop+weeks*rowH+1), pg.In.Faint, 1)
	c.reading(image.Rect(in.Min.X, gridTop, in.Max.X, in.Max.Y))
}

// monthCell draws one day of the grid in cell: its number, the dots, the names of its events.
func (c *visuCal) monthCell(day time.Time, cell image.Rectangle, inMonth, past, today bool) {
	r, v, in := c.r, c.v, c.pg.In
	if today {
		r.visuFill(cell, in.Accent, 0.14)
		t := max(2, r.s(3)/2)
		for _, e := range []image.Rectangle{
			image.Rect(cell.Min.X, cell.Min.Y, cell.Max.X, cell.Min.Y+t), image.Rect(cell.Min.X, cell.Max.Y-t, cell.Max.X, cell.Max.Y),
			image.Rect(cell.Min.X, cell.Min.Y, cell.Min.X+t, cell.Max.Y), image.Rect(cell.Max.X-t, cell.Min.Y, cell.Max.X, cell.Max.Y),
		} {
			r.visuFill(e, in.Accent, 1)
		}
	}
	size := 18
	if cell.Dy() >= r.s(88) {
		size = 22
	}
	num := r.textFace(false, size)
	ink := in.Hot
	switch {
	case today:
		num, ink = r.textFace(true, size), in.Accent
	case !inMonth:
		ink = in.Line
	case past:
		ink = in.Dim
	}
	pad := r.s(10)
	base := cell.Min.Y + capHeight(num) + r.s(7)
	n := strconv.Itoa(day.Day())
	r.text(num, n, cell.Min.X+pad, base, ink)

	evs := eventsOn(v.events, day)
	if len(evs) == 0 {
		return
	}
	// The dots, from the right: a calendar each, three at most.
	dot := max(2, r.s(4))
	x := cell.Max.X - pad - dot
	var seen []string
	for _, e := range evs {
		if len(seen) == 3 || slices.Contains(seen, e.Calendar) {
			continue
		}
		seen = append(seen, e.Calendar)
		col := c.col(e.Calendar)
		if past {
			col = c.fade(col, 0.5)
		}
		r.aaDisc(float64(x), float64(base-capHeight(num)/2), float64(dot), col)
		x -= 2*dot + r.s(6)
	}

	lh := capHeight(r.micro) + r.s(7)
	y0 := cell.Min.Y + capHeight(num) + r.s(10)
	lines := (cell.Max.Y - r.s(3) - y0) / lh
	if lines <= 0 {
		// No line under the number: the first name beside it, so the day is not an empty one.
		nx := cell.Min.X + pad + r.width(num, n) + r.s(10)
		room := x - nx
		if room > r.s(24) {
			r.text(r.micro, r.visuFit(r.micro, evs[0].Summary, room), nx, base, c.nameInk(past))
			r.calHitAdd(calHit{r: image.Rect(nx, cell.Min.Y, x+r.s(4), base+r.s(6)), kind: calEvent, ev: evs[0]})
		}
		return
	}
	shown := min(lines, len(evs))
	if hidden := len(evs) - shown; hidden > 0 {
		more := "+" + strconv.Itoa(hidden)
		w := r.width(r.micro, more)
		r.text(r.micro, more, x-w+2*dot, base, in.Warm)
	}
	for i := range shown {
		e := evs[i]
		// The name begins where the day's number does (pad from the cell's edge); the calendar's stripe stands
		// before it, in the cell's margin.
		line := image.Rect(cell.Min.X+r.s(4), y0+i*lh, cell.Max.X-r.s(4), y0+(i+1)*lh-r.s(2))
		col := c.col(e.Calendar)
		if past {
			col = c.fade(col, 0.5)
		}
		if e.AllDay || multiDay(e) {
			r.roundRect(line, r.s(4), c.boxFill(col))
		}
		sw := max(2, r.s(3))
		r.visuFill(image.Rect(line.Min.X+r.s(1), line.Min.Y+r.s(2), line.Min.X+r.s(1)+sw, line.Max.Y-r.s(2)), col, 1)
		tx := cell.Min.X + pad
		r.text(r.micro, r.visuFit(r.micro, e.Summary, line.Max.X-tx-r.s(2)), tx, line.Max.Y-(line.Dy()-capHeight(r.micro))/2, c.nameInk(past))
		r.calHitAdd(calHit{r: line, kind: calEvent, ev: e})
	}
}

// nameInk is the color of an event's name: the text's, dimmed on a day gone by.
func (c *visuCal) nameInk(past bool) color.RGBA {
	if past {
		return c.pg.In.Dim
	}
	return c.pg.In.Hot
}
