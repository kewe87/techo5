//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// hoursWidth is how wide the hours' names down the left of a board are, with the room after them.
func (r *renderer) hoursWidth() int {
	w := 0
	for _, h := range []int{10, 12, 21, 23} {
		w = max(w, r.width(r.micro, hourLabel(h)))
	}
	return max(w+r.s(14), r.s(52))
}

// hoursColumn is how wide the column of the hours' names (and of the "All day" label over it) is: at least
// least, wide enough for the hours and, up to 96 units, for the label.
func (r *renderer) hoursColumn(least, extra int) int {
	return min(max(least, r.hoursWidth()+extra, r.width(r.micro, tr("all_day"))+r.s(12)), max(r.s(104), r.hoursWidth()+extra))
}

// weekHead is how the seven heads of the week are written, one way for all of them.
type weekHead struct {
	name, num, bold font.Face // the day's name, its number, and today's number: one stage for every column
	names           bool      // the names are there; where even the smallest stage has no room for them, none is
	icon, low       bool      // the weather's icon is there, and the low beside the high
}

// weekHeadLayout is the one size of letters for all seven heads: the largest stage in which the widest of them
// (the name and the number, today's number bold) fits its column of colW; where none does with the names, the
// names are left out of every head. The weather is the same for all: icon and both temperatures where they
// fit every day that has a forecast, else no icon, else the high alone.
func (r *renderer) weekHeadLayout(first, now time.Time, forecast []hass.Day, colW int) weekHead {
	stages := []weekHead{{name: r.tiny, num: r.tiny, bold: r.textFace(true, 26)}, {name: r.micro, num: r.micro, bold: r.textFace(true, 18)}}
	headW := func(st weekHead, names bool) int {
		w := 0
		for i := range 7 {
			day := first.AddDate(0, 0, i)
			nf := st.num
			if sameDay(day, now) {
				nf = st.bold
			}
			n := r.width(nf, day.Format("2"))
			if names {
				n += r.width(st.name, locale.ShortWeekday(day, screenLang())) + r.s(10)
			}
			w = max(w, n)
		}
		return w
	}
	out := stages[len(stages)-1]
	for _, st := range stages {
		if headW(st, true) <= colW-r.s(8) {
			out.name, out.num, out.bold, out.names = st.name, st.num, st.bold, true
			break
		}
	}
	if !out.names {
		for _, st := range stages {
			if headW(st, false) <= colW-r.s(8) {
				out = st
				break
			}
		}
	}
	for _, m := range []struct{ icon, low bool }{{true, true}, {false, true}, {false, false}} {
		fits := true
		for i := range 7 {
			if d, ok := dayForecast(forecast, first.AddDate(0, 0, i)); ok {
				w := r.width(r.micro, weekTemp(d, m.low))
				if m.icon {
					w += r.s(24)
				}
				fits = fits && w <= colW-r.s(6)
			}
		}
		if out.icon, out.low = m.icon, m.low; fits {
			break
		}
	}
	return out
}

// weekTemp is a day's temperature in the week's head: the high and the low, or the high alone.
func weekTemp(d hass.Day, low bool) string {
	if low {
		return highLow(d)
	}
	return fmt.Sprintf("%.0f°", d.High)
}

