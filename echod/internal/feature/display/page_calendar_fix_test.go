//go:build !dot && !spot

package display

import (
	"image"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The calendar's second round (the critic's findings of 2026-12-14): one test for each.

// calFirstHit is the first tap area of kind that suits, and whether there is one.
func calFirstHit(hits []calHit, kind calHitKind, suits func(calHit) bool) (calHit, bool) {
	for _, h := range hits {
		if h.kind == kind && (suits == nil || suits(h)) {
			return h, true
		}
	}
	return calHit{}, false
}

// brightIn counts the pixels of b whose three colors add up to more than sum: the words, in the page's text
// color, over a box that is dark.
func brightIn(img *image.RGBA, b image.Rectangle, sum int) int {
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if c := img.RGBAAt(x, y); int(c.R)+int(c.G)+int(c.B) > sum {
				n++
			}
		}
	}
	return n
}

// 1. The week's heads: one size of letters for all seven columns and the weather's icon in all of them or in
// none, however wide one day's temperatures are.
func weekHeadFaults(r *renderer, h weekHead, first, now time.Time, forecast []hass.Day, colW int) []string {
	var out []string
	for i := range 7 {
		day := first.AddDate(0, 0, i)
		nf := h.num
		if sameDay(day, now) {
			nf = h.bold
		}
		w := r.width(nf, day.Format("2"))
		if h.names {
			w += r.width(h.name, "Mo") + r.s(10)
		}
		if w > colW-r.s(8) {
			out = append(out, "a head is wider than its column: "+day.Format("Mon"))
		}
		if d, ok := dayForecast(forecast, day); ok {
			t := r.width(r.micro, weekTemp(d, h.low))
			if h.icon {
				t += r.s(24)
			}
			if t > colW-r.s(6) {
				out = append(out, "the weather of "+day.Format("Mon")+" is wider than its column")
			}
		}
	}
	return out
}

func TestPageCalendarWeekHeadIsOneSizeForAllDays(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	_, r := calBare(calViews()["week"])
	first, now := vcAt(2026, time.December, 14, 0, 0), vcAt(2026, time.December, 14, 14, 7)
	forecast := make([]hass.Day, 7)
	for i := range forecast {
		forecast[i] = hass.Day{When: first.AddDate(0, 0, i), Condition: "cloudy", High: 7, Low: 2}
	}
	forecast[3].High, forecast[3].Low = -12, -15
	narrow, wide := r.width(r.micro, weekTemp(forecast[0], true)), r.width(r.micro, weekTemp(forecast[3], true))
	if wide <= narrow {
		t.Fatalf("the fixture's widest day is %d wide, the others %d", wide, narrow)
	}
	// A column where the narrow days have room for the icon and the widest has not: none has it.
	colW := wide + r.s(24) + r.s(6) - 1
	h := r.weekHeadLayout(first, now, forecast, colW)
	if h.icon {
		t.Error("the icon is drawn where the widest day has no room for it")
	}
	if f := weekHeadFaults(r, h, first, now, forecast, colW); len(f) != 0 {
		t.Errorf("the heads: %v", f)
	}
	// Room for all: the icon and the low in every column, the larger letters.
	h = r.weekHeadLayout(first, now, forecast, r.s(400))
	if !h.icon || !h.low || !h.names || r.width(h.name, "Mo") != r.width(r.tiny, "Mo") {
		t.Errorf("with room: %+v", h)
	}
	// Too narrow for the names: they are out of every head, not of some.
	h = r.weekHeadLayout(first, now, forecast, r.width(r.micro, "88")+r.s(12))
	if h.names {
		t.Error("the names stay where a column has no room for them")
	}
	// The check finds what it is for: an icon with the widest not fitting.
	bad := weekHead{name: r.tiny, num: r.tiny, bold: r.textFace(true, 26), names: true, icon: true, low: true}
	if len(weekHeadFaults(r, bad, first, now, forecast, colW)) == 0 {
		t.Error("the check does not find an icon in a column too narrow for it")
	}
}

