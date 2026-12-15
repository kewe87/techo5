//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
)

// The forecast page in the layout "command" (draft C): today in the column on the
// left (the icon, the reading, the words, the day's high and low, the rain), the next five days as rows on
// the board, each with a bar for its range of temperature on one scale for all five, and the key for the
// rain map in the foot. What it says comes from the same places the page of the other layouts has it from
// (weatherNow, conditionWords, weatherRain, the forecast of the scene); it adds nothing to fetch.
//
// Drawn by pageWeatherDraw, which weatherPage branches to in the layout "command". The column's blocks are
// named in skinpack.PageBlocks["weather"] ("now", "temp", "condition", "range", "rain", "warnings"), so a pack
// may order them or leave some out; the warnings are never left out. The places for animations are
// "weather.now" (the icon in the column) and "weather.day.1" to "weather.day.5" (the icons of the rows).

// pageDay is one row of the board: a day of the forecast as it is written, and what the bar needs of it.
type pageDay struct {
	Name     string  // "Di", or "+1" where the forecast gives no date
	Cond     string  // Home Assistant's condition, "" for none
	LowText  string  // "-3°"; "–" where the forecast does not give it
	HighText string  // "7°"
	Lo, Hi   float64 // the temperatures, valid with HasLo, HasHi
	HasLo    bool
	HasHi    bool
	Rain     string // "60%", "" where the forecast does not say
}

// pageToday is the column: what holds now.
type pageToday struct {
	Cond  string // the sky now, "" for none
	Temp  string // the reading ("7°"), "" when there is none to show
	Words string // the condition in the screen's language
	Range string // "8° / 2°"
	Rain  string // "Rain 60%"
}

// pageForecast is everything the page shows, in the words and numbers it shows them in.
type pageForecast struct {
	Today  pageToday
	Days   []pageDay // the next days, at most five
	Nodata bool      // there is no forecast: the board says so
}

// pageKnown is whether a temperature from a forecast can be written: the forecast gave it and it is a
// number a person could read off a thermometer.
func pageKnown(has bool, v float64) bool { return has && !math.IsNaN(v) && math.Abs(v) < 1000 }

// pageDeg is a temperature as the page writes it: whole degrees, never "-0".
func pageDeg(v float64) string { return strconv.Itoa(int(math.Round(v))) + "°" }

// pageDash stands where a number is not known.
const pageDash = "–"

// pageForecastOf is the page's content for the scene: the reading (or today's high where there is no
// reading), the day's range and rain, and the next days. Nothing is invented: what is not given is left out
// or, in a row, shown as a dash.
func pageForecastOf(s scene) pageForecast {
	days := s.forecast
	f := pageForecast{}
	cond := weatherNow(s.weather, days, s.now)
	f.Today.Cond = cond
	if cond != "" {
		f.Today.Words = conditionWords(cond)
	}
	f.Today.Temp = s.weather.Temp
	if len(days) > 0 {
		t := days[0]
		hi, lo := pageKnown(t.HasHigh, t.High), pageKnown(t.HasLow, t.Low)
		if f.Today.Temp == "" && hi {
			f.Today.Temp = pageDeg(t.High)
		}
		switch {
		case hi && lo:
			f.Today.Range = pageDeg(t.High) + " / " + pageDeg(t.Low)
		case hi:
			f.Today.Range = pageDeg(t.High)
		case lo:
			f.Today.Range = pageDeg(t.Low)
		}
		if t.Rain >= 0 {
			f.Today.Rain = weatherRain(t.Rain)
		}
	}
	if len(days) > 1 {
		for i, d := range days[1:min(len(days), 6)] {
			v := pageDay{Name: locale.ShortWeekday(d.When, screenLang()), Cond: d.Condition, LowText: pageDash, HighText: pageDash}
			if d.When.IsZero() {
				v.Name = "+" + strconv.Itoa(i+1)
			}
			if v.HasHi = pageKnown(d.HasHigh, d.High); v.HasHi {
				v.Hi, v.HighText = d.High, pageDeg(d.High)
			}
			if v.HasLo = pageKnown(d.HasLow, d.Low); v.HasLo {
				v.Lo, v.LowText = d.Low, pageDeg(d.Low)
			}
			if d.Rain >= 0 {
				v.Rain = strconv.Itoa(d.Rain) + "%"
			}
			f.Days = append(f.Days, v)
		}
	}
	f.Nodata = len(days) == 0
	return f
}

