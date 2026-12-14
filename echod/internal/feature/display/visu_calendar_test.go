//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// The calendar of the layout "command" (visu_calendar*.go): where it draws, where a finger is its own, what
// each cell of the month shows. The ways a finger goes are in visu_calendar_ways_test.go.

// calViewNames are the views the page's tests go through, in the order of the design.
var calViewNames = []string{"month", "week", "day", "agenda", "detail"}

// calBare draws the page for v with nothing else on the canvas (no ring, no header): the ground, then the
// calendar, so what is in the ring's field is the page's.
func calBare(v calendarView) (*image.RGBA, *renderer) {
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	fillCanvas(img, walnut)
	r.calendarPage(scene{now: v.now, phase: "idle", showCalendar: true, cal: v})
	return img, r
}

// calAreasOf are the areas of the frame the view is drawn in: the narrow column for the month and the week.
func calAreasOf(name string, pct int) visuAreas {
	col := visuWide
	if name == "month" || name == "week" || name == "detail" {
		col = visuNarrow
	}
	return visuFrame(show8Wide, show8High, col, false, pct)
}

// calFaults say what is wrong with a frame drawn bare: ink outside the areas, ink in the ring's field, a tap
// area in the ring's field, a tap area off every area (the head, the column and the board; the areas round
// an open window are of its kinds). Empty is right.
func calFaults(img *image.RGBA, hits []calHit, a visuAreas, ground color.RGBA, window bool) []string {
	var out []string
	if s := stray(img, ground, a.Head, a.Column, a.Scale, a.Board); s > 0 {
		out = append(out, fmt.Sprintf("%d pixels outside the areas", s))
	}
	if p, ok := onlyColor(img, a.Ring, ground); !ok {
		out = append(out, fmt.Sprintf("the ring's field has ink at %v", p))
	}
	for _, h := range hits {
		if h.r.Overlaps(a.Ring) {
			out = append(out, fmt.Sprintf("tap area %d %v is in the ring's field", h.kind, h.r))
		}
		outsideKind := h.kind == calOutside || h.kind == calChipsDone && h.cal == visuOutside
		if !outsideKind && !h.r.In(a.Head) && !h.r.In(a.Column) && !h.r.In(a.Board) {
			out = append(out, fmt.Sprintf("tap area %d %v is in no area", h.kind, h.r))
		}
		if window && h.kind != calOutside && h.kind != calInside && h.kind != calClose && h.kind != calChipsDone && h.kind != calChip {
			out = append(out, fmt.Sprintf("tap area %d %v of the page under a window", h.kind, h.r))
		}
	}
	return out
}

// Every view, at 100% and 150% text, by day and by night, in German and in Dutch (the long words), draws in
// its areas and nowhere else: nothing between them, nothing in the ring's field; no tap area in the ring's
// field or off the areas.
func TestVisuCalendarStaysInItsAreas(t *testing.T) {
	for _, lang := range []string{"de", "nl"} {
		for _, pct := range []int{0, 125, 150} {
			for _, night := range []bool{false, true} {
				visuCalSetup(t, lang, pct, true)
				if night {
					visuCalNight(t, calViews()["month"].now)
				}
				ground := walnut
				if night {
					ground = visuInks(true).Ground
				}
				for _, name := range calViewNames {
					img, r := calBare(calViews()[name])
					a := calAreasOf(name, pct)
					for _, f := range calFaults(img, calHitList(r), a, ground, name == "detail") {
						t.Errorf("%s %d%% night %v %s: %s", lang, pct, night, name, f)
					}
				}
			}
		}
	}
}

// The same for the month of six weeks with the filter row, and the list of calendars, at the sizes.
func TestVisuCalendarSixWeeksAndTheListStayInTheirAreas(t *testing.T) {
	for _, pct := range []int{0, 150} {
		visuCalSetup(t, "de", pct, true)
		aug := calViewOf(time.August, vcAt(2026, time.August, 12, 14, 7), augustEvents())
		list := calViewOf(time.December, vcAt(2026, time.December, 14, 14, 7), decemberEvents())
		list.chipsOpen = true
		many := calViewOf(time.August, vcAt(2026, time.August, 12, 14, 7), augustEvents())
		for i := range 9 {
			many.order = append(many.order, fmt.Sprintf("calendar.more%d", i))
		}
		for name, v := range map[string]calendarView{"six weeks": aug, "list": list, "many calendars": many} {
			img, r := calBare(v)
			a := calAreasOf("month", pct)
			for _, f := range calFaults(img, calHitList(r), a, walnut, v.chipsOpen) {
				t.Errorf("%d%% %s: %s", pct, name, f)
			}
		}
	}
}

