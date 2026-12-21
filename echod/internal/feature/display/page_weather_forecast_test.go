//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
)

// wxPage draws the forecast page alone (the page weatherPageKept keeps, no ring, no sky) on a Show 8 at the
// text size and in the language the config holds, and gives the areas it was drawn in.
func wxPage(s scene) (*image.RGBA, *renderer, pageAreas) {
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	r.press = s.press
	r.weatherPageKept(s)
	return img, r, pageFrame(r.w, r.h, pageWide, true, r.textSize)
}

// wxSetup is the Show 8 in the Jarvis skin, in a language, at a text size, 24 hours or 12.
func wxSetup(t *testing.T, lang string, pct int, h24 bool) {
	t.Helper()
	useCommand(t)
	if err := config.Set().Screen().Language(lang); err != nil {
		t.Fatal(err)
	}
	_ = config.Set().Screen().TextSize(pct)
	was := clock24.Load()
	clock24.Store(h24)
	t.Cleanup(func() {
		clock24.Store(was)
		_ = config.Set().Screen().Language("")
		_ = config.Set().Screen().Night("")
	})
}

// wxDay and wxScene are in page_weather_test.go. wxNights makes the hours of the night "22-6".
func wxNights(t *testing.T) {
	t.Helper()
	if err := config.Set().Screen().Night("22-6"); err != nil {
		t.Fatal(err)
	}
}

// wxEvery is every picture of the page there is a name for, in every state the checks look at.
func wxEvery() map[string]scene {
	all := wxScenes()
	// Also: today alone, a reading and no forecast, nothing at all, a day with the same range five times.
	alone := wxScene("sunny", "5°", wxDraft(pageTestTime)[:1])
	reading := wxScene("cloudy", "-3°", nil)
	nothing := wxScene("", "", nil)
	same := wxScene("cloudy", "6°", wxDraft(pageTestTime))
	for i := 1; i < len(same.forecast); i++ {
		same.forecast[i].High, same.forecast[i].Low = 8, 3
	}
	flat := wxScene("cloudy", "5°", wxDraft(pageTestTime))
	for i := 1; i < len(flat.forecast); i++ {
		flat.forecast[i].High, flat.forecast[i].Low = 5, 5
	}
	all["today-alone"], all["reading-only"], all["nothing"], all["same-range"], all["one-degree"] = alone, reading, nothing, same, flat
	return all
}

// The page's content is the forecast's, in the words and numbers it is shown in: the reading, the day's
// range and rain, the next five days; a temperature that is not given is a dash in its row, never a number
// that was not there; nothing at all gives no "0°".
func TestPageWeatherSaysWhatTheForecastSays(t *testing.T) {
	wxSetup(t, "de", 0, true)
	f := pageForecastOf(wxScene("partlycloudy", "7°", wxDraft(pageTestTime)))
	if f.Today.Temp != "7°" || f.Today.Range != "8° / 2°" || f.Today.Words != "Teilweise bewölkt" || f.Today.Rain != weatherRain(0) || f.Nodata {
		t.Errorf("today: %+v", f.Today)
	}
	if len(f.Days) != 5 || f.Days[0].Name != "Di" || f.Days[0].HighText != "7°" || f.Days[0].LowText != "1°" || f.Days[0].Rain != "60%" || f.Days[4].LowText != "-3°" {
		t.Errorf("days: %+v", f.Days)
	}
	// More days than the five are not shown; fewer are the days there are.
	long := append(wxDraft(pageTestTime), wxDay(pageTestTime, 6, "sunny", 9, 1, 0), wxDay(pageTestTime, 7, "sunny", 9, 1, 0))
	if got := len(pageForecastOf(wxScene("sunny", "7°", long)).Days); got != 5 {
		t.Errorf("%d days of 8", got)
	}
	if got := len(pageForecastOf(wxScene("sunny", "7°", wxDraft(pageTestTime)[:3])).Days); got != 2 {
		t.Errorf("%d days of 3", got)
	}
	// Today's high stands in for a reading the device has not got, and a missing one is no number at all.
	if got := pageForecastOf(wxScene("sunny", "", wxDraft(pageTestTime))).Today.Temp; got != "8°" {
		t.Errorf("no reading: %q", got)
	}
	miss := wxDraft(pageTestTime)
	miss[0].HasHigh, miss[0].HasLow, miss[0].Rain = false, false, -1
	miss[1].HasLow, miss[1].Rain = false, -1
	g := pageForecastOf(wxScene("cloudy", "", miss))
	if g.Today.Temp != "" || g.Today.Range != "" || g.Today.Rain != "" || g.Days[0].LowText != pageDash || g.Days[0].Rain != "" || g.Days[0].HighText != "7°" {
		t.Errorf("values not given: %+v, %+v", g.Today, g.Days[0])
	}
	// Whole degrees, and never "-0".
	if pageDeg(-0.4) != "0°" || pageDeg(-12.6) != "-13°" || pageDeg(103.5) != "104°" {
		t.Errorf("degrees: %s %s %s", pageDeg(-0.4), pageDeg(-12.6), pageDeg(103.5))
	}
	// Nothing at all: no "0°", no range, no rain, no rows; the board says why.
	n := pageForecastOf(wxScene("", "", nil))
	if n.Today.Temp != "" || n.Today.Range != "" || n.Today.Rain != "" || len(n.Days) != 0 || !n.Nodata {
		t.Errorf("nothing: %+v", n)
	}
	nan := wxDraft(pageTestTime)
	nan[1].High = 1e9 // not a temperature
	if pageForecastOf(wxScene("x", "", nan)).Days[0].HighText != pageDash {
		t.Error("a temperature of a thousand degrees was written")
	}
}