// pageScaleOf is the one scale of the five bars: from the lowest to the highest temperature of the days
// that give one, a little beyond each, and never narrower than a few degrees, so that five days of one range
// still fill the track, and a single degree is not a long bar.
func pageScaleOf(days []pageDay) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, d := range days {
		if d.HasLo {
			lo, hi = min(lo, d.Lo), max(hi, d.Lo)
		}
		if d.HasHi {
			lo, hi = min(lo, d.Hi), max(hi, d.Hi)
		}
	}
	if lo > hi {
		return 0, 0, false
	}
	pad := max(1, (hi-lo)/10)
	return lo - pad, hi + pad, true
}

// pageStepOf is a row's temperature as a place on the track from 0 to 1.
func pageStepOf(v, lo, hi float64) float64 { return max(0, min(1, (v-lo)/(hi-lo))) }

// ---- the row's geometry

// pageRowFaces are the faces a row is written in, at one step of shrinking.
type pageRowFaces struct{ name, low, high, rain font.Face }

// pageShrinkSteps are the sizes a text is tried at, in percent, before it is cut: the page asks the faces
// for what fits and only cuts what is still too wide at the last.
var pageShrinkSteps = [...]int{100, 90, 80, 70}

// pageFaceAt is the face of units size, bold or not, shrunk to pct percent, in the screen font at the text
// size in force.
func (r *renderer) pageFaceAt(bold bool, units, pct int) font.Face {
	return r.styleFace(bold, max(units*pct/100, 1))
}

// pageRowCols are where the row's parts stand on this board, in pixels: every text in a column of its own,
// at least as wide as its widest text, so that nothing can run into its neighbor whatever the numbers are
// (a day of 104°, of -12°, or none at all).
type pageRowCols struct {
	NameL        int // the day's name starts here
	IconCX       int // the icon's middle
	IconW, IconH int // the icon's box
	LowR         int // the low ends here
	TrackL       int // the track
	TrackR       int
	HighR        int // the high ends here
	RainR        int // the rain ends here
	Faces        pageRowFaces
	Fits         bool // the track is wide enough at this step
}

// pageRowColsAt lays the columns of rows in in, in the faces of one step. The units are the draft's, so at
// 100% and with ordinary numbers every column is where the draft has it.
func (r *renderer) pageRowColsAt(in image.Rectangle, days []pageDay, pct int) pageRowCols {
	f := pageRowFaces{r.pageFaceAt(true, 27, pct), r.pageFaceAt(false, 24, pct), r.pageFaceAt(true, 27, pct), r.pageFaceAt(false, 24, pct)}
	widest := func(face font.Face, text func(pageDay) string) int {
		w := 0
		for _, d := range days {
			w = max(w, r.width(face, text(d)))
		}
		return w
	}
	nameW := widest(f.name, func(d pageDay) string { return d.Name })
	lowW := widest(f.low, func(d pageDay) string { return d.LowText })
	highW := widest(f.high, func(d pageDay) string { return d.HighText })
	rainW := widest(f.rain, func(d pageDay) string { return d.Rain })

	c := pageRowCols{Faces: f, IconW: r.s(64), IconH: r.s(66)}
	c.NameL = in.Min.X + r.s(11)
	c.IconCX = max(in.Min.X+r.s(101), c.NameL+nameW+r.s(14)+c.IconW/2)
	c.LowR = max(in.Min.X+r.s(200), c.IconCX+c.IconW/2+r.s(10)+lowW)
	c.TrackL = c.LowR + r.s(21)
	c.RainR = in.Max.X - r.s(4)
	c.HighR = in.Min.X + r.s(535)
	if rainW == 0 {
		c.HighR = c.RainR
	} else {
		c.HighR = min(c.HighR, c.RainR-rainW-r.s(28))
	}
	c.TrackR = min(c.HighR-highW-r.s(25), in.Min.X+r.s(476))
	c.Fits = c.TrackR-c.TrackL >= r.s(90)
	return c
}