// 2. Day, Week and Month: the tabs and the keys are the same size and stand in the same places in every view
// and at every text size, and are never smaller at 150% than at 100%.
func TestPageCalendarTabsAndKeysStandStill(t *testing.T) {
	// The Done of the Day is calBack (it goes back to the Month, the Week or the agenda), the others' calDone.
	type view struct {
		name string
		done calHitKind
		tabs []calHitKind // the tabs that are taps in it: not the one of the view shown
	}
	var dayTab100 int
	for _, pct := range []int{0, 125, 150} {
		pageCalSetup(t, "de", pct, true)
		views := calViews()
		elsewhere := views["month"]
		elsewhere.month = vcAt(2026, time.November, 1, 0, 0) // not this month: the Today key is there
		head := calAreasOf("month", pct).Head
		seen := map[calHitKind]image.Rectangle{}
		var r *renderer
		for _, vw := range []struct {
			view
			v calendarView
		}{
			{view{"week", calDone, []calHitKind{calViewDay, calMonthView}}, views["week"]},
			{view{"month", calDone, []calHitKind{calViewDay, calViewWeek}}, views["month"]},
			{view{"month elsewhere", calDone, []calHitKind{calViewDay, calViewWeek}}, elsewhere},
			{view{"day", calBack, []calHitKind{calViewWeek, calMonthView}}, views["day"]},
		} {
			_, r = calBare(vw.v)
			for _, k := range append([]calHitKind{calPrev, calNext, vw.done}, vw.tabs...) {
				h, ok := calFirstHit(calHitList(r), k, func(h calHit) bool { return h.r.Max.Y <= head.Max.Y })
				if !ok {
					t.Errorf("%d%% %s: no tap area %d in the head", pct, vw.name, k)
					continue
				}
				if k == calBack {
					k = calDone
				}
				if was, ok := seen[k]; ok && was != h.r {
					t.Errorf("%d%% %s: the tap area %d is %v, in another view %v", pct, vw.name, k, h.r, was)
				}
				seen[k] = h.r
			}
		}
		// The tab's size is the page's tiny face's, whatever the title wants.
		if want := r.width(r.tiny, tr("day")) + r.s(16); seen[calViewDay].Dx() != want {
			t.Errorf("%d%%: the Day tab is %d wide, want %d (its word in the tiny face)", pct, seen[calViewDay].Dx(), want)
		}
		if pct == 0 {
			dayTab100 = seen[calViewDay].Dx()
		} else if seen[calViewDay].Dx() < dayTab100 {
			t.Errorf("%d%%: the Day tab is %d wide, at 100%% it was %d", pct, seen[calViewDay].Dx(), dayTab100)
		}
	}
}

// 3. A title on the hours of the week is made smaller (to 70%), then broken over lines where the box is high
// enough, and only then cut.
func TestPageCalendarWeekTitleShrinksThenBreaksThenCuts(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	_, r := calBare(calViews()["week"])
	faces := r.pageTitleFaces()
	title := "Besprechung"
	big, small := r.width(faces[0], title), r.width(faces[len(faces)-1], title)
	if small >= big {
		t.Fatalf("the smallest face is not smaller: %d, %d", small, big)
	}
	tw := (big + small) / 2
	f, lines := r.fitTitle(title, tw, 3)
	if len(lines) != 1 || lines[0] != title || r.width(f, title) > tw || r.width(f, title) >= big {
		t.Errorf("a title wider than its box in the micro face: %q in %d, face %d wide", lines, tw, r.width(f, title))
	}
	// What the old box did with it: cut it.
	if cut := clipText(r, r.micro, title, tw); !strings.HasSuffix(cut, ellipsis) {
		t.Fatalf("the control does not cut: %q", cut)
	}

	// Two words that each fit a line, and not together even in the smallest face: two lines in the micro face.
	long := "Elternabend Grundschule"
	tw = max(r.width(faces[0], "Elternabend"), r.width(faces[0], "Grundschule")) + 1
	if r.width(faces[len(faces)-1], long) <= tw {
		t.Fatalf("the fixture fits one line in the smallest face")
	}
	f, lines = r.fitTitle(long, tw, 2)
	if len(lines) != 2 || strings.Contains(strings.Join(lines, ""), ellipsis) || r.width(f, "Elternabend") != r.width(faces[0], "Elternabend") {
		t.Errorf("two lines of room: %q", lines)
	}
	// One line of room: the smallest face, cut.
	f, lines = r.fitTitle(long, tw, 1)
	if len(lines) != 1 || !strings.HasSuffix(lines[0], ellipsis) || r.width(f, "Elternabend") != r.width(faces[len(faces)-1], "Elternabend") {
		t.Errorf("one line of room: %q", lines)
	}
}