// The check finds what it is for: ink put into the ring's field, ink between the areas, a tap area over the
// ring's field or off every area, and the page under a window left tappable.
func TestVisuCalendarFaultCheckFindsFaults(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	img, r := calBare(calViews()["month"])
	a := calAreasOf("month", 0)
	hits := calHitList(r)
	if f := calFaults(img, hits, a, walnut, false); len(f) != 0 {
		t.Fatalf("the page itself has faults: %v", f)
	}
	faulty := func(mutate func(*image.RGBA, *[]calHit), window bool) []string {
		m := image.NewRGBA(img.Rect)
		copy(m.Pix, img.Pix)
		h := slices.Clone(hits)
		mutate(m, &h)
		return calFaults(m, h, a, walnut, window)
	}
	cases := map[string]struct {
		mutate func(*image.RGBA, *[]calHit)
		window bool
	}{
		"ink in the ring's field": {func(m *image.RGBA, _ *[]calHit) { m.SetRGBA(a.Ring.Min.X+5, a.Ring.Min.Y+5, amber) }, false},
		"ink between the areas":   {func(m *image.RGBA, _ *[]calHit) { m.SetRGBA(a.Scale.Max.X+3, a.Scale.Min.Y+50, amber) }, false},
		"tap area in the ring":    {func(_ *image.RGBA, h *[]calHit) { *h = append(*h, calHit{r: a.Ring.Inset(4), kind: calDay}) }, false},
		"tap area off every area": {func(_ *image.RGBA, h *[]calHit) { *h = append(*h, calHit{r: image.Rect(1, 1, 30, 30), kind: calDay}) }, false},
		"a window's outside spills": {func(_ *image.RGBA, h *[]calHit) {
			*h = append(*h, calHit{r: image.Rect(0, 0, show8Wide, show8High), kind: calOutside})
		}, false},
		"a page under a window": {func(_ *image.RGBA, _ *[]calHit) {}, true},
	}
	for name, c := range cases {
		if len(faulty(c.mutate, c.window)) == 0 {
			t.Errorf("%s: not found", name)
		}
	}
}

