//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The ways a finger goes on the calendar of the layout "command": every one of the current operating paths,
// in every view, through calendarGesture as the screen has it, on the page as drawn.

// calWays is a screen on the calendar: the display's state, and the page drawn from it.
type calWays struct {
	t    *testing.T
	d    *Display
	base calendarView
}

// newCalWays opens the calendar on the view base, with the calendars of the fixtures chosen.
func newCalWays(t *testing.T, base calendarView) *calWays {
	t.Helper()
	pageCalSetup(t, "de", 0, true)
	if err := config.Set().Calendar().Sources(base.order); err != nil {
		t.Fatal(err)
	}
	d := &Display{r: newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))), poke: make(chan struct{}, 1),
		view: voice.State{Phase: "idle"}}
	d.calUntil = time.Now().Add(time.Minute)
	d.calMonth, d.calDay, d.calWeek, d.calAgenda, d.calDetail = base.month, base.day, base.week, base.agenda, base.detail
	w := &calWays{t: t, d: d, base: base}
	w.draw()
	return w
}

// draw is the page for the display's state.
func (w *calWays) draw() {
	w.d.mu.Lock()
	v := w.base
	v.month, v.day, v.week, v.agenda, v.detail, v.scroll, v.chipsOpen = w.d.calMonth, w.d.calDay, w.d.calWeek, w.d.calAgenda, w.d.calDetail, w.d.calScroll, w.d.calChips
	v.hidden = hiddenHere(config.Get().Calendar)
	w.d.mu.Unlock()
	w.d.r.draw(scene{now: v.now, phase: "idle", showCalendar: true, cal: v})
}

// find is the first tap area of kind that suits, or none.
func (w *calWays) find(kind calHitKind, suits func(calHit) bool) (calHit, bool) {
	for _, h := range calHitList(w.d.r) {
		if h.kind == kind && (suits == nil || suits(h)) {
			return h, true
		}
	}
	return calHit{}, false
}

// tap puts a finger on the first area of kind that suits (its middle, or its top left corner for a day's
// cell, clear of the lines in it), then draws the page again.
func (w *calWays) tap(kind calHitKind, suits func(calHit) bool) calHit {
	w.t.Helper()
	h, ok := w.find(kind, suits)
	if !ok {
		w.t.Fatalf("nothing of kind %d drawn (the areas: %v)", kind, calKinds(calHitList(w.d.r)))
	}
	p := image.Pt((h.r.Min.X+h.r.Max.X)/2, (h.r.Min.Y+h.r.Max.Y)/2)
	if kind == calDay {
		p = image.Pt(h.r.Min.X+3, h.r.Min.Y+3)
	}
	w.at(p)
	return h
}

// outside is a tap off the window: on the head's corner. (The first area of kind calOutside is a strip whose
// middle may be under the window.)
func (w *calWays) outside() {
	w.t.Helper()
	a := calAreasOf("month", 0)
	w.at(image.Pt(a.Head.Min.X+4, a.Head.Min.Y+4))
}

// at is a tap at p, then the page drawn again.
func (w *calWays) at(p image.Point) {
	w.d.calendarGesture(touch.Gesture{Kind: touch.Tap, X: p.X, Y: p.Y})
	w.draw()
}

// swipe is a swipe, then the page drawn again.
func (w *calWays) swipe(k touch.Kind) {
	w.d.calendarGesture(touch.Gesture{Kind: k, X: 640, Y: 400})
	w.draw()
}

// calKinds names the kinds of tap areas there are, for a message.
func calKinds(hits []calHit) []int {
	var out []int
	for _, h := range hits {
		if !slices.Contains(out, int(h.kind)) {
			out = append(out, int(h.kind))
		}
	}
	slices.Sort(out)
	return out
}

func (w *calWays) state() (month, day time.Time, week, agenda bool, detail *hass.Event, scroll int) {
	w.d.mu.Lock()
	defer w.d.mu.Unlock()
	return w.d.calMonth, w.d.calDay, w.d.calWeek, w.d.calAgenda, w.d.calDetail, w.d.calScroll
}

// ymd is a date as "2026-12-14", for a message and a comparison.
func ymd(t time.Time) string { return t.Format("2006-01-02") }

// tabDay is the day a tab opens on from the days from..to (to not included): today where they hold it, else
// the first of them. The tabs go by the real clock, so a fixed date here would hold on some days only.
func tabDay(from, to time.Time) time.Time {
	if now := time.Now(); !now.Before(from) && now.Before(to) {
		return now
	}
	return from
}