// The page is drawn in its areas and nowhere else, in every state: nothing in the ring's field, nothing
// between the areas, at 100% and 150%, in German, a language of long words and English, 24 hours and 12, by
// day and by night. The places for the animations are in the column and the board, and the one tap area (the
// key) is not in the ring's field.
func TestPageWeatherStaysInItsAreas(t *testing.T) {
	for _, lang := range []string{"de", "fr", "en"} {
		for _, pct := range []int{0, 150} {
			for _, h24 := range []bool{true, false} {
				wxSetup(t, lang, pct, h24)
				wxNights(t)
				for name, s := range wxEvery() {
					img, r, f := wxPage(s)
					night := nightNow(s.now)
					ground := pageInks(night).Ground
					id := fmt.Sprintf("%s %s %d%% 24h=%v", name, lang, pct, h24)
					if n := stray(img, ground, f.Head, f.Column, f.Scale, f.Board, f.Foot); n > 0 {
						first := image.Point{}
						for y := 0; y < img.Rect.Dy() && first == (image.Point{}); y++ {
							for x := 0; x < img.Rect.Dx(); x++ {
								p := image.Pt(x, y)
								if img.RGBAAt(x, y) != ground && !p.In(f.Head) && !p.In(f.Column) && !p.In(f.Scale) && !p.In(f.Board) && !p.In(f.Foot) {
									first = p
									break
								}
							}
						}
						t.Errorf("%s: %d pixels outside the areas, the first at %v", id, n, first)
					}
					if at, ok := onlyColor(img, f.Ring, ground); !ok {
						t.Errorf("%s: something in the ring's field at %v", id, at)
					}
					if b := r.weatherButton(); b.Overlaps(f.Ring) || !b.In(f.Foot) {
						t.Errorf("%s: the key %v, the foot %v, the ring's field %v", id, b, f.Foot, f.Ring)
					}
					for _, sl := range r.pageSlotsAt() {
						if sl.At.Empty() || !sl.At.In(f.Column) && !sl.At.In(f.Board) {
							t.Errorf("%s: place %s at %v is in no area", id, sl.Name, sl.At)
						}
					}
				}
			}
		}
	}
}

// Each place for an animation is drawn in: the icon's ink is within its place, for every condition the page
// can show, at both text sizes, and the places are named as the design has them.
func TestPageWeatherPlacesHoldTheirIcons(t *testing.T) {
	conds := []string{"sunny", "clear-night", "partlycloudy", home.PartlyCloudyNight, "cloudy", "rainy", "pouring", "lightning", "lightning-rainy",
		"snowy", "snowy-rainy", "fog", "hail", "windy", "windy-variant", "exceptional", "unknown-thing"}
	for _, pct := range []int{0, 150} {
		wxSetup(t, "de", pct, true)
		for i := 0; i+6 <= len(conds)+5; i += 5 {
			days := wxDraft(pageTestTime)
			for k := range days {
				days[k].Condition = conds[(i+k)%len(conds)]
			}
			img, r, _ := wxPage(wxScene(days[0].Condition, "7°", days))
			var names []string
			for _, sl := range r.pageSlotsAt() {
				names = append(names, sl.Name)
				// What the place holds is drawn in it: the icon's ink is in the place (its box is checked in
				// TestPageIconBoxesAreTheIcons).
				if lit(img, sl.At) < 30 {
					t.Errorf("%d%%: %v: place %s at %v holds nothing", pct, days[0].Condition, sl.Name, sl.At)
				}
			}
			want := []string{"weather.now", "weather.day.1", "weather.day.2", "weather.day.3", "weather.day.4", "weather.day.5"}
			if !slices.Equal(names, want) {
				t.Errorf("%d%%: places %v, want %v", pct, names, want)
			}
		}
	}
}