// 4. An event's time in a narrow box: the whole span, else the start, else none; never a time cut short.
func TestPageCalendarTimeIsWholeOrNotThere(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	_, r := calBare(calViews()["week"])
	e := calTimed(calHome, "X", time.December, 14, 14, 0, 90)
	words := timeWords(e)
	shown := map[string]bool{}
	for w := 0; w <= r.width(r.micro, words[0])+10; w++ {
		f, text, ok := r.pageWord([]font.Face{r.micro}, words, w)
		if !ok {
			continue
		}
		shown[text] = true
		if !slices.Contains(words, text) || r.width(f, text) > w || strings.Contains(text, ellipsis) {
			t.Fatalf("%d wide: %q", w, text)
		}
	}
	if !shown[words[0]] || !shown[clockText(e.Start)] && !shown[shortClock(e.Start)] {
		t.Errorf("the span and the start are both said somewhere: %v", shown)
	}
	if _, _, ok := r.pageWord([]font.Face{r.micro}, words, 1); ok {
		t.Error("a time in a box with no room for it")
	}
	// What the old box did with the span: cut it to "14:00…".
	if cut := clipText(r, r.micro, words[0], r.width(r.micro, words[0])-5); !strings.HasSuffix(cut, ellipsis) {
		t.Errorf("the control does not cut: %q", cut)
	}
}

// 5. The words of the narrow column are never smaller than the micro face, in any language and at any text
// size; a word that is too long is a shorter one or none, never cut.
func TestPageCalendarNarrowColumnWordsAreNeverSmallerThanMicro(t *testing.T) {
	for _, lang := range []string{"en", "ca", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		for _, pct := range []int{0, 125, 150} {
			pageCalSetup(t, lang, pct, true)
			_, r := calBare(calViews()["month"])
			if len(r.pageSmall()) != 2 {
				t.Fatalf("the faces of the small words: %d", len(r.pageSmall()))
			}
			w := calAreasOf("month", pct).Column.Dx()
			isOK := func(f font.Face, text string) bool {
				return text == "" || (sameFace(f, r.tiny) || sameFace(f, r.micro)) && r.width(f, text) <= w && !strings.HasSuffix(text, ellipsis)
			}
			for d := range 7 {
				f, text := r.weekdayWord(vcAt(2026, time.December, 14+d, 0, 0), lang, w)
				if !isOK(f, text) {
					t.Errorf("%s %d%%: the weekday %q is cut or smaller than micro", lang, pct, text)
				}
			}
			for _, word := range []string{tr("ui_cal_events"), tr("ui_cal_next_one")} {
				if f, text, ok := r.pageWord(r.pageSmall(), []string{word}, w); ok && !isOK(f, text) {
					t.Errorf("%s %d%%: %q is cut or smaller than micro", lang, pct, text)
				}
			}
		}
	}
}

// 6. A name in the month begins where the day's number does; the calendar's stripe stands before it, in the
// margin of the cell.
func TestPageCalendarMonthNameStartsWhereTheNumberDoes(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	// The name and the number both begin with a 1, so the same glyph is measured in both.
	v := calViewOf(time.December, vcAt(2026, time.December, 14, 14, 7), []hass.Event{calTimed(calHome, "1. Probe", time.December, 16, 10, 0, 60)})
	img, r := calBare(v)
	hits := calHitList(r)
	cellHit, ok1 := calFirstHit(hits, calDay, func(h calHit) bool { return h.day.Day() == 16 && h.day.Month() == time.December })
	lineHit, ok2 := calFirstHit(hits, calEvent, nil)
	if !ok1 || !ok2 {
		t.Fatal("no cell or no name")
	}
	cell, line := cellHit.r, lineHit.r
	leftmost := func(b image.Rectangle) int {
		for x := b.Min.X; x < b.Max.X; x++ {
			if brightIn(img, image.Rect(x, b.Min.Y, x+1, b.Max.Y), textSum()) > 0 {
				return x
			}
		}
		return -1
	}
	from := cell.Min.X + r.s(9) // past the stripe
	num := leftmost(image.Rect(from, cell.Min.Y+1, cell.Max.X, line.Min.Y))
	name := leftmost(image.Rect(from, line.Min.Y, cell.Max.X, line.Max.Y))
	if num < 0 || name < 0 {
		t.Fatalf("no ink: number %d name %d", num, name)
	}
	if d := name - num; d > 2 || d < -2 {
		t.Errorf("the name begins at %d, the number at %d", name, num)
	}
	// The stripe is before the name, inside the cell.
	if brightIn(img, image.Rect(cell.Min.X+1, line.Min.Y+r.s(3), from, line.Max.Y-r.s(3)), 250) == 0 {
		t.Error("no calendar stripe between the cell's edge and the name")
	}
}

// textSum is how bright the page's text is, the three colors added, taken at four fifths: the words are above
// it, a calendar's color and the grid are below.
func textSum() int {
	hot := pageInks(false).Hot
	return (int(hot.R) + int(hot.G) + int(hot.B)) * 4 / 5
}