// The month: the arrows, Today, the swipes, the tabs, a day, an event and its window, the chips, Done.
func TestPageCalendarWaysMonth(t *testing.T) {
	w := newCalWays(t, calViews()["month"])
	month := func() string { m, _, _, _, _, _ := w.state(); return m.Format("2006-01") }

	w.tap(calNext, nil)
	if got := month(); got != "2027-01" {
		t.Fatalf("› went to %s", got)
	}
	w.tap(calToday, nil)
	if got, want := month(), firstOfMonth(time.Now()).Format("2006-01"); got != want {
		t.Fatalf("Today went to %s, want this month %s", got, want)
	}
	w.d.calMonth = vcAt(2026, time.December, 1, 0, 0)
	w.draw()
	w.tap(calPrev, nil)
	if got := month(); got != "2026-11" {
		t.Fatalf("‹ went to %s", got)
	}
	w.swipe(touch.SwipeLeft)
	w.swipe(touch.SwipeLeft)
	if got := month(); got != "2027-01" {
		t.Fatalf("two swipes left went to %s", got)
	}
	w.swipe(touch.SwipeRight)
	if got := month(); got != "2026-12" {
		t.Fatalf("a swipe right went to %s", got)
	}
	// Up and down are not the month's.
	w.swipe(touch.SwipeUp)
	w.swipe(touch.SwipeDown)
	if got := month(); got != "2026-12" {
		t.Fatalf("up and down moved the month to %s", got)
	}

	// A day: its hours; Done there goes back to the month.
	h := w.tap(calDay, func(h calHit) bool { return h.day.Day() == 9 && h.day.Month() == time.December })
	if _, day, _, _, _, _ := w.state(); ymd(day) != ymd(h.day) || ymd(day) != "2026-12-09" {
		t.Fatalf("a tap on the 9th opened %v", day)
	}
	w.tap(calBack, nil)
	if _, day, _, _, _, _ := w.state(); !day.IsZero() {
		t.Fatalf("Done in the day left %v open", day)
	}

	// The tabs: Week, then Month, then Day, then Month.
	w.tap(calViewWeek, nil)
	want := weekStart(tabDay(vcAt(2026, time.December, 1, 0, 0), vcAt(2027, time.January, 1, 0, 0)))
	if _, day, wk, _, _, _ := w.state(); !wk || ymd(day) != ymd(want) {
		t.Fatalf("the Week tab: week %v from %v, want %s", wk, day, ymd(want))
	}
	w.tap(calMonthView, nil)
	if _, day, wk, _, _, _ := w.state(); wk || !day.IsZero() {
		t.Fatalf("the Month tab from the week: week %v day %v", wk, day)
	}
	w.tap(calViewDay, nil)
	if _, day, wk, _, _, _ := w.state(); wk || ymd(day) == "0001-01-01" {
		t.Fatalf("the Day tab: week %v day %v", wk, day)
	}
	w.d.calDay, w.d.calScroll = time.Time{}, 0
	w.d.calMonth = vcAt(2026, time.December, 1, 0, 0) // the tabs went by the real clock
	w.draw()

	// An event opens its window; Close, a tap outside it close it; a tap on it does not.
	w.tap(calEvent, nil)
	if _, _, _, _, ev, _ := w.state(); ev == nil {
		t.Fatal("an event's name did not open its window")
	}
	w.tap(calInside, nil)
	if _, _, _, _, ev, _ := w.state(); ev == nil {
		t.Fatal("a tap on the window closed it")
	}
	w.swipe(touch.SwipeLeft)
	if got := month(); got != "2026-12" {
		t.Fatalf("a swipe with the window open moved the month to %s", got)
	}
	w.tap(calClose, nil)
	if _, _, _, _, ev, _ := w.state(); ev != nil {
		t.Fatal("Close left the window open")
	}
	w.tap(calEvent, nil)
	w.outside()
	if _, _, _, _, ev, _ := w.state(); ev != nil {
		t.Fatal("a tap outside left the window open")
	}

	// A calendar's chip hides its events here, and shows them again.
	chip := func(h calHit) bool { return h.cal == calClub }
	w.tap(calChip, chip)
	if got := hiddenHere(config.Get().Calendar); !slices.Equal(got, []string{calClub}) {
		t.Fatalf("a chip hid %v", got)
	}
	for _, h := range calHitList(w.d.r) {
		if h.kind == calEvent && h.ev.Calendar == calClub {
			t.Fatal("an event of the hidden calendar is still on the page")
		}
	}
	w.tap(calChip, chip)
	if got := hiddenHere(config.Get().Calendar); len(got) != 0 {
		t.Fatalf("a second tap left %v hidden", got)
	}

	// Done puts the calendar away.
	w.tap(calDone, nil)
	if w.d.calendarUp() {
		t.Fatal("Done left the calendar up")
	}
}