// pageRowColsFor is the columns at the first step of shrinking where the track is wide enough, or at the
// last step where none is.
func (r *renderer) pageRowColsFor(in image.Rectangle, days []pageDay) pageRowCols {
	var c pageRowCols
	for _, pct := range pageShrinkSteps {
		if c = r.pageRowColsAt(in, days, pct); c.Fits {
			break
		}
	}
	return c
}

// pageRowsOf is where the rows of the board are: five of the height there is, from a little under the board's
// top. Fewer days leave the rows they have where they are.
func (r *renderer) pageRowsOf(board image.Rectangle) (top, rowH int) {
	top = board.Min.Y + r.s(4)
	return top, (board.Dy() - r.s(8)) / 5
}

// ---- the icons

// pageIconBox is where weatherIcon's ink lies, as fractions of the size it is given, around the point it is
// given: left, right, top, bottom. The icons are not alike in how far they reach (a sun's rays, a storm's
// bolt), and the page puts each in a box by what it covers, not by the point it is drawn round.
// TestPageIconBoxesAreTheIcons keeps the table to what is drawn.
var pageIconBox = map[string][4]float64{
	"sunny":                {-0.475, 0.478, -0.475, 0.478},
	"clear-night":          {-0.25, 0.238, -0.25, 0.253},
	"partlycloudy":         {-0.475, 0.375, -0.475, 0.293},
	home.PartlyCloudyNight: {-0.365, 0.375, -0.365, 0.293},
	"cloudy":               {-0.415, 0.388, -0.223, 0.308},
	"rainy":                {-0.333, 0.31, -0.253, 0.353},
	"pouring":              {-0.333, 0.31, -0.253, 0.353},
	"lightning":            {-0.333, 0.31, -0.253, 0.735},
	"lightning-rainy":      {-0.333, 0.443, -0.253, 0.735},
	"snowy":                {-0.333, 0.323, -0.253, 0.388},
	"snowy-rainy":          {-0.333, 0.38, -0.253, 0.388},
	"fog":                  {-0.528, 0.53, -0.358, 0.365},
	"hail":                 {-0.333, 0.323, -0.253, 0.388},
	"windy":                {-0.313, 0.563, -0.233, 0.415},
	"windy-variant":        {-0.313, 0.563, -0.233, 0.415},
	"exceptional":          {-0.25, 0.253, -0.25, 0.253},
}

// pageIcon draws the icon of cond as large as box lets it be, in box's middle. At night what the icon
// draws is taken to the night's tone (nothing on the page is brighter than the night red).
func (r *renderer) pageIcon(cond string, box image.Rectangle, night bool) {
	b, ok := pageIconBox[cond]
	if !ok {
		b = pageIconBox["cloudy"] // weatherIcon's own default
	}
	w := min(float64(box.Dx()-2)/(b[1]-b[0]), float64(box.Dy()-2)/(b[3]-b[2])) // a pixel to spare for the soft edge
	cx := float64(box.Min.X+box.Max.X)/2 - (b[0]+b[1])/2*w
	cy := float64(box.Min.Y+box.Max.Y)/2 - (b[2]+b[3])/2*w
	var before *image.RGBA
	area := box.Inset(-r.s(8)).Intersect(r.dst.Rect)
	if night && !r.over.record {
		before = image.NewRGBA(area)
		draw.Draw(before, area, r.dst, area.Min, draw.Src)
	}
	r.weatherIcon(cond, int(math.Round(cx)), int(math.Round(cy)), int(math.Round(w)))
	if before == nil {
		return
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if c := r.dst.RGBAAt(x, y); c != before.RGBAAt(x, y) {
				r.dst.SetRGBA(x, y, nightTone(c))
			}
		}
	}
}

// ---- the column

// pageBigFace is the face of the reading: the largest of a few sizes that the column holds the text in, not
// larger than the 125% the other large faces stop at.
func (r *renderer) pageBigFace(text string, w int) font.Face {
	var f font.Face
	for _, units := range []int{102, 90, 78, 66, 54, 45, 36, 30} {
		if r.atTextSize(r.s(units)) > r.s(102)*headlineMost/100 {
			continue
		}
		if f = r.styleFace(true, units); r.width(f, text) <= w {
			break
		}
	}
	return f
}