// What a tap area covers is what is drawn: each of the month's, the week's, the day's and the agenda's has
// ink in it that is not the panel's (a number, a name, a key), and a key's area is the key (no bigger than
// the key and a little round it).
func TestVisuCalendarTapAreasCoverTheDrawing(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	for _, name := range calViewNames {
		img, r := calBare(calViews()[name])
		for _, h := range calHitList(r) {
			if h.kind == calOutside || h.kind == calInside {
				continue
			}
			inked, box := false, image.Rectangle{}
			for y := h.r.Min.Y; y < h.r.Max.Y; y++ {
				for x := h.r.Min.X; x < h.r.Max.X; x++ {
					if c := img.RGBAAt(x, y); lit(img, image.Rect(x, y, x+1, y+1)) > 0 || c != img.RGBAAt(h.r.Min.X, h.r.Min.Y) {
						inked = true
						box = box.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if !inked {
				t.Errorf("%s: tap area %d at %v has nothing drawn in it", name, h.kind, h.r)
			}
			switch h.kind {
			case calDone, calBack, calClose, calToday, calPrev, calNext, calChipsMore:
				if h.r.Dx() > box.Dx()+60 || h.r.Dy() > box.Dy()+60 {
					t.Errorf("%s: key %d tap area %v is far bigger than what is drawn in it (%v)", name, h.kind, h.r, box)
				}
			}
		}
	}
}

// The month with six weeks and the filter row shows, for every cell with an event, the name of at least one
// of them, at every text size and in the two languages, and with so many calendars that the chips are a
// "+N". The names are the events' own, and each name's tap area is in its cell.
func TestVisuCalendarSixWeeksShowAName(t *testing.T) {
	for _, lang := range []string{"de", "nl"} {
		for _, pct := range []int{0, 125, 150} {
			visuCalSetup(t, lang, pct, true)
			for _, calendars := range []int{3, 12} {
				v := calViewOf(time.August, vcAt(2026, time.August, 12, 14, 7), augustEvents())
				for i := len(v.order); i < calendars; i++ {
					v.order = append(v.order, fmt.Sprintf("calendar.more%d", i))
				}
				_, r := calBare(v)
				if missing := cellsWithoutAName(calHitList(r), v); len(missing) > 0 {
					t.Errorf("%s %d%% %d calendars: %d cells with events show no name: %v", lang, pct, calendars, len(missing), missing)
				}
				// Six weeks: 42 cells in the grid.
				days := 0
				for _, h := range calHitList(r) {
					if h.kind == calDay {
						days++
					}
				}
				if days != 42 {
					t.Errorf("%s %d%% %d calendars: %d days in the grid, want 42 (six weeks)", lang, pct, calendars, days)
				}
			}
		}
	}
}

// cellsWithoutAName are the days of the grid that have an event on them and no event's tap area in their
// cell: no name drawn there.
func cellsWithoutAName(hits []calHit, v calendarView) []string {
	var out []string
	for _, c := range hits {
		if c.kind != calDay {
			continue
		}
		if len(eventsOn(v.events, c.day)) == 0 {
			continue
		}
		named := false
		for _, h := range hits {
			named = named || h.kind == calEvent && h.r.In(c.r) && sameDay(h.ev.Start, h.ev.Start) && len(eventsOn([]hass.Event{h.ev}, c.day)) == 1
		}
		if !named {
			out = append(out, c.day.Format("2 Jan"))
		}
	}
	return out
}

// The check for the names finds a cell with none: the same hits with the names of one day taken out.
func TestVisuCalendarNameCheckFindsAMissingName(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	v := calViewOf(time.August, vcAt(2026, time.August, 12, 14, 7), augustEvents())
	_, r := calBare(v)
	hits := calHitList(r)
	if m := cellsWithoutAName(hits, v); len(m) != 0 {
		t.Fatalf("the page itself has cells with no name: %v", m)
	}
	day := vcAt(2026, time.August, 14, 0, 0)
	cut := slices.DeleteFunc(slices.Clone(hits), func(h calHit) bool { return h.kind == calEvent && sameDay(h.ev.Start, day) })
	if m := cellsWithoutAName(cut, v); len(m) != 1 || m[0] != "14 Aug" {
		t.Errorf("a day without a name: found %v", m)
	}
}

// The window over an event leaves the head, the column and the ring's field as they were, and the board is
// under it; its tap areas are its own and those outside it, and none is in the ring's field.
func TestVisuCalendarDetailIsOverTheBoardOnly(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	views := calViews()
	plain, shut := views["month"], views["detail"]
	shut.detail = nil
	under, ur := calBare(shut)
	over, or := calBare(plain)
	_ = ur
	_ = or
	open, orr := calBare(views["detail"])
	a := calAreasOf("detail", 0)
	for name, b := range map[string]image.Rectangle{"head": a.Head, "column": a.Column, "scale": a.Scale, "ring": a.Ring} {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if under.RGBAAt(x, y) != open.RGBAAt(x, y) {
					t.Fatalf("the window changed the %s at (%d,%d)", name, x, y)
				}
			}
		}
	}
	changed := false
	for y := a.Board.Min.Y; y < a.Board.Max.Y && !changed; y++ {
		for x := a.Board.Min.X; x < a.Board.Max.X; x++ {
			if under.RGBAAt(x, y) != open.RGBAAt(x, y) {
				changed = true
				break
			}
		}
	}
	if !changed {
		t.Error("the window changed nothing of the board")
	}
	_ = over
	kinds := map[calHitKind]bool{}
	for _, h := range calHitList(orr) {
		kinds[h.kind] = true
	}
	for _, want := range []calHitKind{calOutside, calInside, calClose} {
		if !kinds[want] {
			t.Errorf("the window has no tap area of kind %d", want)
		}
	}
	if len(kinds) != 3 {
		t.Errorf("under a window the kinds are %v, want its three", kinds)
	}
}

// At night every ink of the page is the night's: red, no blue, no green over the red.
func TestVisuCalendarNightIsRed(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	visuCalNight(t, calViews()["month"].now)
	for _, name := range calViewNames {
		img, _ := calBare(calViews()[name])
		for y := 0; y < show8High; y++ {
			for x := 0; x < show8Wide; x++ {
				if c := img.RGBAAt(x, y); c.B != 0 || c.G > c.R {
					t.Fatalf("%s: (%d,%d) is %v at night", name, x, y, c)
				}
			}
		}
	}
}

// 12 hours and 24 hours: the day's hours and the column's next one say so, and neither goes out of its area.
func TestVisuCalendarTwelveAndTwentyFourHours(t *testing.T) {
	for _, h24 := range []bool{true, false} {
		visuCalSetup(t, "en", 0, h24)
		for _, name := range calViewNames {
			img, r := calBare(calViews()[name])
			for _, f := range calFaults(img, calHitList(r), calAreasOf(name, 0), walnut, name == "detail") {
				t.Errorf("24h %v %s: %s", h24, name, f)
			}
		}
	}
	visuCalSetup(t, "en", 0, false)
	if got := hourLabel(14); got != "2 PM" {
		t.Errorf("the hour at 12 hours is %q", got)
	}
	visuCalSetup(t, "de", 0, true)
	if got := hourLabel(14); got != "14:00" {
		t.Errorf("the hour at 24 hours is %q", got)
	}
}

// The place for the next event's animation is named when there is a next event today, and has the
// block's area, in the column; there is none without a next event.
func TestVisuCalendarNextHasItsPlace(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	_, r := calBare(calViews()["month"])
	a := calAreasOf("month", 0)
	var got []visuSlot
	for _, s := range r.visuSlotsAt() {
		if s.Name == "calendar.next" {
			got = append(got, s)
		}
	}
	if len(got) != 1 || got[0].At.Empty() || !got[0].At.In(a.Column) {
		t.Fatalf("the places: %v, want one calendar.next in the column %v", r.visuSlotsAt(), a.Column)
	}
	// Past the day's last event there is none.
	late := calViewOf(time.December, vcAt(2026, time.December, 14, 22, 0), decemberEvents())
	_, r = calBare(late)
	for _, s := range r.visuSlotsAt() {
		if s.Name == "calendar.next" {
			t.Errorf("a place for the next event with none: %v", s)
		}
	}
}

// The empty month, and the month while the events are read or cannot be, still has its frame and no event.
func TestVisuCalendarEmptyAndLoading(t *testing.T) {
	visuCalSetup(t, "de", 0, true)
	now := vcAt(2026, time.December, 14, 14, 7)
	for name, v := range map[string]calendarView{
		"empty":   calViewOf(time.December, now, nil),
		"loading": func() calendarView { v := calViewOf(time.December, now, nil); v.loaded = false; return v }(),
	} {
		img, r := calBare(v)
		for _, f := range calFaults(img, calHitList(r), calAreasOf("month", 0), walnut, false) {
			t.Errorf("%s: %s", name, f)
		}
		for _, h := range calHitList(r) {
			if h.kind == calEvent {
				t.Errorf("%s: an event's tap area", name)
			}
		}
	}
}

// Every screen language, each view at 150%: nothing out of its area (a long word is cut or made smaller, not
// run over the next area).
func TestVisuCalendarEveryLanguage(t *testing.T) {
	for _, lang := range []string{"en", "ca", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		visuCalSetup(t, lang, 150, true)
		for _, name := range calViewNames {
			img, r := calBare(calViews()[name])
			for _, f := range calFaults(img, calHitList(r), calAreasOf(name, 150), walnut, name == "detail") {
				t.Errorf("%s %s: %s", lang, name, f)
			}
		}
	}
	_ = locale.Today
}

// The new texts are in every complete catalog, and the files of the page have no color of their own: the inks
// are the skin's (visuInks).
func TestVisuCalendarTextsAndInks(t *testing.T) {
	for _, key := range []string{"ui_cal_events", "ui_cal_next_one"} {
		for _, lang := range []string{"ca", "de", "es", "fr", "gl", "it", "ja", "pl", "ro", "tr"} {
			if locale.Text(lang, key) == locale.Text("en", key) && lang != "en" {
				t.Errorf("%s: %s is not translated", lang, key)
			}
		}
	}
	for _, f := range []string{"visu_calendar.go", "visu_calendar_month.go", "visu_calendar_week.go", "visu_calendar_list.go", "visu_calendar_window.go", "visu_calendar_ink.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`#[0-9a-fA-F]{6}|color\.(RGBA|NRGBA)\{\s*[0-9]|0x[0-9a-fA-F]{2}[,}]`).Find(src); m != nil {
			t.Errorf("%s has a color of its own: %s", f, m)
		}
	}
}