// With more calendars than the row has room for, a "+N" opens the list of every calendar: each can be
// turned off there, and Done or a tap outside puts the list away.
func TestPageCalendarWaysTheListOfCalendars(t *testing.T) {
	v := calViewOf(time.December, vcAt(2026, time.December, 14, 14, 7), decemberEvents())
	for i := range 9 {
		v.order = append(v.order, fmt.Sprintf("calendar.more%d", i))
	}
	w := newCalWays(t, v)
	w.tap(calChipsMore, nil)
	if !w.d.calChips {
		t.Fatal("the +N did not open the list")
	}
	// The list's chips are the page's: all of them, so a hidden calendar is never out of reach.
	n := 0
	for _, h := range calHitList(w.d.r) {
		if h.kind == calChip {
			n++
		}
	}
	if n != len(v.order) {
		t.Errorf("the list has %d chips for %d calendars", n, len(v.order))
	}
	w.tap(calChip, func(h calHit) bool { return h.cal == "calendar.more8" })
	if got := hiddenHere(config.Get().Calendar); !slices.Equal(got, []string{"calendar.more8"}) {
		t.Errorf("a chip in the list hid %v", got)
	}
	w.tap(calChipsDone, func(h calHit) bool { return h.cal != pageOutside })
	if w.d.calChips {
		t.Fatal("Done left the list open")
	}
	w.tap(calChipsMore, nil)
	// Anywhere outside the list, but not on the ring.
	a := calAreasOf("month", 0)
	w.at(image.Pt(a.Head.Min.X+4, a.Head.Max.Y-2))
	if w.d.calChips {
		t.Fatal("a tap outside left the list open")
	}
}

// The week: the arrows and swipes go by a week, Day and Month switch, a day's head opens that day (and Done
// there goes back to the week), an event opens its window, Done puts it away.
func TestPageCalendarWaysWeek(t *testing.T) {
	w := newCalWays(t, calViews()["week"])
	start := func() string { _, d, _, _, _, _ := w.state(); return ymd(d) }
	if start() != "2026-12-14" {
		t.Fatal(start())
	}
	w.tap(calNext, nil)
	if got := start(); got != "2026-12-21" {
		t.Fatalf("› went to %s", got)
	}
	w.tap(calPrev, nil)
	w.tap(calPrev, nil)
	if got := start(); got != "2026-12-07" {
		t.Fatalf("‹ went to %s", got)
	}
	w.swipe(touch.SwipeLeft)
	w.swipe(touch.SwipeLeft)
	if got := start(); got != "2026-12-21" {
		t.Fatalf("two swipes left went to %s", got)
	}
	w.swipe(touch.SwipeRight)
	if got := start(); got != "2026-12-14" {
		t.Fatalf("a swipe right went to %s", got)
	}

	// A day's head opens the day; Done there goes back to the week.
	h := w.tap(calDay, func(h calHit) bool { return h.day.Day() == 17 })
	if _, day, wk, _, _, _ := w.state(); wk || ymd(day) != ymd(h.day) {
		t.Fatalf("the 17th's head: week %v day %v", wk, day)
	}
	w.tap(calBack, nil)
	if _, day, wk, _, _, _ := w.state(); !wk || ymd(day) != "2026-12-14" {
		t.Fatalf("Done in a day from the week: week %v from %v", wk, day)
	}

	// Day, then back to the week by Month, and Month.
	w.tap(calViewDay, nil)
	want := tabDay(vcAt(2026, time.December, 14, 0, 0), vcAt(2026, time.December, 21, 0, 0))
	if _, day, wk, _, _, _ := w.state(); wk || ymd(day) != ymd(want) {
		t.Fatalf("the Day tab from the week: week %v day %v, want %s", wk, day, ymd(want))
	}
	w.d.calDay, w.d.calWeek = vcAt(2026, time.December, 14, 0, 0), true
	w.draw()
	w.tap(calMonthView, nil)
	if _, day, wk, _, _, _ := w.state(); wk || !day.IsZero() {
		t.Fatalf("the Month tab: week %v day %v", wk, day)
	}
	w.d.calDay, w.d.calWeek = vcAt(2026, time.December, 14, 0, 0), true
	w.draw()

	w.tap(calEvent, nil)
	if _, _, _, _, ev, _ := w.state(); ev == nil {
		t.Fatal("an event did not open its window")
	}
	w.tap(calClose, nil)
	w.tap(calDone, nil)
	if w.d.calendarUp() {
		t.Fatal("Done left the calendar up")
	}
}

