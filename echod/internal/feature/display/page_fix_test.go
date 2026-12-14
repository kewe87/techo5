//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The tests of pages-nachbesserung-1.md, Auftrag A, one or more to a point; each is red without its change.

// Point 2: at night, in every skin, the words that wait are at least half as bright as the text, and the notes and the
// warnings are in the brightest, the text's; by day the notes are in the warm, as they were.
func TestFixNightInksReadable(t *testing.T) {
	useCommand(t)
	for _, skin := range []string{skinNone, skinLCARS, skinEInk, skinSynthwave, skinHAL, skinC64, skinBASIC, skinControl, skinPrairie, skinPlain, skinEarthrise, skinFieldNotes, skinJarvis} {
		skinPreview = skin
		applyTheme(current())
		night, day := pageInks(true), pageInks(false)
		if 2*pageLum(night.Dim) < pageLum(night.Hot) {
			t.Errorf("%q: at night the dim %v is under half of the text's %v", skin, night.Dim, night.Hot)
		}
		if night.Alert != night.Hot {
			t.Errorf("%q: at night a note is in %v, the text is %v", skin, night.Alert, night.Hot)
		}
		if day.Alert != day.Warm || day.Dim != dim {
			t.Errorf("%q: by day a note is in %v (the warm %v) and the dim %v (was %v)", skin, day.Alert, day.Warm, day.Dim, dim)
		}
	}
	// The radar's note is drawn in that brightest at night.
	skinPreview = skinJarvis
	applyTheme(current())
	useNight(t)
	img, r := radarDraw(radarScene(radarFrames(4, show8Wide, show8High, radarSampleMap), true, home.AlertView{}))
	plan := r.radarFootPlan(newPageBuilder(r, pageWide, true, true), radarScene(nil, true, home.AlertView{}).radar, 4, r.weatherButton())
	if plan.Note == "" {
		t.Fatal("no note in the foot")
	}
	hot := pageInks(true).Hot
	line := image.Rect(plan.Area.Min.X, plan.Top, plan.Area.Max.X, plan.Top+plan.Step)
	if n := countNear(img, line, hot, 24); n < 20 {
		t.Errorf("the note is not in the brightest: %d pixels near %v", n, hot)
	}
}

