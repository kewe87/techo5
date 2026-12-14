//go:build !dot && !spot

package display

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// Made-up calendars and events for the calendar of the layout "command": nothing here is a real person,
// place or date of anybody's.

var (
	calHome = "calendar.family"
	calClub = "calendar.club"
	vcWork  = "calendar.work"
	// visuCalOrder is three calendars, so the month has its filter row.
	visuCalOrder = []string{calHome, vcWork, calClub}
	visuCalNames = map[string]string{calHome: "Familie", vcWork: "Arbeit", calClub: "Verein"}
)

func vcAt(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.Local)
}

// calTimed is a timed event on day d of the month m of 2026, from h:mi for mins minutes.
func calTimed(cal, title string, m time.Month, d, h, mi, mins int) hass.Event {
	s := vcAt(2026, m, d, h, mi)
	return hass.Event{Calendar: cal, Summary: title, Start: s, End: s.Add(time.Duration(mins) * time.Minute)}
}

// calAllDay is an all-day event of days days from day d.
func calAllDay(cal, title string, m time.Month, d, days int) hass.Event {
	s := vcAt(2026, m, d, 0, 0)
	return hass.Event{Calendar: cal, Summary: title, Start: s, End: s.AddDate(0, 0, days), AllDay: true}
}

// decemberEvents is the draft's December, as far as a few made-up events make one.
func decemberEvents() []hass.Event {
	return []hass.Event{
		calTimed(calClub, "Elternabend", time.December, 2, 19, 0, 90),
		calTimed(vcWork, "Werkstatt", time.December, 4, 16, 0, 120),
		calTimed(calHome, "Zahnarzt", time.December, 9, 8, 30, 45),
		calTimed(vcWork, "Planung", time.December, 9, 14, 0, 60),
		calTimed(calHome, "Markt", time.December, 12, 9, 0, 180),
		calTimed(vcWork, "Besprechung", time.December, 14, 9, 30, 60),
		calTimed(calHome, "Mittagessen", time.December, 14, 12, 0, 60),
		calTimed(calClub, "Training", time.December, 14, 17, 30, 90),
		calTimed(vcWork, "Planung", time.December, 15, 10, 0, 60),
		calTimed(calClub, "Chorprobe", time.December, 17, 19, 0, 90),
		calTimed(calHome, "Kino", time.December, 18, 20, 0, 150),
		calTimed(vcWork, "Werkstatt", time.December, 22, 16, 0, 120),
		calAllDay(calHome, "Heiligabend", time.December, 24, 1),
		calAllDay(calHome, "Familie", time.December, 25, 2),
		calAllDay(calClub, "Silvester", time.December, 31, 1),
	}
}

// fullDayEvents is the 14th of December with overlapping and all-day events.
func fullDayEvents() []hass.Event {
	return append(decemberEvents(),
		calAllDay(calHome, "Geburtstag Oma", time.December, 14, 1),
		calAllDay(vcWork, "Betriebsausflug", time.December, 14, 3),
		calTimed(vcWork, "Lagebesprechung", time.December, 14, 9, 0, 90),
		calTimed(calClub, "Telefonat", time.December, 14, 10, 0, 60),
		calTimed(calHome, "Handwerker", time.December, 14, 10, 15, 105),
		calTimed(vcWork, "Wartung", time.December, 14, 14, 0, 90),
		calTimed(vcWork, "Abstimmung", time.December, 14, 15, 0, 60),
		calTimed(calClub, "Chorprobe", time.December, 14, 19, 0, 150),
		calTimed(calHome, "Spätschicht", time.December, 14, 21, 30, 45),
	)
}

// augustEvents is a month of six weeks (August 2026 begins on a Saturday and has 31 days) in which every
// day has an event, some have several, and some run over days.
func augustEvents() []hass.Event {
	names := []string{"Training", "Werkstatt", "Planung", "Chorprobe", "Markt", "Besprechung", "Zahnarzt"}
	cals := []string{calClub, vcWork, calHome}
	var out []hass.Event
	for d := 1; d <= 31; d++ {
		out = append(out, calTimed(cals[d%3], names[d%len(names)], time.August, d, 8+d%9, 0, 60))
		if d%4 == 0 {
			out = append(out, calTimed(cals[(d+1)%3], names[(d+3)%len(names)], time.August, d, 17, 30, 90))
		}
		if d%9 == 0 {
			out = append(out, calTimed(cals[(d+2)%3], "Elternabend mit langem Namen", time.August, d, 19, 0, 60),
				calTimed(cals[d%3], "Anruf", time.August, d, 13, 0, 30))
		}
	}
	return append(out, calAllDay(calHome, "Sommerferien", time.August, 10, 4), calAllDay(calClub, "Fest", time.August, 22, 1))
}