// The day, on its hours: the arrows and swipes go by a day, up and down scroll the hours, "Later" scrolls to
// the event after them, an event opens its window, Done goes back to the month (the week it was opened from
// is the week's).
func TestPageCalendarWaysDay(t *testing.T) {
	v := calViews()["day"]
	// A morning and an evening, so that the hours cannot show both.
	v.now = vcAt(2026, time.December, 14, 8, 30)
	v.events = append(slices.Clone(v.events), calTimed(calHome, "Frühschicht", time.December, 14, 6, 0, 60), calTimed(vcWork, "Nachtwache", time.December, 14, 23, 0, 30))
	w := newCalWays(t, v)
	day := func() string { _, d, _, _, _, _ := w.state(); return ymd(d) }
	w.tap(calNext, nil)
	if day() != "2026-12-15" {
		t.Fatalf("› went to %s", day())
	}
	w.tap(calPrev, nil)
	w.tap(calPrev, nil)
	if day() != "2026-12-13" {
		t.Fatalf("‹ went to %s", day())
	}
	w.swipe(touch.SwipeLeft)
	w.swipe(touch.SwipeLeft)
	if day() != "2026-12-15" {
		t.Fatalf("two swipes left went to %s", day())
	}
	w.swipe(touch.SwipeRight)
	w.swipe(touch.SwipeRight)
	w.swipe(touch.SwipeRight)
	w.swipe(touch.SwipeLeft)
	w.swipe(touch.SwipeLeft)
	if day() != "2026-12-14" {
		t.Fatalf("the swipes went to %s", day())
	}

	// The hours: the page says how far they go, and up and down go there.
	w.d.r.calMu.Lock()
	tl := w.d.r.calTimeline
	w.d.r.calMu.Unlock()
	if tl.high <= tl.low {
		t.Fatalf("the hours cannot scroll: %d..%d", tl.low, tl.high)
	}
	_, _, _, _, _, before := w.state()
	w.swipe(touch.SwipeUp)
	if _, _, _, _, _, after := w.state(); after <= before || after > tl.high {
		t.Fatalf("a swipe up: scroll %d -> %d of %d..%d", before, after, tl.low, tl.high)
	}
	w.swipe(touch.SwipeDown)
	if _, _, _, _, _, back := w.state(); back >= tl.high && tl.high > before {
		t.Fatalf("a swipe down left the scroll at %d", back)
	}

	// "Later": the evening's event is off the hours, and the pill scrolls to it.
	w.d.calScroll = tl.low
	w.d.calPagedAt = time.Time{}
	w.draw()
	pill, ok := w.find(calLater, nil)
	if !ok {
		t.Fatalf("no Later pill with an event at 23:00 off the hours; the areas %v", calKinds(calHitList(w.d.r)))
	}
	w.tap(calLater, nil)
	if _, _, _, _, _, after := w.state(); after != tl.laterScroll(pill.ev) || after <= tl.low {
		t.Fatalf("Later: scroll %d, want %d", after, tl.laterScroll(pill.ev))
	}

	w.tap(calEvent, nil)
	if _, _, _, _, ev, _ := w.state(); ev == nil {
		t.Fatal("an event did not open its window")
	}
	w.outside()

	// Done: the month the day was opened from.
	w.tap(calBack, nil)
	if _, d, _, _, _, _ := w.state(); !d.IsZero() {
		t.Fatalf("Done left the day %v open", d)
	}
}