// boxOf is the box round the pixels of b that are near c.
func boxOf(img *image.RGBA, b image.Rectangle, c color.RGBA, d int) image.Rectangle {
	var out image.Rectangle
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if colorNear(img.RGBAAt(x, y), c, d) {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out
}

// darkened is the badge of a chip of color c by day: c half way to the page's ground, as the page computes it
// (the badge is drawn solid in that color, so the pixels have exactly it).
func darkened(c color.RGBA) color.RGBA { return lerp(c, pageInks(false).Ground, 0.5) }

// chipCore is the chip's box without its edges and its slanted corners: the rows between the corners' quarters,
// the columns a few units in from the sides. The edge's smoothed pixels are every shade between the chip's color
// and the ground, the badge's color among them; only the badge, which is solid, is in the core.
func chipCore(r *renderer, b image.Rectangle) image.Rectangle {
	return image.Rect(b.Min.X+r.s(3), b.Min.Y+b.Dy()/4, b.Max.X-r.s(3), b.Max.Y-b.Dy()/4)
}

// The chip's colors, worked out: by day the badge's ink reads on the badge (4.5 to 1) for red, orange, yellow and
// blue, and the badge stands off the chip (2 to 1); by night the brightest ink is as far from the badge as the
// night red allows (the best there is, the ink on the ground, is 2.2 to 1), the chip is a key by its edge on the
// ground, and the badge is darker than the chip.
func TestFixTheChipsColorsReadByDayAndNight(t *testing.T) {
	useCommand(t)
	for name, c := range map[string]color.RGBA{"red": {220, 40, 60, 255}, "orange": {240, 170, 40, 255}, "yellow": {240, 225, 60, 255}, "blue": {60, 140, 230, 255}} {
		day := pageChipInks(c, pageInks(false), false)
		if got := contrast(day.BadgeInk, day.Badge); got < 4.5 {
			t.Errorf("%s by day: the badge's ink is %.2f to 1 on the badge", name, got)
		}
		if got := contrast(day.Badge, day.Fill); got < 2 {
			t.Errorf("%s by day: the badge is %.2f to 1 on the chip", name, got)
		}
		if got := contrast(day.Ink, day.Fill); got < 3 {
			t.Errorf("%s by day: the chip's ink is %.2f to 1 on the chip", name, got)
		}
		in := pageInks(true)
		night := pageChipInks(c, in, true)
		if got := contrast(night.BadgeInk, night.Badge); got < 2.1 {
			t.Errorf("%s by night: the badge's ink is %.2f to 1 on the badge", name, got)
		}
		if got := contrast(night.Ink, night.Fill); got < 1.5 {
			t.Errorf("%s by night: the chip's ink is %.2f to 1 on the chip", name, got)
		}
		if got := contrast(night.Edge, in.Ground); got < 1.15 {
			t.Errorf("%s by night: the chip's edge is %.2f to 1 on the ground", name, got)
		}
		if pageLum(night.Badge) >= pageLum(night.Fill) || pageLum(night.Edge) <= pageLum(night.Fill) {
			t.Errorf("%s by night: badge %v, fill %v, edge %v", name, night.Badge, night.Fill, night.Edge)
		}
	}
}

// radarBands is a map with a stripe of each of the legend's three colors, light, moderate and heavy, left to right.
func radarBands(img *image.RGBA) {
	for y := 0; y < img.Rect.Dy(); y++ {
		for x := 0; x < img.Rect.Dx(); x++ {
			img.SetRGBA(x, y, color.RGBA{10, 28, 38, 255})
		}
	}
	for i, x0 := range []int{200, 540, 880} {
		for y := 60; y < 180; y++ {
			for x := x0; x < x0+200; x++ {
				img.SetRGBA(x, y, radarLegend[i].c)
			}
		}
	}
}

// Point 1: by night the heavier the rain the brighter it is, on the map and in the legend, both through the same
// tone: light < moderate < heavy. (The map's red was darker than its green: the brightness of the colors.)
func TestFixRainIsBrighterTheHeavierByNight(t *testing.T) {
	for i := 1; i < len(radarLegend); i++ {
		if a, b := radarNightLum(radarLegend[i-1].c), radarNightLum(radarLegend[i].c); a >= b {
			t.Errorf("the night's brightness of step %d is %d, of step %d %d", i-1, a, i, b)
		}
	}
	// The ramp's other colors are not dimmer than the legend's step below them: the orange over the yellow.
	if radarNightLum(color.RGBA{245, 150, 40, 255}) < radarNightLum(color.RGBA{240, 225, 60, 255}) || radarNightLum(color.RGBA{180, 20, 90, 255}) < radarNightLum(radarLegend[2].c) {
		t.Error("the orange is dimmer than the yellow, or the hail's magenta than the red")
	}
	useCommand(t)
	useNight(t)
	s := radarScene(radarFrames(1, show8Wide, show8High, radarBands), false, home.AlertView{})
	img, r := radarDraw(s)
	a := pageFrame(r.w, r.h, pageWide, true, 0)
	fit := radarFitFor(a.Board, show8Wide, show8High)
	var onMap []int
	for _, x0 := range []int{300, 640, 980} {
		p := fit.at(image.Pt(x0, 120))
		onMap = append(onMap, pageLum(img.RGBAAt(p.X, p.Y)))
	}
	if !(onMap[0] < onMap[1] && onMap[1] < onMap[2]) {
		t.Errorf("on the map by night, light, moderate and heavy rain have the brightness %v", onMap)
	}
	// The legend: its swatches are the map's colors at night, in the same order.
	var inLegend []int
	for _, step := range radarLegend {
		c := radarLegendColor(step.c, true)
		box := boxOf(img, a.Column, c, 0)
		if box.Empty() {
			t.Fatalf("the legend's swatch %v is not in the column", c)
		}
		inLegend = append(inLegend, pageLum(c))
	}
	if !(inLegend[0] < inLegend[1] && inLegend[1] < inLegend[2]) {
		t.Errorf("in the legend by night the steps have the brightness %v", inLegend)
	}
}

// Point 3: home and the note's band are drawn after the night's tone, bright with a dark edge: the ring is in the
// brightest of the night, its core and edge in the ground; the note's text is in the brightest too.
func TestFixHomeAndNoteAreDrawnAfterTheNightTone(t *testing.T) {
	c := radarCase{100, "de", true, true}
	c.use(t)
	s := radarScene(radarFrames(4, show8Wide, show8High, radarSampleMap), false, home.AlertView{})
	img, r := radarDraw(s)
	a := pageFrame(r.w, r.h, pageWide, true, 100)
	in := pageInks(true)
	hp := radarFitFor(a.Board, show8Wide, show8High).at(s.radar.Home)
	if n := countNear(img, image.Rect(hp.X-r.s(12), hp.Y-r.s(12), hp.X+r.s(12), hp.Y+r.s(12)), in.Hot, 6); n < 60 {
		t.Errorf("the home ring is not in the brightest: %d pixels of %v", n, in.Hot)
	}
	if got := img.RGBAAt(hp.X, hp.Y); got != in.Ground {
		t.Errorf("the home ring's core is %v, the ground is %v", got, in.Ground)
	}

	c = radarCase{150, "pl", true, true}
	c.use(t)
	s = radarScene(radarFrames(6, show8Wide, show8High, radarSampleMap), true, home.AlertView{})
	img, r = radarDraw(s)
	a = pageFrame(r.w, r.h, pageWide, true, 150)
	p := r.radarFootPlan(newPageBuilder(r, pageWide, true, true), s.radar, 6, r.weatherButton())
	if p.NoteOver == "" {
		t.Skip("the note fits in the foot at 150%")
	}
	_, _, band := r.radarNoteBand(p.NoteOver, a.Board)
	if n := countNear(img, band, pageInks(true).Hot, 6); n < 20 {
		t.Errorf("the note over the map is not in the brightest: %d pixels", n)
	}
}

// Point 4: the clock is as bright on the rain map as on the forecast, by day and by night: the text color.
func TestFixTheClockIsTheSameOnBothPages(t *testing.T) {
	for _, night := range []bool{false, true} {
		useCommand(t)
		if night {
			useNight(t)
		}
		in := pageInks(night)
		wimg, _, a := wxPage(wxScene("sunny", "7°", wxDraft(pageTestTime)))
		rimg, _ := radarDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{}))
		right := image.Rect(a.Head.Min.X+a.Head.Dx()/2, a.Head.Min.Y, a.Head.Max.X, a.Head.Max.Y)
		w, r := countNear(wimg, right, in.Hot, 6), countNear(rimg, right, in.Hot, 6)
		if w < 40 || r < 40 {
			t.Errorf("night %v: the clock has %d pixels of the text color on the forecast and %d on the rain map", night, w, r)
		}
	}
}