// pageWordSteps are the sizes a text of the column (a word like "Thunderstorm" that cannot be broken) is tried
// at before it is cut: down to 60%.
var pageWordSteps = [...]int{100, 90, 80, 70, 60}

// pageWordsFace is the face of a text of units size that is shrunk, to 60% of it at the most, until the text
// fits in w in at most lines lines with no word cut; at the last step it is the face the text is then cut in.
func (r *renderer) pageWordsFace(bold bool, units int, text string, w, lines int) font.Face {
	var f font.Face
	for _, pct := range pageWordSteps {
		f = r.pageFaceAt(bold, units, pct)
		got := r.wrap(f, text, w)
		whole := len(got) <= lines
		for _, l := range got {
			whole = whole && r.width(f, l) <= w
		}
		if whole {
			break
		}
	}
	return f
}

// pageWeatherLines is a text of the column set in face f: its lines, the pitch between their baselines (a
// little over the size, as the draft spaces them), and the height from the top of the first line's capitals
// to the last baseline.
func (r *renderer) pageWeatherLines(f font.Face, text string, w, most int) (lines []string, pitch, height int) {
	lines = r.pageLines(f, text, w, most)
	c := capHeight(f)
	pitch = c * 8 / 5
	return lines, pitch, c + max(len(lines)-1, 0)*pitch
}

// pageWeatherBlocks are the column's blocks for what holds today. The heights are of the capitals and the
// lines, with the draft's spaces between them added: the frame leaves a gap of its own, and the draft's is a
// little more under the reading and the words.
func pageWeatherBlocks(t pageToday, alerts []home.Alert, night bool) []pageBlock {
	var blocks []pageBlock
	blocks = append(blocks, pageBlock{
		Name: "now", Weight: 7,
		Height: func(r *renderer, w int) int {
			if t.Cond == "" {
				return 0
			}
			return r.s(92)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			sq := image.Rect(at.Min.X, at.Min.Y, min(at.Min.X+pg.r.s(112), at.Max.X), at.Max.Y)
			pg.Slot("weather.now", sq)
			pg.r.pageIcon(t.Cond, sq, night)
		},
	}, pageBlock{
		Name: "temp", Weight: 9,
		Height: func(r *renderer, w int) int {
			if t.Temp == "" {
				return 0
			}
			return capHeight(r.pageBigFace(t.Temp, w)) + r.s(12)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			f := pg.r.pageBigFace(t.Temp, at.Dx())
			pg.r.text(f, pg.r.pageFit(f, t.Temp, at.Dx()), at.Min.X, at.Min.Y+capHeight(f), pg.In.Hot)
		},
	}, pageTextBlockOf("condition", 8, inkWarm, 27, 2, t.Words, 15), pageTextBlockOf("range", 5, inkDim, 24, 1, t.Range, 2),
		pageTextBlockOf("rain", 4, inkAccent, 24, 1, t.Rain, 0))

	if len(alerts) > 0 {
		kinds := alertKinds(alerts)
		a := alerts[0]
		more := len(kinds) - 1
		// The warning is the most severe kind's name in its color, in the chip the rain map has too, with the
		// number of the others in a badge that is never left out: it is what the column is not to lose, so it
		// is the other blocks that give way.
		blocks = append(blocks, pageBlock{
			Name: "warnings", Weight: 10, Keep: true,
			Height: func(r *renderer, w int) int { return r.pageChipH() },
			Draw: func(pg *pageBuilder, at image.Rectangle) {
				r := pg.r
				r.pageChip(at, r.pageChipFace(r.pageChipRoom(at.Dx(), more), a.Event), a.Event, more, pageChipInks(a.Color, pg.In, night))
			},
		})
	}
	return blocks
}