// week is the Week: the narrow column, and on the board a column a day, under its name, its number and its
// weather, with the all-day events in a strip across them and every other event a box on the hours, as the
// old week had it (render_calendar_time.go: the boxes, their layout and the markers for what is outside the
// hours are the same functions), drawn in the board and not across the panel.
func (c *pageCal) week() {
	r, v, l, pg := c.r, c.v, c.l, c.pg
	first := weekStart(v.day)
	c.head(weekTitles(first), []pageCalKey{
		{label: tr("day"), kind: calViewDay, tab: true}, {label: tr("week"), kind: calViewWeek, tab: true, chosen: true},
		{label: tr("month"), kind: calMonthView, tab: true},
		{icon: "chevron-left", kind: calPrev}, {icon: "chevron-right", kind: calNext}, {label: tr("done"), kind: calDone},
	})
	c.column(false)

	defer r.calendarFaces()()
	board := pg.F.Inner
	gx := board.Min.X + r.hoursColumn(r.s(64), 0)
	right := board.Max.X
	colW := (right - gx) / 7
	hy := board.Min.Y
	hdrH := r.s(58)
	allTop := hy + hdrH + r.s(4)
	allH := r.s(28)
	// The strip has the all-day events; a timed one running past midnight is on the hours of each of its days.
	var allDay []hass.Event
	for _, e := range v.events {
		if e.AllDay {
			allDay = append(allDay, e)
		}
	}
	spans := weekSpans(allDay, first, 7)
	lanes, most := 0, 2
	if l.wide {
		most = 3
	}
	for _, sp := range spans {
		lanes = max(lanes, sp.lane+1)
	}
	strip := max(min(lanes, most), 1)
	top := allTop + strip*allH + r.s(10)
	bottom := board.Max.Y

	// The hours: seven in the morning to nine at night, an hour wider either way for an event outside them;
	// an event further out is a marker at the top or the foot of its day, which opens that day.
	startH, endH := weekHours(v.events, first)
	band := r.minBlock() + r.s(4)
	hoursTop, hoursBottom := top, bottom
	for i := range 7 {
		for _, p := range layoutDay(v.events, first.AddDate(0, 0, i), 0) {
			if p.s1 <= float64(startH) && hoursTop == top {
				hoursTop += band
			}
			if p.s0 >= float64(endH) && hoursBottom == bottom {
				hoursBottom -= band
			}
		}
	}
	hourH := float64(hoursBottom-hoursTop) / float64(endH-startH)
	ytime := func(h float64) int { return hoursTop + int(math.Round((h-float64(startH))*hourH)) }

	head := r.weekHeadLayout(first, v.now, v.forecast, colW)
	stage, showNames, wmode := head, head.names, head
	for i := range 7 {
		day := first.AddDate(0, 0, i)
		cx0 := gx + i*colW
		mid := cx0 + colW/2
		today := sameDay(day, v.now)
		if today {
			r.roundRect(image.Rect(cx0+r.s(2), hy, cx0+colW-r.s(2), bottom), r.s(6), lerp(pg.In.Ground, pg.In.Accent, 0.09))
		}
		wd, num := locale.ShortWeekday(day, screenLang()), day.Format("2")
		nf, bold, wf := stage.num, stage.bold, stage.name
		if today {
			nf = bold
		}
		w1 := r.width(nf, num)
		if showNames {
			w1 += r.width(wf, wd) + r.s(10)
		} else {
			wd = ""
		}
		lx := mid - w1/2
		ink := pg.In.Dim
		if today {
			ink = pg.In.Accent
		}
		r.text(wf, wd, lx, hy+r.s(26), ink)
		nx := lx
		if wd != "" {
			nx += r.width(wf, wd) + r.s(10)
		}
		if today {
			nw := r.width(bold, num)
			r.roundRect(image.Rect(nx-r.s(6), hy+r.s(4), nx+nw+r.s(6), hy+r.s(34)), r.s(15), pg.In.Accent)
			r.text(bold, num, nx, hy+r.s(28), pg.In.Ground)
		} else {
			r.text(nf, num, nx, hy+r.s(26), pg.In.Hot)
		}
		if d, ok := dayForecast(v.forecast, day); ok {
			t := weekTemp(d, wmode.low)
			w2 := r.width(r.micro, t)
			if wmode.icon {
				w2 += r.s(24)
			}
			lx := mid - w2/2
			if wmode.icon {
				name, col := weatherGlyph(d.Condition)
				r.mdiAt(name, lx+r.s(9), hy+r.s(46), 20, c.tone(col))
				lx += r.s(24)
			}
			r.text(r.micro, t, lx, hy+r.s(52), pg.In.Dim)
		}
		r.calHitAdd(calHit{r: image.Rect(cx0, hy-r.s(4), cx0+colW, hy+hdrH), kind: calDay, day: day})
	}

	if f, t, ok := r.pageWord([]font.Face{r.micro, r.textFace(false, 13)}, []string{tr("all_day")}, gx-r.s(6)-board.Min.X); ok {
		r.text(f, t, board.Min.X, allTop+r.s(19), pg.In.Dim)
	}
	half := lerp(pg.In.Ground, pg.In.Faint, 0.4)
	line := max(r.s(1), 1)
	for h := startH; h <= endH; h++ {
		y := ytime(float64(h))
		r.fillRect(image.Rect(gx, y, right, y+line), pg.In.Faint)
		if h < endH {
			yh := ytime(float64(h) + 0.5)
			r.fillRect(image.Rect(gx, yh, right, yh+line), half)
		}
		// Every hour's name where an hour is taller than a line of them, else every other hour's.
		if hourH >= float64(r.s(22)*max(r.textSize, 125)/125) || (h-startH)%2 == 0 {
			lab := hourLabel(h)
			r.text(r.micro, lab, gx-r.s(8)-r.width(r.micro, lab), y+r.s(6), pg.In.Dim)
		}
	}
	for i := range 8 {
		xx := min(gx+i*colW, right-line)
		r.fillRect(image.Rect(xx, hy+hdrH, xx+line, bottom), pg.In.Faint)
	}

	// The all-day strip: a bar for each event, across its days.
	hiddenLanes := 0
	for _, sp := range spans {
		if sp.lane >= strip {
			hiddenLanes++
			continue
		}
		col := c.col(sp.ev.Calendar)
		y := allTop + sp.lane*allH
		b := image.Rect(gx+sp.from*colW+r.s(4), y, gx+(sp.to+1)*colW-r.s(4), y+allH-r.s(2))
		r.roundRect(b, r.s(6), c.boxFill(col))
		r.roundRect(image.Rect(b.Min.X+r.s(4), b.Min.Y+r.s(5), b.Min.X+r.s(8), b.Max.Y-r.s(5)), r.s(2), col)
		tx := b.Min.X + r.s(13)
		if icon := keywordIcon(sp.ev.Summary); icon != "" && l.icons && b.Dx() > r.s(90) {
			r.mdiAt(icon, tx+r.s(7), (b.Min.Y+b.Max.Y)/2, 15, pg.In.Hot)
			tx += r.s(18)
		}
		label := sp.ev.Summary
		if sp.after {
			label += "  →"
		}
		r.text(r.micro, r.pageFit(r.micro, label, b.Max.X-tx-r.s(6)), tx, b.Max.Y-r.s(7), pg.In.Hot)
		r.calHitAdd(calHit{r: b, kind: calEvent, ev: sp.ev})
	}
	if hiddenLanes > 0 {
		r.text(r.micro, "+"+strconv.Itoa(hiddenLanes), board.Min.X, allTop+r.s(19)+allH, pg.In.Warm)
	}

	for i := range 7 {
		day := first.AddDate(0, 0, i)
		cx0 := gx + i*colW
		var earlier, later []hass.Event
		least := float64(r.minBlock()+r.s(3)) / hourH
		for _, p := range layoutDay(v.events, day, least) {
			s0, s1 := p.s0, p.s1
			switch {
			case s1 <= float64(startH):
				earlier = append(earlier, p.ev)
				continue
			case s0 >= float64(endH):
				later = append(later, p.ev)
				continue
			}
			inner := colW - r.s(8)
			w := inner / p.cols
			b := image.Rect(cx0+r.s(4)+p.col*w, max(ytime(s0)+r.s(1), hoursTop), cx0+r.s(4)+(p.col+1)*w, min(ytime(s1)-r.s(2), hoursBottom))
			if p.cols > 1 && p.col < p.cols-1 {
				b.Max.X -= r.s(2)
			}
			// Where the board's edge cuts the box (it began above the hours), its words stand where they
			// would, and only a whole line is drawn.
			nt := ytime(s0) + r.s(1)
			cut := nt < hoursTop
			b = minBlockRect(b, r.minBlock(), hoursTop, hoursBottom)
			if !cut {
				nt = b.Min.Y
			}
			c.timeBlock(p.ev, b, nt, true)
		}
		c.weekMarker(earlier, day, image.Rect(cx0+r.s(4), top+r.s(1), cx0+colW-r.s(4), top+r.s(1)+r.minBlock()), "▲")
		c.weekMarker(later, day, image.Rect(cx0+r.s(4), bottom-r.s(1)-r.minBlock(), cx0+colW-r.s(4), bottom-r.s(1)), "▼")
	}

	// The now line: faint across the week, strong across today.
	if ti := daysBetween(first, v.now); ti >= 0 && ti < 7 {
		if nh := hoursOf(v.now); nh >= float64(startH) && nh <= float64(endH) {
			ny := ytime(nh)
			r.fxLine(float64(gx), float64(ny), float64(right), float64(ny), r.sf(1), c.fade(pg.In.Accent, 0.6), 1)
			r.fxLine(float64(gx+ti*colW), float64(ny), float64(gx+(ti+1)*colW), float64(ny), r.sf(5)/2, pg.In.Accent, 1)
			r.aaDisc(float64(gx+ti*colW+r.s(2)), float64(ny), r.sf(6), pg.In.Accent)
		}
	}
	c.reading(image.Rect(gx, top, right, bottom))
}