// The agenda: Month and Done, a day's heading opens the day and Done there goes back to where the agenda was,
// an event opens its window, up and down page the list.
func TestPageCalendarWaysAgenda(t *testing.T) {
	v := calViews()["agenda"]
	for i := range 40 { // a long list: more than a page
		v.events = append(slices.Clone(v.events), calTimed(calHome, fmt.Sprintf("Termin %d", i), time.December, 14+i/2, 9+i%2*3, 0, 60))
	}
	w := newCalWays(t, v)
	w.d.r.calMu.Lock()
	top, step := w.d.r.calAgendaMax, w.d.r.calAgendaStep
	w.d.r.calMu.Unlock()
	if top <= 0 || step <= 0 {
		t.Fatalf("the agenda cannot be paged: last %d, step %d", top, step)
	}
	w.swipe(touch.SwipeUp)
	_, _, _, _, _, s1 := w.state()
	if s1 != min(step, top) {
		t.Fatalf("a swipe up: scroll %d, want %d", s1, min(step, top))
	}
	w.d.calPagedAt = time.Time{}
	w.swipe(touch.SwipeDown)
	if _, _, _, _, _, s := w.state(); s != 0 {
		t.Fatalf("a swipe down: scroll %d", s)
	}
	w.swipe(touch.SwipeLeft) // sideways is not the agenda's
	if m, _, _, ag, _, _ := w.state(); !ag || ymd(m) != "2026-12-01" {
		t.Fatalf("a swipe left in the agenda: agenda %v month %v", ag, m)
	}

	// A day's heading, and back to where the list was.
	w.d.calScroll = 1
	w.draw()
	h := w.tap(calDay, nil)
	if _, d, _, _, _, _ := w.state(); ymd(d) != ymd(h.day) {
		t.Fatalf("a heading opened %v, not %v", d, h.day)
	}
	w.tap(calBack, nil)
	if _, d, _, ag, _, s := w.state(); !d.IsZero() || !ag || s != 1 {
		t.Fatalf("Done in the day: day %v agenda %v scroll %d, want the list at 1", d, ag, s)
	}

	w.tap(calEvent, nil)
	if _, _, _, _, ev, _ := w.state(); ev == nil {
		t.Fatal("an event did not open its window")
	}
	w.tap(calClose, nil)
	w.tap(calMonthView, nil)
	if _, _, _, ag, _, _ := w.state(); ag {
		t.Fatal("Month left the agenda open")
	}
	w.d.calAgenda = true
	w.draw()
	w.tap(calDone, nil)
	if w.d.calendarUp() {
		t.Fatal("Done left the calendar up")
	}
}

// The window over an event, in every view: Close and a tap outside close it, a tap on it does not, and the page
// under it is not tappable (an event or a day under the window is not reached).
func TestPageCalendarWaysDetailInEveryView(t *testing.T) {
	for _, name := range []string{"month", "week", "day", "agenda"} {
		w := newCalWays(t, calViews()[name])
		w.tap(calEvent, nil)
		if _, _, _, _, ev, _ := w.state(); ev == nil {
			t.Fatalf("%s: an event did not open its window", name)
		}
		for _, h := range calHitList(w.d.r) {
			switch h.kind {
			case calClose, calOutside, calInside:
			default:
				t.Errorf("%s: the page under the window has a tap area of kind %d", name, h.kind)
			}
		}
		w.tap(calInside, nil)
		if _, _, _, _, ev, _ := w.state(); ev == nil {
			t.Fatalf("%s: a tap on the window closed it", name)
		}
		w.tap(calClose, nil)
		if _, _, _, _, ev, _ := w.state(); ev != nil {
			t.Fatalf("%s: Close left it open", name)
		}
		w.tap(calEvent, nil)
		w.outside()
		if _, _, _, _, ev, _ := w.state(); ev != nil {
			t.Fatalf("%s: a tap outside left it open", name)
		}
	}
}

// The check is not blind: with the page's tap areas taken away the same taps change nothing.
func TestPageCalendarWaysNeedTheirTapAreas(t *testing.T) {
	w := newCalWays(t, calViews()["month"])
	a, _ := w.find(calNext, nil)
	p := image.Pt(a.r.Min.X+a.r.Dx()/2, a.r.Min.Y+a.r.Dy()/2)
	w.d.r.calMu.Lock()
	w.d.r.calHits = nil
	w.d.r.calMu.Unlock()
	w.d.calendarGesture(touch.Gesture{Kind: touch.Tap, X: p.X, Y: p.Y})
	if m, _, _, _, _, _ := w.state(); ymd(m) != "2026-12-01" {
		t.Fatalf("a tap on nothing moved the month to %v", m)
	}
	w.draw()
	w.at(p)
	if m, _, _, _, _, _ := w.state(); ymd(m) != "2027-01-01" {
		t.Fatalf("a tap on the arrow did not move the month: %v", m)
	}
}