// Point 5: the warning chip is one thing: as tall as the frame says on both pages and as wide as the column, with
// the badge "+N" for the other kinds, which is there where the label is long and the column narrow.
func TestFixTheWarningChipIsTheSameOnBothPages(t *testing.T) {
	wxSetup(t, "de", 0, true)
	w := wxScene("sunny", "7°", wxDraft(pageTestTime))
	w.alerts = radarWarnings()
	wimg, wr, a := wxPage(w)
	c0 := w.alerts.Here[0].Color
	box := boxOf(wimg, a.Column, c0, 4)
	if box.Dy() < wr.pageChipH()-1 || box.Dy() > wr.pageChipH()+1 || box.Dx() < a.Column.Dx()-2 {
		t.Errorf("the forecast's chip is %v, the chip is %d tall and the column %d wide", box, wr.pageChipH(), a.Column.Dx())
	}
	if n := countNear(wimg, chipCore(wr, box), darkened(c0), 4); n < 80 {
		t.Errorf("the forecast's chip has no badge for the two other kinds: %d pixels", n)
	}

	for _, pct := range []int{100, 150} {
		_ = config.Set().Screen().TextSize(pct)
		img, r := radarDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, radarWarnings()))
		r.alertMu.Lock()
		rects := append([]image.Rectangle(nil), r.pillsAt...)
		r.alertMu.Unlock()
		if len(rects) == 0 {
			t.Fatalf("%d%%: no chips on the rain map", pct)
		}
		for _, b := range rects {
			if b.Dy() != r.pageChipH() {
				t.Errorf("%d%%: the rain map's chip is %d tall, the frame's chip %d", pct, b.Dy(), r.pageChipH())
			}
		}
		// Three chips have no badge; one for the three has the badge for the two others.
		badge := countNear(img, chipCore(r, rects[0]), darkened(radarWarnings().Here[0].Color), 4)
		if len(rects) == 1 && badge < 80 || len(rects) == 3 && badge > 20 {
			t.Errorf("%d%%: %d chips, %d pixels of badge", pct, len(rects), badge)
		}
	}
}