// day is the Day on its hours: the wide column, and on the board the all-day events in a strip with the
// day's weather at its end, and under it the hours with a box for each event, those at the same time side by
// side. Today has the now line and its hours gone by shaded. A swipe up or down moves the hours (calTimeline,
// as the old day left it), and the "Later" pill is there for what is below them.
func (c *pageCal) day() {
	r, v, pg := c.r, c.v, c.pg
	lang := screenLang()
	// The tabs are in the Day as in the Week and the Month, in the same places; the title is the short date
	// (and shorter ones after it) where the long one has no room beside them.
	keys := []pageCalKey{{label: tr("day"), kind: calViewDay, tab: true, chosen: true}}
	if c.l.week {
		keys = append(keys, pageCalKey{label: tr("week"), kind: calViewWeek, tab: true})
	}
	keys = append(keys, pageCalKey{label: tr("month"), kind: calMonthView, tab: true},
		pageCalKey{icon: "chevron-left", kind: calPrev}, pageCalKey{icon: "chevron-right", kind: calNext},
		pageCalKey{label: tr("done"), kind: calBack})
	c.head(dayTitles(v.day, lang), keys)
	c.column(true)

	today := sameDay(v.day, v.now)
	board := pg.F.Inner
	gx := board.Min.X + r.hoursColumn(r.s(66), r.s(8))
	right := board.Max.X - r.s(16)
	evs := eventsOn(v.events, v.day)

	// The all-day strip, with the day's weather at its right end.
	sy0, sy1 := board.Min.Y, board.Min.Y+r.s(34)
	if f, t, ok := r.pageWord([]font.Face{r.micro, r.textFace(false, 13)}, []string{tr("all_day")}, gx-board.Min.X-r.s(8)); ok {
		r.text(f, t, board.Min.X, sy0+r.s(23), pg.In.Dim)
	}
	wx := c.dayWeather(v.forecast, v.day, right, sy0+r.s(25), r.tiny, 28, true)
	ax := gx + r.s(6)
	var allDay []hass.Event
	for _, e := range evs {
		if e.AllDay {
			allDay = append(allDay, e)
		}
	}
	if len(allDay) == 0 {
		r.text(r.micro, "—", ax, sy0+r.s(23), c.fade(pg.In.Dim, 0.4))
	}
	for i, e := range allDay {
		col := c.col(e.Calendar)
		label := e.Summary
		w := r.width(r.tiny, label) + r.s(28)
		room := wx - r.s(16) - ax
		if i < len(allDay)-1 {
			room -= r.s(60) // room left for the "+N" of those after it
		}
		if w > room {
			if room < r.s(90) {
				more := "+" + strconv.Itoa(len(allDay)-i)
				r.text(r.tiny, more, ax, sy1-r.s(9), pg.In.Warm)
				r.calHitAdd(calHit{r: image.Rect(ax, sy0, ax+r.width(r.tiny, more), sy1), kind: calEvent, ev: e})
				break
			}
			w, label = room, r.pageFit(r.tiny, label, room-r.s(28))
		}
		b := image.Rect(ax, sy0, ax+w, sy1)
		r.roundRect(b, r.s(8), c.boxFill(col))
		r.roundRect(image.Rect(b.Min.X, b.Min.Y+r.s(5), b.Min.X+r.s(5), b.Max.Y-r.s(5)), r.s(2), col)
		r.text(r.tiny, label, b.Min.X+r.s(16), b.Max.Y-r.s(9), pg.In.Hot)
		r.calHitAdd(calHit{r: b, kind: calEvent, ev: e})
		ax += w + r.s(8)
	}

	top, bottom := sy1+r.s(12), board.Max.Y
	hourH := r.dayHourHeight()
	start, tl := timelineFor(autoStart(evs, v.day, v.now), float64(bottom-top)/float64(hourH), v.scroll)
	end := start + float64(bottom-top)/float64(hourH)
	r.calMu.Lock()
	r.calTimeline = tl
	r.calMu.Unlock()
	ytime := func(h float64) int { return top + int(math.Round((h-start)*float64(hourH))) }

	nowH := hoursOf(v.now)
	nowY := ytime(nowH)
	if today && nowY > top {
		r.fillRect(image.Rect(gx, top, right, min(nowY, bottom)), c.wash(5))
	}
	half := lerp(pg.In.Ground, pg.In.Faint, 0.45)
	for h := int(math.Ceil(start)); float64(h) <= end && h <= 24; h++ {
		y := ytime(float64(h))
		if float64(h)-0.5 >= start {
			yh := ytime(float64(h) - 0.5)
			r.fillRect(image.Rect(gx, yh, right, yh+max(r.s(1), 1)), half)
		}
		r.fillRect(image.Rect(gx, y, right, y+max(r.s(1), 1)), pg.In.Faint)
		// An hour's name gives way to the now line's time when the two would crowd.
		if h < 24 && !(today && abs(nowY-y) < r.grownForText(r.s(22))) {
			lab := hourLabel(h)
			r.text(r.micro, lab, gx-r.s(10)-r.width(r.micro, lab), y+r.s(6), pg.In.Dim)
		}
	}

	var later []placed
	inner := right - r.s(14) - (gx + r.s(6))
	least := float64(r.minBlock()+r.s(3)) / float64(hourH)
	for _, p := range layoutDay(evs, v.day, least) {
		s0, s1 := p.s0, p.s1
		if s0 >= end {
			later = append(later, p)
			continue
		}
		if s1 <= start {
			continue
		}
		colW := inner / p.cols
		b := image.Rect(gx+r.s(6)+p.col*colW, max(ytime(s0)+r.s(1), top), gx+r.s(6)+(p.col+1)*colW, min(ytime(s1)-r.s(2), bottom))
		if p.cols > 1 && p.col < p.cols-1 {
			b.Max.X -= r.s(4)
		}
		// A box the top of the hours cuts keeps its fill; its words stand where they would and only a whole
		// line is drawn.
		nt := ytime(s0) + r.s(1)
		cut := nt < top
		b = minBlockRect(b, r.minBlock(), top, bottom)
		if !cut {
			nt = b.Min.Y
		}
		c.timeBlock(p.ev, b, nt, false)
	}

	if today && nowH >= start && nowH <= end {
		r.fxLine(float64(gx), float64(nowY), float64(right), float64(nowY), r.sf(5)/2, pg.In.Accent, 1)
		r.aaDisc(float64(gx), float64(nowY), r.sf(6), pg.In.Accent)
		lab := nowLabel(v.now)
		r.text(r.micro, lab, gx-r.s(12)-r.width(r.micro, lab), nowY+r.s(6), pg.In.Accent)
	}
	c.scrollBar(top, bottom, start/24, (end-start)/24)
	if len(later) > 0 {
		e := later[0].ev
		t := r.pageFit(r.micro, "▼  "+tr("ui_cal_later")+" "+e.Summary+" · "+clockText(e.Start), right-gx-r.s(60))
		w := r.width(r.micro, t) + r.s(28)
		b := image.Rect(right-r.s(14)-w, bottom-r.s(36), right-r.s(14), bottom-r.s(6))
		c.pill(b, t)
		r.calHitAdd(calHit{r: b.Inset(-r.s(6)), kind: calLater, ev: e})
	}
	c.reading(image.Rect(gx, top, right, bottom))
}

// scrollBar is the thin bar at the right edge of the board, from top to bottom, its thumb at from for a
// part long, both as parts of the whole.
func (c *pageCal) scrollBar(top, bottom int, from, long float64) {
	r := c.r
	x := c.pg.F.Inner.Max.X - r.s(6)
	r.roundRect(image.Rect(x, top, x+r.s(4), bottom), r.s(2), c.wash(14))
	y0 := top + int(float64(bottom-top)*from)
	y1 := top + int(float64(bottom-top)*min(from+long, 1))
	if y1-y0 < r.s(12) {
		y1 = min(y0+r.s(12), bottom)
	}
	r.roundRect(image.Rect(x, y0, x+r.s(4), y1), r.s(2), c.pg.In.Dim)
}
