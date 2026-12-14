//go:build !dot && !spot

package display

import (
	"fmt"
	"image"

	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// agenda is the Coming up: the wide column, and on the board one line an event, each day under its heading
// (its name, its date or how many days off it is, and its weather), as the old refined list had it, drawn in
// the board. Today's events carry their countdown, the next one's filled in the accent; a tap on an event
// opens it, a tap on a heading that day. A swipe up or down moves a page of lines (calAgendaMax and
// calAgendaStep, as the old list left them).
func (c *visuCal) agenda() {
	r, v, l, pg := c.r, c.v, c.l, c.pg
	c.head([]string{tr("coming_up")}, []visuCalKey{{label: tr("month"), kind: calMonthView}, {label: tr("done"), kind: calDone}})
	c.column(true)

	board := pg.F.Inner
	rows := agendaRows(v.events, v.now)
	top, bottom := board.Min.Y, board.Max.Y
	// The rows grow with the text size, as the settings' rows do.
	height := func(a agendaRow) int {
		if a.ev == nil {
			return r.grownForText(r.s(34))
		}
		return r.grownForText(r.s(33))
	}
	most, used := len(rows), 0
	for most > 0 && used+height(rows[most-1]) <= bottom-top {
		most--
		used += height(rows[most])
	}
	r.calMu.Lock()
	r.calAgendaMax = most
	r.calMu.Unlock()
	if len(rows) == 0 {
		if !r.calTrouble(v, board) {
			msg := tr("nothing_in_the_next_two_weeks")
			if !v.loaded {
				msg = tr("reading_the_calendar")
			}
			r.text(r.body, r.visuFit(r.body, msg, board.Dx()), board.Min.X+r.s(10), top+r.s(50), pg.In.Dim)
		}
		return
	}

	right := board.Max.X - r.s(16)
	timeW := max(r.width(r.tiny, clockText(atHour(v.now, 10))), r.width(r.tiny, tr("all_day"))) + r.s(14)
	first := min(max(v.scroll, 0), most)
	filled := true // the first countdown is the next event's, in the accent
	y, shown := top, 0
	defer func() {
		// A swipe moves a page of these rows less one, however many the page held.
		r.calMu.Lock()
		r.calAgendaStep = max(shown-1, 1)
		r.calMu.Unlock()
	}()
	for i := first; i < len(rows) && y+height(rows[i]) <= bottom; i++ {
		shown++
		row := rows[i]
		h := height(row)
		if row.ev == nil {
			if i+1 < len(rows) && y+h+height(rows[i+1]) > bottom {
				break // a heading with none of its day's events under it is left for the next page
			}
			ahead := daysBetween(v.now, row.day)
			name := agendaDayName(row.day, v.now)
			hb := y + r.grownForText(r.s(24)) // the heading's baseline
			// Today's heading alone is in the accent.
			ink := pg.In.Hot
			if sameDay(row.day, v.now) {
				ink = pg.In.Accent
			}
			name = r.visuFit(r.tiny, name, right-board.Min.X)
			r.text(r.tiny, name, board.Min.X, hb, ink)
			extra := fmt.Sprintf(tr("ui_cal_in_days"), ahead)
			if ahead < 2 {
				extra = locale.ShortDate(row.day, screenLang())
			}
			wx := right
			if l.weather {
				wx = r.dayWeather(v.forecast, row.day, right, hb, r.micro, 22, false)
			}
			ex := board.Min.X + r.width(r.tiny, name) + r.s(12)
			if room := wx - r.s(12) - ex; room > r.s(30) {
				r.text(r.micro, r.visuFit(r.micro, extra, room), ex, hb, pg.In.Dim)
			}
			r.fxLine(float64(board.Min.X), float64(y+h-r.s(2)), float64(right), float64(y+h-r.s(2)), float64(r.s(2)), pg.In.Faint, 1)
			r.calHitAdd(calHit{r: image.Rect(board.Min.X, y, right, y+h), kind: calDay, day: row.day})
			y += h
			continue
		}
		e := *row.ev
		col := v.color(e.Calendar)
		box := image.Rect(board.Min.X, y+r.s(2), right, y+h-r.s(1))
		r.cardRect(box, r.s(8), calWash(10))
		cy := (box.Min.Y + box.Max.Y) / 2
		r.roundRect(image.Rect(box.Min.X+r.s(8), cy-r.s(9), box.Min.X+r.s(13), cy+r.s(9)), r.s(2), col)
		base := cy + capHeight(r.tiny)/2
		tx := box.Min.X + r.s(24)
		when := tr("all_day")
		if !e.AllDay {
			when = clockText(e.Start)
			if !sameDay(e.Start, row.day) {
				when = fmt.Sprintf(tr("ui_cal_until_cap_s"), clockText(e.End))
			}
		}
		r.text(r.tiny, r.visuFit(r.tiny, when, timeW), tx, base, pg.In.Dim)
		tx += timeW
		chipAt := right - r.s(8)
		if l.countdowns && !e.AllDay && sameDay(row.day, v.now) {
			if t := countdownText(v.now, e.Start, e.End); t != "" {
				chipAt = r.countChip(t, chipAt, cy, filled, r.micro) - r.s(10)
				filled = false
			}
		}
		if icon := keywordIcon(e.Summary); icon != "" && l.icons {
			r.mdiAt(icon, tx+r.s(11), cy, 22, col)
			tx += r.s(30)
		}
		title := r.visuFit(r.tiny, e.Summary, chipAt-tx-r.s(10))
		r.text(r.tiny, title, tx, base, pg.In.Hot)
		tx += r.width(r.tiny, title) + r.s(18)
		if e.Location != "" && chipAt-tx > r.s(60) {
			r.mdiAt("map-marker", tx+r.s(8), cy, 18, pg.In.Dim)
			r.text(r.micro, r.visuFit(r.micro, e.Location, chipAt-tx-r.s(22)), tx+r.s(20), cy+capHeight(r.micro)/2, pg.In.Dim)
		}
		r.calHitAdd(calHit{r: box, kind: calEvent, ev: e})
		y += h
	}
	// A list longer than the page: a bar at the edge shows where in it the page is.
	if most > 0 {
		c.scrollBar(top, bottom, float64(first)/float64(len(rows)), float64(len(rows)-most)/float64(len(rows)))
	}
}