// Point 7: the loop's bars stand at one place, the foot's bottom, whatever the note and the credit are; the credit is
// broken only between its entries and is whole.
func TestFixTheFootsBarsStandStill(t *testing.T) {
	for _, c := range radarCases() {
		c.use(t)
		r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
		pg := newPageBuilder(r, pageWide, true, c.night)
		var bars []image.Rectangle
		for _, note := range []bool{false, true} {
			for _, credit := range []string{"Radar RainViewer · Clouds NOAA · Map NASA · Places GeoNames", "Radar RainViewer", ""} {
				s := radarScene(radarFrames(6, show8Wide, show8High, nil), note, home.AlertView{})
				s.radar.Credit = credit
				p := r.radarFootPlan(pg, s.radar, 6, r.weatherButton())
				bars = append(bars, p.Bars)
				if got := strings.Join(p.Credit, " · "); got != credit {
					t.Errorf("%s: the credit is %q, not %q", c, got, credit)
				}
				for _, l := range p.Credit {
					for _, e := range strings.Split(l, " · ") {
						if !strings.Contains(credit, e) || strings.Contains(e, "·") {
							t.Errorf("%s: %q in %q is not one of the entries", c, e, l)
						}
					}
				}
			}
		}
		for _, b := range bars {
			if b != bars[0] || b.Max.Y != pg.F.Foot.Max.Y {
				t.Errorf("%s: the bars are at %v, the foot ends at %d", c, b, pg.F.Foot.Max.Y)
			}
		}
	}
}

// Point 8: the legend is on the page at every size, in every language, day and night; the warnings are condensed to
// one chip with the badge before the legend is given up, and then the legend to one row of three fields.
func TestFixTheLegendIsAlwaysThere(t *testing.T) {
	for _, c := range radarCases() {
		c.use(t)
		img, r := radarDraw(radarScene(radarFrames(4, show8Wide, show8High, nil), true, radarWarnings()))
		a := pageFrame(r.w, r.h, pageWide, true, c.pct)
		for i, step := range radarLegend {
			if n := countNear(img, a.Column, radarLegendColor(step.c, c.night), 0); n < 100 {
				t.Errorf("%s: the legend's step %d is %d pixels in the column", c, i, n)
			}
		}
		// The blocks: with the legend, and the warnings as chips.
		pg := newPageBuilder(r, pageWide, true, c.night)
		var rects []image.Rectangle
		var idx []int
		names := pg.Column("radar", r.radarBlocks(pg, radarWarnings().Here, c.night, "14:07", "", &rects, &idx))
		if !slices.Contains(names, "legend") || !slices.Contains(names, "warnings") {
			t.Errorf("%s: the column has %v", c, names)
		}
		if len(rects) != 1 && len(rects) != 3 {
			t.Errorf("%s: %d chips, want three or the one with the badge", c, len(rects))
		}
	}
}

// Point 9: the forecast board stands with one day (today alone), two, and all six; the days there are its rows from
// the top.
func TestFixTheBoardStandsWithFewDays(t *testing.T) {
	wxSetup(t, "de", 0, true)
	for _, n := range []int{1, 2, 3, 6} {
		img, r, a := wxPage(wxScene("sunny", "5°", wxDraft(pageTestTime)[:n]))
		arm := r.s(51) / 2
		if c := img.RGBAAt(a.Board.Min.X+arm/2, a.Board.Min.Y); !colorNear(c, pageInks(false).Accent, 8) {
			t.Errorf("%d days: the board's corner is %v, there is no board", n, c)
		}
		rows := 0
		for _, sl := range r.pageSlotsAt() {
			if strings.HasPrefix(sl.Name, "weather.day.") {
				rows++
			}
		}
		if rows != n-1 {
			t.Errorf("%d days: %d rows", n, rows)
		}
	}
}