// Every icon the page draws lies within the box it was given, to a pixel and its edge, whatever the
// condition: the table of where each icon's ink is (pageIconBox) is what is drawn.
func TestPageIconBoxesAreTheIcons(t *testing.T) {
	useCommand(t)
	conds := []string{"sunny", "clear-night", "partlycloudy", home.PartlyCloudyNight, "cloudy", "rainy", "pouring", "lightning", "lightning-rainy",
		"snowy", "snowy-rainy", "fog", "hail", "windy", "windy-variant", "exceptional", "no-such-condition"}
	boxes := []image.Rectangle{image.Rect(100, 100, 250, 222), image.Rect(100, 100, 185, 188), image.Rect(100, 100, 150, 140)}
	for _, cond := range conds {
		for _, box := range boxes {
			img := image.NewRGBA(image.Rect(0, 0, 400, 400))
			r := newRenderer(img)
			fillCanvas(img, walnut)
			r.pageIcon(cond, box, false)
			ink := image.Rectangle{Min: image.Pt(400, 400)}
			for y := 0; y < 400; y++ {
				for x := 0; x < 400; x++ {
					if img.RGBAAt(x, y) != walnut {
						ink = ink.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if ink.Min.X < box.Min.X-2 || ink.Min.Y < box.Min.Y-2 || ink.Max.X > box.Max.X+2 || ink.Max.Y > box.Max.Y+2 {
				t.Errorf("%s in %v: ink at %v is out of the box", cond, box, ink)
			}
			// And the icon is as large as the box lets it be, not a speck in it: one side is full.
			if ink.Dx() < box.Dx()-8 && ink.Dy() < box.Dy()-8 {
				t.Errorf("%s in %v: ink at %v leaves the box half empty", cond, box, ink)
			}
		}
	}
}

// The columns of a row never run into one another: for numbers of one digit, of three, negative, for the
// widest words of a language, at 100% and 150%, every column ends before the next begins, the track is wide
// enough, and when the words are wider than the room the faces are the smaller ones.
func TestPageWeatherRowColumnsDoNotMeet(t *testing.T) {
	hot := wxShift(wxDraft(pageTestTime), 96)   // Fahrenheit: three digits
	cold := wxShift(wxDraft(pageTestTime), -30) // -33° and the like
	for _, lang := range []string{"de", "fr", "en", "ro"} {
		for _, pct := range []int{0, 125, 150} {
			wxSetup(t, lang, pct, true)
			for name, days := range map[string][]hass.Day{"draft": wxDraft(pageTestTime), "hot": hot, "cold": cold} {
				r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
				f := pageForecastOf(wxScene("sunny", "7°", days))
				in := pageFrame(r.w, r.h, pageWide, true, r.textSize).Inner
				c := r.pageRowColsFor(in, f.Days)
				id := fmt.Sprintf("%s %s %d%%", name, lang, pct)
				widest := func(width func(pageDay) int) int {
					w := 0
					for _, d := range f.Days {
						w = max(w, width(d))
					}
					return w
				}
				nameW := widest(func(d pageDay) int { return r.width(c.Faces.name, d.Name) })
				lowW := widest(func(d pageDay) int { return r.width(c.Faces.low, d.LowText) })
				highW := widest(func(d pageDay) int { return r.width(c.Faces.high, d.HighText) })
				rainW := widest(func(d pageDay) int { return r.width(c.Faces.rain, d.Rain) })
				iconL, iconR := c.IconCX-c.IconW/2, c.IconCX+c.IconW/2
				order := []struct {
					what     string
					end, beg int
				}{
					{"name before the icon", c.NameL + nameW, iconL},
					{"icon before the low", iconR, c.LowR - lowW},
					{"low before the track", c.LowR, c.TrackL},
					{"track before the high", c.TrackR, c.HighR - highW},
					{"high before the rain", c.HighR, c.RainR - rainW},
					{"rain within the board", c.RainR, in.Max.X},
					{"name within the board", in.Min.X, c.NameL},
				}
				for _, o := range order {
					if o.end > o.beg {
						t.Errorf("%s: %s: %d runs over %d", id, o.what, o.end, o.beg)
					}
				}
				if !c.Fits || c.TrackR-c.TrackL < r.s(90) {
					t.Errorf("%s: the track is %d wide", id, c.TrackR-c.TrackL)
				}
			}
		}
	}
	// The draft's columns, at 100% and with ordinary numbers: where draft C has them (in units of 4/3).
	wxSetup(t, "de", 0, true)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	in := pageFrame(r.w, r.h, pageWide, true, 0).Inner
	c := r.pageRowColsFor(in, pageForecastOf(wxScene("sunny", "7°", wxDraft(pageTestTime))).Days)
	near := func(what string, got, want int) {
		if got < want-3 || got > want+3 {
			t.Errorf("%s at %d, the draft has it at %d", what, got, want)
		}
	}
	near("name", c.NameL, 380)
	near("icon", c.IconCX, 500)
	near("low's right edge", c.LowR, 632)
	near("track from", c.TrackL, 660)
	near("track to", c.TrackR, 1000)
	near("high's right edge", c.HighR, 1078)
	near("rain's right edge", c.RainR, 1202)
}

// barSpans are, for each row, where its bar is: the first and the last x of the pixels in the bar's own band
// (above and below the thin track) that are not the board's, or false where there is none.
func barSpans(img *image.RGBA, r *renderer, f pageAreas, s scene, rows int) [][2]int {
	top, rowH := r.pageRowsOf(f.Board)
	cols := r.pageRowColsFor(f.Inner, pageForecastOf(s).Days)
	out := make([][2]int, rows)
	for i := range rows {
		y := top + i*rowH + rowH/2 - r.s(9)/2 + 1 // the bar's top row: above the track, which is thinner
		ref := img.RGBAAt(cols.TrackL-3, y)
		first, last := -1, -1
		for x := cols.TrackL - 2; x < cols.TrackR+2; x++ {
			c := img.RGBAAt(x, y)
			if d := absInt(int(c.R)-int(ref.R)) + absInt(int(c.G)-int(ref.G)) + absInt(int(c.B)-int(ref.B)); d > 90 {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		out[i] = [2]int{first, last + 1}
	}
	return out
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// scaleProblems says what is wrong with the bars of five rows of the given ranges, for rows whose temperatures
// are chosen so that the scale can be read off them: a bar is where its temperatures are on ONE scale for all
// the rows.
func scaleProblems(spans [][2]int) []string {
	var out []string
	near := func(what string, a, b int) {
		if a < b-5 || a > b+5 {
			out = append(out, fmt.Sprintf("%s: %d against %d", what, a, b))
		}
	}
	for i, s := range spans {
		if s[0] < 0 {
			out = append(out, fmt.Sprintf("row %d has no bar", i))
			return out
		}
	}
	a, b, c, d, e := spans[0], spans[1], spans[2], spans[3], spans[4]
	// The rows are: 0..10, 5..15, 10..15, -5..0, 0..5.
	near("5° is the middle of 0..10 and the start of 5..15", b[0], (a[0]+a[1])/2)
	near("10° is the end of 0..10 and the start of 10..15", c[0], a[1])
	near("0° is the start of 0..10 and the end of -5..0", d[1], a[0])
	near("0° is the start of 0..10 and of 0..5", e[0], a[0])
	near("5° is the end of 0..5 and the middle of 0..10", e[1], (a[0]+a[1])/2)
	near("5° wide is half of 10° wide", 2*(e[1]-e[0]), a[1]-a[0])
	near("the same 5° wide in two rows", c[1]-c[0], e[1]-e[0])
	return out
}

// wxScaleDays are five days whose ranges are 0..10, 5..15, 10..15, -5..0 and 0..5, each in a row of its own.
func wxScaleDays() []hass.Day {
	days := []hass.Day{wxDay(pageTestTime, 0, "sunny", 10, 0, 0)}
	for i, r := range [][2]float64{{10, 0}, {15, 5}, {15, 10}, {0, -5}, {5, 0}} {
		days = append(days, wxDay(pageTestTime, i+1, "cloudy", r[0], r[1], 10))
	}
	return days
}

// The bars are on one scale for the five days: where one temperature is, in whatever row, is one place on the
// track, and the lengths are in proportion to the degrees. The checks find a scale of its own to each row (the
// negative control: the check run on rows drawn each with a scale of their own finds it).
func TestPageWeatherBarsShareOneScale(t *testing.T) {
	for _, pct := range []int{0, 150} {
		wxSetup(t, "de", pct, true)
		ranged := wxScene("sunny", "5°", wxScaleDays())
		img, r, f := wxPage(ranged)
		if got := scaleProblems(barSpans(img, r, f, ranged, 5)); len(got) > 0 {
			t.Errorf("%d%%: %v", pct, got)
		}
		// All five days of one range: five bars, one as long as the next, within the track and not empty.
		same := wxScene("sunny", "5°", wxDraft(pageTestTime))
		for i := 1; i < len(same.forecast); i++ {
			same.forecast[i].High, same.forecast[i].Low = 8, 3
		}
		img, r, f = wxPage(same)
		spans := barSpans(img, r, f, same, 5)
		cols := r.pageRowColsFor(f.Inner, pageForecastOf(same).Days)
		for i, s := range spans {
			if s[0] < cols.TrackL-2 || s[1] > cols.TrackR+2 || s[1]-s[0] < r.s(9) || absInt(s[0]-spans[0][0]) > 1 || absInt(s[1]-spans[0][1]) > 1 {
				t.Errorf("%d%%: five days of one range: row %d has its bar at %v (the first at %v, the track %d..%d)", pct, i, s, spans[0], cols.TrackL, cols.TrackR)
			}
		}
		// One temperature in every row: a dot each, all in one place.
		flat := wxScene("sunny", "5°", wxDraft(pageTestTime))
		for i := 1; i < len(flat.forecast); i++ {
			flat.forecast[i].High, flat.forecast[i].Low = 5, 5
		}
		img, r, f = wxPage(flat)
		spans = barSpans(img, r, f, flat, 5)
		for i, s := range spans {
			if s[0] < 0 || s[1]-s[0] < r.s(9)-6 || s[1]-s[0] > r.s(9)+3 || absInt(s[0]-spans[0][0]) > 1 {
				t.Errorf("%d%%: one temperature: row %d has %v (the first %v)", pct, i, s, spans[0])
			}
		}
	}

	// The negative control: rows each drawn on a scale of their own are found. The days are the same, the
	// scale per row: every bar fills the same stretch of the track, so the proportions are wrong.
	wxSetup(t, "de", 0, true)
	_, r, f := wxPage(wxScene("sunny", "5°", wxScaleDays()))
	own := make([][2]int, 5)
	cols := r.pageRowColsFor(f.Inner, pageForecastOf(wxScene("sunny", "5°", wxScaleDays())).Days)
	for i := range own {
		own[i] = [2]int{cols.TrackL + r.s(20), cols.TrackR - r.s(20)}
	}
	if len(scaleProblems(own)) == 0 {
		t.Error("the check does not find rows that each have a scale of their own")
	}
}

// Nothing of the ring's field is drawn into, by the page and by the whole frame with its sky and ring held
// off, in every state: the negative control draws one pixel there, and the check finds it.
func TestPageWeatherRingFieldIsFree(t *testing.T) {
	for _, pct := range []int{0, 100, 125, 150} {
		wxSetup(t, "de", pct, true)
		for name, s := range wxEvery() {
			s.dock = dockView{layer: true}
			s.sky = fxNone // the sky's rain and lightning go over the whole screen, the ring's field too
			img, r := pageDraw(s)
			field := ringFieldFor(show8Wide, show8High)
			ground := pageInks(nightNow(s.now)).Ground
			if at, ok := onlyColor(img, field, ground); !ok {
				t.Errorf("%s at %d%%: the frame drew in the ring's field at %v", name, pct, at)
			}
			if r.weatherButton().Overlaps(field) {
				t.Errorf("%s at %d%%: the button is in the field", name, pct)
			}
		}
	}
	// Negative control: a pixel in the field is found.
	img, _, f := wxPage(wxScene("sunny", "5°", wxDraft(pageTestTime)))
	ground := pageInks(false).Ground
	if _, ok := onlyColor(img, f.Ring, ground); !ok {
		t.Fatal("the page's ring field is not free to begin with")
	}
	img.SetRGBA(f.Ring.Min.X+3, f.Ring.Min.Y+3, color.RGBA{255, 255, 255, 255})
	if _, ok := onlyColor(img, f.Ring, ground); ok {
		t.Error("a pixel in the ring's field is not found")
	}
}

// The one tap area of the page is the key, and it is where it is drawn: the ink of the foot is the key's
// rectangle to a pixel, at both sizes; a finger on it draws it pressed, and the rest of the page as it was;
// a finger elsewhere draws nothing.
func TestPageWeatherTapAreaIsTheKey(t *testing.T) {
	for _, pct := range []int{0, 150} {
		wxSetup(t, "de", pct, true)
		img, r, f := wxPage(wxScene("sunny", "5°", wxDraft(pageTestTime)))
		b := r.weatherButton()
		ink := image.Rectangle{Min: image.Pt(show8Wide, show8High)}
		ground := pageInks(false).Ground
		for y := f.Foot.Min.Y; y < f.Foot.Max.Y; y++ {
			for x := f.Foot.Min.X; x < f.Foot.Max.X; x++ {
				if img.RGBAAt(x, y) != ground {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if ink.Min.X < b.Min.X-1 || ink.Min.Y < b.Min.Y-1 || ink.Max.X > b.Max.X+1 || ink.Max.Y > b.Max.Y+1 || ink.Dx() < b.Dx()-2 || ink.Dy() < b.Dy()-2 {
			t.Errorf("%d%%: the foot's ink is %v, the key %v", pct, ink, b)
		}

		still := append([]byte(nil), img.Pix...)
		scene := wxScene("sunny", "5°", wxDraft(pageTestTime))
		scene.press = pressView{on: true, at: mid(b)}
		pressed, rp, _ := wxPage(scene)
		diff := image.Rectangle{Min: image.Pt(show8Wide, show8High)}
		for i := 0; i < len(still); i += 4 {
			if pressed.Pix[i] != still[i] || pressed.Pix[i+1] != still[i+1] || pressed.Pix[i+2] != still[i+2] {
				p := image.Pt((i/4)%show8Wide, (i/4)/show8Wide)
				diff = diff.Union(image.Rect(p.X, p.Y, p.X+1, p.Y+1))
			}
		}
		if diff.Empty() || diff.Min.X < b.Min.X-2 || diff.Max.X > b.Max.X+2 || diff.Min.Y < b.Min.Y-2 || diff.Max.Y > b.Max.Y+2 {
			t.Errorf("%d%%: a finger on the key changes %v, the key is %v", pct, diff, b)
		}
		if !rp.press.shown {
			t.Errorf("%d%%: the press on the key is not marked shown", pct)
		}
		scene.press.at = image.Pt(b.Min.X-40, b.Min.Y-40)
		away, _, _ := wxPage(scene)
		if string(away.Pix) != string(still) {
			t.Errorf("%d%%: a finger away from the key changed the page", pct)
		}
	}
}

// The state the page shows with nothing to show: no forecast says so on the board and has no rows; a reading
// alone is the column and the board's message; today alone is the column with no board; nothing is drawn of a
// row that has no day.
func TestPageWeatherWithLessThanAFullForecast(t *testing.T) {
	wxSetup(t, "de", 0, true)
	ground := pageInks(false).Ground
	f := pageFrame(show8Wide, show8High, pageWide, true, 0)
	litIn := func(img *image.RGBA, b image.Rectangle) int {
		n := 0
		// Against the board's panel where the board is drawn, the ground where it is not.
		ref := img.RGBAAt(b.Max.X-1, b.Max.Y-1)
		if b == f.Column {
			ref = ground
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if img.RGBAAt(x, y) != ref {
					n++
				}
			}
		}
		return n
	}
	img, r, _ := wxPage(wxScene("", "", nil))
	if len(r.pageSlotsAt()) != 0 {
		t.Errorf("nothing: places %v", r.pageSlotsAt())
	}
	if litIn(img, f.Column) != 0 {
		t.Errorf("nothing: the column has %d pixels", litIn(img, f.Column))
	}
	// The board's message is dim words in the board's top left, and no bar, no icon, no number of a row.
	if litIn(img, image.Rect(f.Inner.Min.X, f.Inner.Min.Y+f.Inner.Dy()/2, f.Inner.Max.X, f.Inner.Max.Y)) != 0 {
		t.Error("nothing: the board has more than its message")
	}
	if litIn(img, f.Inner.Intersect(image.Rect(0, 0, show8Wide, f.Inner.Min.Y+f.Inner.Dy()/4))) == 0 {
		t.Error("nothing: the board does not say why it is empty")
	}
	img, r, _ = wxPage(wxScene("sunny", "5°", wxDraft(pageTestTime)[:1]))
	if litIn(img, f.Inner) != 0 || litIn(img, f.Column) == 0 {
		t.Errorf("today alone: the board has %d pixels, the column %d", litIn(img, f.Inner), litIn(img, f.Column))
	}
	if got := r.pageSlotsAt(); len(got) != 1 || got[0].Name != "weather.now" {
		t.Errorf("today alone: places %v", got)
	}
	_, r, _ = wxPage(wxScene("sunny", "5°", wxDraft(pageTestTime)[:3]))
	rows := 0
	for _, s := range r.pageSlotsAt() {
		if len(s.Name) > 12 && s.Name[:12] == "weather.day." {
			rows++
		}
	}
	if rows != 2 {
		t.Errorf("two days: %d rows", rows)
	}
	_ = img
}

// The column's blocks are the page's names and no others, all of them, and a pack that orders or chooses them
// is followed with the warnings kept; a warning is in the column at every text size and what gives way is the
// rain, then the range, never the warning.
func TestPageWeatherBlocksAreTheNamedOnes(t *testing.T) {
	wxSetup(t, "de", 0, true)
	names := func(blocks []pageBlock) []string {
		var out []string
		for _, b := range blocks {
			out = append(out, b.Name)
		}
		return out
	}
	warn := []home.Alert{{Event: "Wind Advisory", Color: color.RGBA{0xe9, 0xa2, 0x3b, 0xff}, Here: true}}
	all := names(pageWeatherBlocks(pageForecastOf(wxScene("sunny", "7°", wxDraft(pageTestTime))).Today, warn, false))
	if !slices.Equal(all, skinpack.PageBlocks["weather"]) {
		t.Errorf("the blocks are %v, the pack's names %v", all, skinpack.PageBlocks["weather"])
	}
	was := pageOrderOf
	t.Cleanup(func() { pageOrderOf = was })
	pageOrderOf = func(page string) []string {
		if page == "weather" {
			return []string{"rain", "temp"}
		}
		return nil
	}
	pg := newPageBuilder(newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))), pageWide, true, false)
	today := pageForecastOf(wxScene("sunny", "7°", wxDraft(pageTestTime))).Today
	if got := pg.Column("weather", pageWeatherBlocks(today, warn, false)); !slices.Equal(got, []string{"rain", "temp", "warnings"}) {
		t.Errorf("a pack's choice: %v", got)
	}
	pageOrderOf = func(string) []string { return nil }
	// A long forecast words and a warning at 150%: the warning stays, the lightest go.
	wxSetup(t, "en", 150, true)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	pg = newPageBuilder(r, pageWide, true, false)
	storm := pageForecastOf(wxScene("lightning-rainy", "11°", wxDraft(pageTestTime))).Today
	long := []home.Alert{{Event: "Severe Thunderstorm Warning", Color: color.RGBA{0xe6, 0x39, 0x46, 0xff}, Here: true}, {Event: "Flood Watch", Here: true}}
	got := pg.Column("weather", pageWeatherBlocks(storm, long, false))
	if !slices.Contains(got, "warnings") || !slices.Contains(got, "temp") {
		t.Errorf("at 150%%: %v", got)
	}
}

// The frame the page is kept in: a kept copy is the page pixel for pixel and allocates nothing, and what the
// kept copy does not key on by itself (the alerts in force, the night, the skin) makes it draw again.
func TestPageWeatherKeptCopy(t *testing.T) {
	wxSetup(t, "de", 0, true)
	wxNights(t)
	s := wxScene("cloudy", "7°", wxDraft(pageTestTime))
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	r.weatherPageKept(s)
	first := append([]byte(nil), img.Pix...)
	r.weatherPageKept(s)
	if string(first) != string(img.Pix) {
		t.Error("the kept copy is not the page")
	}
	// Only what the layout's own tests (the skin's name, the night's hours) cost: no picture is made. The
	// classic layout's kept frame allocates nothing (TestWeatherPageDriftingCloudAndSwitchOff).
	if a := testing.AllocsPerRun(10, func() { r.weatherPageKept(s) }); a > 6 {
		t.Errorf("a kept frame allocated %.0f times", a)
	}
	// A warning comes in: the page is drawn again with it, and the same again when it goes.
	warned := s
	warned.alerts = home.AlertView{Here: []home.Alert{{Event: "Heat Advisory", Color: color.RGBA{0xe9, 0x72, 0x3b, 0xff}, Here: true}}}
	r.weatherPageKept(warned)
	if string(first) == string(img.Pix) {
		t.Error("a warning that came in is not on the kept page")
	}
	r.weatherPageKept(s)
	if string(first) != string(img.Pix) {
		t.Error("a warning that went is still on the kept page")
	}
	// The night: the same page in the night's colors.
	late := s
	late.now = time.Date(2026, 12, 14, 23, 7, 0, 0, time.Local)
	r.weatherPageKept(late)
	if string(first) == string(img.Pix) {
		t.Error("the night's page is the day's")
	}
	// A cloudy sky does not bring the other layouts' drifting cloud behind the rows.
	cloudy := s
	cloudy.sky = fxCloudy
	r.weatherPageKept(cloudy)
	still := append([]byte(nil), img.Pix...)
	cloudy.now = cloudy.now.Add(20 * time.Second)
	r.weatherPageKept(cloudy)
	if r.weatherCloud != nil || string(still) != string(img.Pix) {
		t.Error("the page drifts")
	}
}

// The pages of the other layouts are as they were: the page of another skin has no part of this one, and
// the layout "command" is the one that has it.
func TestPageWeatherOnlyInTheLayoutCommand(t *testing.T) {
	useCommand(t)
	cmd, rc, _ := wxPage(pageWeather())
	if len(rc.pageSlotsAt()) == 0 {
		t.Error("the layout command's page names no place")
	}
	useClassic(t)
	old, ro, _ := wxPage(pageWeather())
	if string(cmd.Pix) == string(old.Pix) {
		t.Fatal("the layouts draw the same page")
	}
	if got := ro.pageSlotsAt(); len(got) != 0 {
		t.Errorf("the classic page names places %v", got)
	}
}

// The places for animations stay with a page that is shown from its kept copy: the frames after the first
// of a standing page have them, and a frame of another page in between does not leave the forecast without
// them (its copy is drawn again, to have them).
func TestPageWeatherPlacesSurviveTheKeptCopy(t *testing.T) {
	wxSetup(t, "de", 0, true)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	s := pageWeather()
	r.draw(s)
	want := r.pageSlotsAt()
	if len(want) != 6 {
		t.Fatalf("the first frame has %d places", len(want))
	}
	r.draw(s) // from the kept copy: nothing drawn, Done not called
	if got := r.pageSlotsAt(); !slices.Equal(got, want) {
		t.Errorf("a kept frame has the places %v, want %v", got, want)
	}
	// Another page's frame takes the places; the forecast again must have them back.
	r.draw(pageRadar())
	if got := r.pageSlotsAt(); len(got) != 1 || got[0].Name != "radar.home" {
		t.Fatalf("the rain map's frame has the places %v, want radar.home alone", got)
	}
	r.draw(s)
	if got := r.pageSlotsAt(); !slices.Equal(got, want) {
		t.Errorf("the forecast after the rain map has the places %v, want %v", got, want)
	}
	// And the frame that copies and does not hold is found: with the hold left out the places are gone.
	r.draw(s)
	if got := r.pageSlotsAt(); len(got) == 0 {
		t.Error("a kept frame has no places")
	}
}

// BenchmarkPageWeatherBuild is the page drawn afresh each time, and BenchmarkWeatherClassicBuild the page of the
// other layouts the same: what a minute's change costs (a kept frame costs a copy).
func BenchmarkPageWeatherBuild(b *testing.B) {
	benchWeather(b, true)
}

func BenchmarkWeatherClassicBuild(b *testing.B) {
	benchWeather(b, false)
}

func benchWeather(b *testing.B, command bool) {
	useConfig(b, filepath.Join(b.TempDir(), "state.json"))
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	was, wasPreview := show8Clock, skinPreview
	w, a, c, d, e := walnut, amber, cream, dim, ember
	show8Clock = func() bool { return true }
	skinPreview = skinJarvis
	if !command {
		skinPreview = skinLCARS
	}
	applyTheme(current())
	defer func() {
		show8Clock, skinPreview = was, wasPreview
		walnut, amber, cream, dim, ember = w, a, c, d, e
		applyTheme(current())
	}()
	r := newRenderer(img)
	s := wxScene("partlycloudy", "7°", wxDraft(pageTestTime))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.now = pageTestTime.Add(time.Duration(i) * time.Minute) // a new minute: the kept copy is made again
		r.weatherPageKept(s)
	}
}