// pageTextBlockOf is a block of text of the column: units tall in the face it is shrunk to, in the color of
// role, at most lines lines, and extra units of room under it. Without text it has no height.
func pageTextBlockOf(name string, weight int, role pageRole, units, lines int, text string, extra int) pageBlock {
	return pageBlock{
		Name: name, Weight: weight,
		Height: func(r *renderer, w int) int {
			if text == "" {
				return 0
			}
			_, _, h := r.pageWeatherLines(r.pageWordsFace(false, units, text, w, lines), text, w, lines)
			return h + r.s(extra)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			f := r.pageWordsFace(false, units, text, at.Dx(), lines)
			got, pitch, _ := r.pageWeatherLines(f, text, at.Dx(), lines)
			for i, l := range got {
				r.text(f, l, at.Min.X, at.Min.Y+capHeight(f)+i*pitch, pg.In.of(role))
			}
		},
	}
}

// ---- the board

// pageBar fills b, a bar as round at its ends as it is tall, the color at each place along it what at gives,
// the edge smoothed.
func (r *renderer) pageBar(b image.Rectangle, at func(x int) color.RGBA) {
	if b.Empty() || r.over.record {
		return
	}
	rad := float64(b.Dy()) / 2
	cy := float64(b.Min.Y+b.Max.Y) / 2
	l, rt := float64(b.Min.X)+rad, float64(b.Max.X)-rad
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px := float64(x) + 0.5
			dx := max(l-px, px-rt, 0)
			d := math.Hypot(dx, float64(y)+0.5-cy) - rad
			r.blendAt(x, y, at(x), max(0, min(1, 0.5-d)))
		}
	}
}

// pageWeatherBoard draws the rows of the next days in the board.
func (r *renderer) pageWeatherBoard(pg *pageBuilder, f pageForecast, night bool) {
	in := pg.F.Inner
	top, rowH := r.pageRowsOf(pg.F.Board)
	rows := image.Rect(in.Min.X, top, in.Max.X, top+5*rowH)
	if f.Nodata {
		// Nothing to show: the board says why, as the page of the other layouts does.
		face := r.pageFaceAt(false, 24, 100)
		for i, line := range r.pageLines(face, tr("ui_weather_no_forecast"), in.Dx()-r.s(24), 4) {
			r.text(face, line, in.Min.X+r.s(11), in.Min.Y+r.s(30)+capHeight(face)+i*capHeight(face)*8/5, pg.In.Dim)
		}
		return
	}
	cols := r.pageRowColsFor(in, f.Days)
	lo, hi, scaled := pageScaleOf(f.Days)
	trackW := float64(cols.TrackR - cols.TrackL)
	along := func(v float64) int { return cols.TrackL + int(math.Round(pageStepOf(v, lo, hi)*trackW)) }
	gradient := func(x int) color.RGBA {
		return lerp(pg.In.Accent, pg.In.Warm, max(0, min(1, (float64(x)+0.5-float64(cols.TrackL))/trackW)))
	}
	bar, thin := r.s(9), r.s(9)/2
	for i, d := range f.Days {
		row := image.Rect(rows.Min.X, rows.Min.Y+i*rowH, rows.Max.X, rows.Min.Y+(i+1)*rowH)
		if i > 0 {
			r.pageFill(image.Rect(row.Min.X, row.Min.Y, row.Max.X, row.Min.Y+max(1, r.s(3)/2)), pg.In.Faint, 1)
		}
		cy := row.Min.Y + rowH/2
		base := func(face font.Face) int { return cy + capHeight(face)/2 }
		fc := cols.Faces
		r.text(fc.name, r.pageFit(fc.name, d.Name, cols.IconCX-cols.IconW/2-cols.NameL), cols.NameL, base(fc.name), pg.In.Hot)

		icon := image.Rect(cols.IconCX-cols.IconW/2, cy-cols.IconH/2, cols.IconCX+cols.IconW/2, cy+cols.IconH/2)
		pg.Slot("weather.day."+strconv.Itoa(i+1), icon)
		if d.Cond != "" {
			r.pageIcon(d.Cond, icon, night)
		}

		r.text(fc.low, d.LowText, cols.LowR-r.width(fc.low, d.LowText), base(fc.low), pg.In.Dim)
		track := image.Rect(cols.TrackL, cy-thin/2, cols.TrackR, cy-thin/2+thin)
		r.pageBar(track, func(int) color.RGBA { return pg.In.Faint })
		if scaled && (d.HasLo || d.HasHi) {
			from, to := d.Lo, d.Hi
			if !d.HasLo {
				from = d.Hi
			}
			if !d.HasHi {
				to = d.Lo
			}
			x0, x1 := along(from), along(to)
			if x1-x0 < bar { // a day of one temperature is a dot, not a line of no length
				mid := (x0 + x1) / 2
				x0, x1 = mid-bar/2, mid-bar/2+bar
			}
			r.pageBar(image.Rect(x0, cy-bar/2, x1, cy-bar/2+bar), gradient)
		}
		hot := pg.In.Hot
		if d.HighText == pageDash {
			hot = pg.In.Dim
		}
		r.text(fc.high, d.HighText, cols.HighR-r.width(fc.high, d.HighText), base(fc.high), hot)
		if d.Rain != "" {
			r.text(fc.rain, d.Rain, cols.RainR-r.width(fc.rain, d.Rain), base(fc.rain), pg.In.Accent)
		}
	}
}