// 7. The Done key is as wide in the head and in a window, and at least 100 units wide.
func TestPageCalendarDoneKeyIsAsWideInTheHeadAndInTheWindow(t *testing.T) {
	for _, pct := range []int{0, 150} {
		pageCalSetup(t, "de", pct, true)
		_, r := calBare(calViews()["month"])
		head, ok := calFirstHit(calHitList(r), calDone, nil)
		list := calViews()["month"]
		list.chipsOpen = true
		_, r2 := calBare(list)
		win, ok2 := calFirstHit(calHitList(r2), calChipsDone, func(h calHit) bool { return h.cal != pageOutside })
		if !ok || !ok2 {
			t.Fatal("no Done in the head or in the window")
		}
		if head.r.Dx() != win.r.Dx() {
			t.Errorf("%d%%: Done is %d wide in the head, %d in the window", pct, head.r.Dx(), win.r.Dx())
		}
		if head.r.Dx() < r.s(100) {
			t.Errorf("%d%%: Done is %d wide, at least %d", pct, head.r.Dx(), r.s(100))
		}
	}
}

// 8. A box the top of the day's hours cuts keeps its fill and has no cut words: a line is there only where it
// is whole.
func TestPageCalendarCutBoxHasNoCutWords(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	now := vcAt(2026, time.December, 14, 14, 7)
	words := func(ev hass.Event) int {
		v := calViewOf(time.December, now, []hass.Event{ev})
		v.day = vcAt(2026, time.December, 14, 0, 0)
		img, r := calBare(v)
		h, ok := calFirstHit(calHitList(r), calEvent, func(h calHit) bool { return h.ev.Summary == ev.Summary })
		if !ok {
			t.Fatalf("%q is not on the page", ev.Summary)
		}
		return brightIn(img, image.Rect(h.r.Min.X+r.s(14), h.r.Min.Y, h.r.Max.X, h.r.Max.Y), textSum())
	}
	// From six to half past one: the hours begin round noon, so its top is above them.
	if n := words(calTimed(calClub, "Lange Besprechung", time.December, 14, 6, 0, 450)); n != 0 {
		t.Errorf("%d pixels of words in a box that begins above the hours", n)
	}
	// The control: a box of the same kind that begins on the hours has its words.
	if n := words(calTimed(calClub, "Spaetere Besprechung", time.December, 14, 15, 0, 150)); n == 0 {
		t.Error("the control box shows no words: the count measures nothing")
	}
}

// 9. At night the page is drawn straight in the night's inks: a calendar's color is its night tone where it is
// used, and no drawing of the page goes through the program's day palette or tones a finished frame.
func TestPageCalendarNightIsDrawnInTheNightsInks(t *testing.T) {
	pageCalSetup(t, "de", 0, true)
	v := calViews()["month"]
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	day := &pageCal{r: r, pg: newPageBuilder(r, pageNarrow, false, false), v: v}
	night := &pageCal{r: r, pg: newPageBuilder(r, pageNarrow, false, true), v: v, night: true}
	if got, want := night.col(calHome), nightTone(v.color(calHome)); got != want {
		t.Errorf("a calendar's color at night is %v, want its night tone %v", got, want)
	}
	if got, want := day.col(calHome), v.color(calHome); got != want {
		t.Errorf("a calendar's color by day is %v, want its own %v", got, want)
	}
	if night.pg.In.Ground != pageInks(true).Ground {
		t.Error("the night page is not in the night's inks")
	}

	files, err := filepath.Glob("page_calendar*.go")
	if err != nil || len(files) < 5 {
		t.Fatalf("the page's files: %v %v", files, err)
	}
	// Nothing of the page's own files draws in the day's palette or tones the frame afterwards.
	forbidden := regexp.MustCompile(`nightToneOnto\(|\b(calWash|evFill|evSub|calFade|onAccent|timeInk|chipFill)\(|\br\.(timeBlock|weekMarker|calMicroButton|dayWeather|countChip|calChips|calTrouble|cardRect|labelButton|buttonFace)\(|\b(walnut|amber|cream|ember)\b`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := forbidden.Find(src); m != nil {
			t.Errorf("%s draws in the day's palette or tones a frame: %s", f, m)
		}
	}
	// The control: the pattern finds what it is for.
	if forbidden.Find([]byte("r.cardRect(b, 8, calWash(10)); nightToneOnto(a, b, c)")) == nil {
		t.Error("the check does not find the old calls")
	}
}