// calViewOf is the calendar's state for the page's tests: the month of month, today at now, those events.
func calViewOf(month time.Month, now time.Time, events []hass.Event) calendarView {
	return calendarView{
		month: vcAt(2026, month, 1, 0, 0), now: now, loaded: true, events: events,
		order: visuCalOrder, names: visuCalNames,
		forecast: []hass.Day{
			{When: now, Condition: "cloudy", High: 7, Low: 2, Rain: 10},
			{When: now.AddDate(0, 0, 1), Condition: "partlycloudy", High: 8, Low: 3},
			{When: now.AddDate(0, 0, 2), Condition: "rainy", High: 5, Low: 1, Rain: 60},
			{When: now.AddDate(0, 0, 3), Condition: "sunny", High: 9, Low: 2},
		},
	}
}

// visuCalSetup makes the screen a Show 8 in the Jarvis skin, German, 24 hours, the week starting on Monday,
// at the text size given in percent.
func visuCalSetup(t *testing.T, lang string, textPct int, h24 bool) {
	t.Helper()
	useCommand(t)
	if err := config.Set().Screen().Language(lang); err != nil {
		t.Fatal(err)
	}
	_ = config.Set().Screen().TextSize(textPct)
	_ = config.Set().Calendar().MondayFirst(true)
	was := clock24.Load()
	clock24.Store(h24)
	t.Cleanup(func() {
		_ = config.Set().Screen().Language("")
		clock24.Store(was)
	})
}

// calDraw is a frame of the page for v on the Show 8, the renderer that drew it, and the page's frame.
func calDraw(v calendarView) (*image.RGBA, *renderer) {
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	r.draw(scene{now: v.now, phase: "idle", showCalendar: true, cal: v})
	return img, r
}

// calHitList is the page's tap areas as last drawn, a copy.
func calHitList(r *renderer) []calHit {
	r.calMu.Lock()
	defer r.calMu.Unlock()
	return append([]calHit(nil), r.calHits...)
}

// calViews are the five views of the page, as states of calendarView, for a day of the December of the
// fixtures (today the 14th).
func calViews() map[string]calendarView {
	now := vcAt(2026, time.December, 14, 14, 7)
	dec := calViewOf(time.December, now, decemberEvents())
	week := dec
	week.day, week.week = vcAt(2026, time.December, 14, 0, 0), true
	day := calViewOf(time.December, now, fullDayEvents())
	day.day = vcAt(2026, time.December, 14, 0, 0)
	agenda := dec
	agenda.agenda = true
	detail := dec
	ev := decemberEvents()[7]
	ev.Location, ev.Description = "Halle am Park", "Bitte Sportzeug und etwas zu trinken mitbringen. Danach noch eine kurze Besprechung."
	detail.detail = &ev
	return map[string]calendarView{"month": dec, "week": week, "day": day, "agenda": agenda, "detail": detail}
}

// With VISUS_CAL_SHOTS set, the views are written there as PNGs, in the Jarvis skin on a Show 8, in German,
// 24 hours, with the ring at rest: to look at beside the draft.
func TestVisuCalendarShots(t *testing.T) {
	dir := os.Getenv("VISUS_CAL_SHOTS")
	if dir == "" {
		t.Skip("VISUS_CAL_SHOTS is not set")
	}
	save := func(name string, img *image.RGBA) {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shot := func(name, lang string, pct int, h24 bool, night bool, v calendarView) {
		t.Run(name, func(t *testing.T) {
			visuCalSetup(t, lang, pct, h24)
			if night {
				visuCalNight(t, v.now)
			}
			img, _ := calDraw(v)
			save(name, img)
		})
	}
	views := calViews()
	shot("monat-5-wochen", "de", 0, true, false, views["month"])
	august := calViewOf(time.August, vcAt(2026, time.August, 12, 14, 7), augustEvents())
	shot("monat-6-wochen", "de", 0, true, false, august)
	shot("woche", "de", 0, true, false, views["week"])
	shot("tag", "de", 0, true, false, views["day"])
	shot("agenda", "de", 0, true, false, views["agenda"])
	shot("detail", "de", 0, true, false, views["detail"])
	empty := calViewOf(time.December, vcAt(2026, time.December, 14, 14, 7), nil)
	shot("monat-leer", "de", 0, true, false, empty)
	shot("monat-150", "de", 150, true, false, views["month"])
	shot("monat-6-wochen-150", "de", 150, true, false, august)
	shot("woche-150", "de", 150, true, false, views["week"])
	shot("tag-150", "de", 150, true, false, views["day"])
	shot("agenda-150", "de", 150, true, false, views["agenda"])
	shot("monat-nacht", "de", 0, true, true, views["month"])
	shot("tag-nacht", "de", 0, true, true, views["day"])
	shot("monat-12h", "en", 0, false, false, views["month"])
	shot("tag-12h", "en", 0, false, false, views["day"])
	shot("monat-lange-woerter", "nl", 0, true, false, views["month"])
	shot("woche-lange-woerter", "nl", 150, true, false, views["week"])
	chipsOpen := views["month"]
	chipsOpen.chipsOpen = true
	shot("kalender-liste", "de", 0, true, false, chipsOpen)
}

// visuCalNight makes it night at now: the night mode switched on a minute ago.
func visuCalNight(t *testing.T, now time.Time) {
	t.Helper()
	if err := config.Set().Screen().NightOverride("on", now.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().NightOverride("", 0) })
}