// ---- the page

// pageWeatherDraw draws the forecast in the layout "command" into the canvas, ground and all: the head, the
// column of today, the board of the next days, the key for the rain map. The page the kept copy
// (weatherPageKept) holds; the key's pressed state is drawn over it (pageWeatherPress).
func (r *renderer) pageWeatherDraw(s scene) {
	night := nightNow(s.now)
	pg := newPageBuilder(r, pageWide, true, night)
	if night {
		fillCanvas(r.dst, pg.In.Ground)
	}
	f := pageForecastOf(s)

	pg.Head(tr("weather"))
	pg.Clock(clockText(s.now))

	pg.Column("weather", pageWeatherBlocks(f.Today, s.alerts.Here, night))
	// The board stands with any number of days, from none to five: the days there are are its rows from the
	// top, and a short forecast leaves no hole where the board would be.
	pg.Frame()
	r.pageWeatherBoard(pg, f, night)
	r.pageButton(r.weatherButton(), tr("ui_radar"), pageKeyNormal, pg.In)
	pg.Done()
}

// pageWeatherPress shows the key under the finger: the kept copy of the page has it as it stands, and a press
// on it is drawn over the copy, as the tap finds it (the button's own rectangle).
func (r *renderer) pageWeatherPress(s scene) {
	if !r.press.on || r.press.shown || !commandOn() || !r.press.at.In(r.weatherButton()) {
		return
	}
	r.pageWeatherKeyDown(s)
	r.press.shown = true
}

// pageWeatherKeyDown draws the key pressed, over the ground it stands on.
func (r *renderer) pageWeatherKeyDown(s scene) {
	in := pageInks(nightNow(s.now))
	b := r.weatherButton()
	r.pageFill(b.Inset(-1), in.Ground, 1)
	r.pageButton(b, tr("ui_radar"), pageKeyDown, in)
}

// pageWeatherSlotsKnown is whether the kept copy of the page may be shown as it is: the renderer still has the
// places the page named (a frame of another page since then has taken them: the page is then drawn again), or
// the page has none.
func (r *renderer) pageWeatherSlotsKnown(s scene, cond string, command bool) bool {
	if !command || cond == "" && len(s.forecast) < 2 {
		return true
	}
	r.pagePlaces.mu.Lock()
	defer r.pagePlaces.mu.Unlock()
	for _, sl := range r.pagePlaces.seen {
		if strings.HasPrefix(sl.Name, "weather.") {
			return true
		}
	}
	return false
}

// pageWeatherSig is what the command layout's page shows that the kept copy's key does not have: whether it
// is night, the skin (the pack's colors and its blocks), and the alerts in force with their colors. A number,
// so a frame that is kept allocates nothing to compare it.
func pageWeatherSig(s scene, command bool) uint64 {
	if !command {
		return 0
	}
	h := uint64(14695981039346656037)
	mix := func(v string) {
		for i := 0; i < len(v); i++ {
			h = (h ^ uint64(v[i])) * 1099511628211
		}
		h = (h ^ 0xff) * 1099511628211
	}
	if nightNow(s.now) {
		mix("night")
	}
	mix(skin())
	for _, a := range s.alerts.Here {
		mix(a.Event)
		h = (h ^ uint64(a.Color.R)<<16 ^ uint64(a.Color.G)<<8 ^ uint64(a.Color.B)) * 1099511628211
	}
	return h | 1
}