// Point 10: a single long word of a state is made smaller down to 60% before it is cut, where it was cut at 70%.
func TestFixALongWordGetsSmallerBeforeItIsCut(t *testing.T) {
	useCommand(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	word := "Regenradarversorgung"
	w := r.width(r.small, word) * 62 / 100
	if g := r.pageTextFace(r.small, word, w, 3); r.width(g, word) <= w {
		t.Fatal("the word fits at 70% already: the test shows nothing")
	}
	g := r.pageFaceIn(pageStateSteps, word, w, 3, r.small, r.tiny)
	if r.width(g, word) > w {
		t.Errorf("the word is %d wide in the face it is given, the room is %d", r.width(g, word), w)
	}
	// And in the page: the long title is whole in the column.
	if err := config.Set().Screen().Language("de"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
	loading := radarScene(nil, false, home.AlertView{})
	loading.radar.Loading = true
	pg := newPageBuilder(r, pageWide, true, false)
	blk := r.radarStateBlock(pg, loading.radar)
	if h := blk.Height(r, pg.F.Column.Dx()); h <= 0 || h > pg.F.Column.Dy() {
		t.Errorf("the state is %d tall in a column %d tall", h, pg.F.Column.Dy())
	}
}

// Point 11: no rain map: the reason is said by its class, in every language, and the service's own words are not on
// the page; the four classes are four different texts.
func TestFixNoRainMapSaysItsClass(t *testing.T) {
	useCommand(t)
	raw := map[string]string{
		"offline": `Get "https://tilecache.example/v2/maps.json": dial tcp: lookup tilecache.example: no such host`,
		"silent":  `Get "https://tilecache.example/v2/maps.json": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`,
		"error":   `https://tilecache.example/v2/maps.json: 503 Service Unavailable`,
		"other":   `home's location is not known yet`,
	}
	for _, lang := range []string{"", "ca", "ca-valencia", "es", "fr", "gl", "it", "ja", "de", "ro", "tr", "pl"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		seen := map[string]string{}
		for class, text := range raw {
			got := radarGone(text)
			if got == "" || strings.Contains(got, "503") || strings.Contains(got, "tilecache") || strings.Contains(got, "dial") {
				t.Errorf("%q %s: the page says %q", lang, class, got)
			}
			if other, dup := seen[got]; dup {
				t.Errorf("%q: %s and %s are both %q", lang, class, other, got)
			}
			seen[got] = class
		}
	}
	_ = config.Set().Screen().Language("")
	// On the page: the raw text is not drawn as words; the class is (the box of the column has its words).
	if err := config.Set().Screen().Language("de"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
	if got := radarGone(raw["error"]); got != "Dienst meldet einen Fehler" {
		t.Errorf("in German: %q", got)
	}
}

// Point 12: in the layout "command" the sky's moving rain and flashes are over the ground only: the head, the
// column and the board are as the page drew them, whatever falls; in the other layouts the sky is over all of it.
func TestFixTheSkyStaysOffTheTextsAndTheBoard(t *testing.T) {
	useCommand(t)
	dry := wxScene("rainy", "4°", wxDraft(pageTestTime))
	for _, fx := range []skyFx{fxPour, fxStorm, fxSnow} {
		wet := dry
		wet.sky = fx
		a, _ := pageDraw(dry)
		b, r := pageDraw(wet)
		f := pageFrame(r.w, r.h, pageWide, true, r.textSize)
		for name, area := range map[string]image.Rectangle{"head": f.Head, "column": f.Column, "board": f.Board} {
			if n := differ(a, b, area); n > 0 {
				t.Errorf("sky %d: %d pixels of the %s are not as the page drew them", fx, n, name)
			}
		}
		if n := differ(a, b, a.Rect); n == 0 {
			t.Errorf("sky %d: nothing falls anywhere", fx)
		}
	}
	// The other layouts: the sky is over the board's place as well.
	useClassic(t)
	a, _ := pageDraw(dry)
	wet := dry
	wet.sky = fxPour
	b, r := pageDraw(wet)
	f := pageFrame(r.w, r.h, pageWide, true, r.textSize)
	if n := differ(a, b, f.Board); n == 0 {
		t.Error("the classic layout's sky does not fall over the board's place any more")
	}
}

// differ is the number of pixels of b in which a and c are not the same.
func differ(a, c *image.RGBA, b image.Rectangle) int {
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if a.RGBAAt(x, y) != c.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// Point 13: by night each picture is reduced and taken to the night's tone once and held so: the loop does not do
// it on every frame; day and night do not share what is held.
func TestFixTheNightMapIsHeldInTheCache(t *testing.T) {
	useCommand(t)
	useNight(t)
	frames := radarFrames(4, show8Wide, show8High, radarSampleMap)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	s := radarScene(frames, false, home.AlertView{})
	for round := 0; round < 3; round++ {
		for k := 0; k < len(frames)+2; k++ { // the loop's whole cycle: each picture, the newest for three steps
			s.now = pageTestTime.Add(time.Duration(k) * radarStep)
			s.dock = dockView{layer: true}
			r.draw(s)
		}
	}
	if r.radarSmall.made != len(frames) || len(r.radarSmall.entries) != len(frames) {
		t.Fatalf("three rounds of the loop at night: %d made, %d held, want %d of each", r.radarSmall.made, len(r.radarSmall.entries), len(frames))
	}
	for _, e := range r.radarSmall.entries {
		for i := 0; i+3 < len(e.img.Pix); i += 4 {
			if p := e.img.Pix[i : i+4]; p[2] != 0 || p[1] > p[0] {
				t.Fatalf("a picture held at night is not in the night's tone: %v", p)
			}
		}
	}
}

// countNear is the number of pixels of b near c.
func countNear(img *image.RGBA, b image.Rectangle, c color.RGBA, d int) int {
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if colorNear(img.RGBAAt(x, y), c, d) {
				n++
			}
		}
	}
	return n
}

// Point 6: a key is as wide as its label and its padding need, at least pageFootKeyMin units in the foot, and grows
// to the left (its right end stays the foot's); the tap area is the drawn key. Long labels ("Vorhersage" at 150%)
// are shown whole.
func TestFixKeysAreAsWideAsTheirLabel(t *testing.T) {
	useCommand(t)
	if pageHeadKeyMin != 100 || pageFootKeyMin != 150 || pageWindowKeyMin != 100 {
		t.Fatalf("the least widths are %d, %d, %d", pageHeadKeyMin, pageFootKeyMin, pageWindowKeyMin)
	}
	grew := false
	for _, lang := range []string{"", "de", "fr", "pl", "ja", "tr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		for _, pct := range []int{0, 150} {
			_ = config.Set().Screen().TextSize(pct)
			img, r := pageDraw(pageWeather())
			b, a := r.weatherButton(), pageFrame(r.w, r.h, pageWide, true, pct)
			if b.Dx() < r.s(pageFootKeyMin) || b.Max.X != a.Foot.Max.X || b.Dx() > a.Foot.Dx()/2 {
				t.Errorf("%q %d%%: the key %v in the foot %v", lang, pct, b, a.Foot)
			}
			if b.Dx() > r.s(pageFootKeyMin) {
				grew = true
			}
			for _, label := range []string{tr("ui_radar"), tr("ui_forecast"), tr("close")} {
				if need := r.width(r.faces().button, label) + b.Dy()/2; need > b.Dx() {
					t.Errorf("%q %d%%: %q needs %d, the key is %d wide", lang, pct, label, need, b.Dx())
				}
			}
			if shown := r.pageButton(b, tr("ui_forecast"), pageKeyNormal, pageInks(false)); shown != tr("ui_forecast") {
				t.Errorf("%q %d%%: the key says %q for %q", lang, pct, shown, tr("ui_forecast"))
			}
			if got := drawnBox(img, b.Inset(-r.s(8)), pageInks(false).Ground); got.Empty() || !boxNear(got, b, 1) {
				t.Errorf("%q %d%%: the key is drawn in %v, the tap finds %v", lang, pct, got, b)
			}
		}
	}
	_ = config.Set().Screen().Language("")
	_ = config.Set().Screen().TextSize(0)
	if !grew {
		t.Error("no label made the key wider than its least")
	}
}
