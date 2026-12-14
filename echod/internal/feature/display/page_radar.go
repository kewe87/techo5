//go:build !dot && !spot

package display

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math"
	"regexp"
	"strings"
	"time"
	"weak"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The rain map in the layout "command": in the column the time
// of the picture, the legend in the rain map's own colors and the warnings; on the board the whole map,
// reduced, with home, the towns and the warnings' shapes carried over to the same places; under the board
// the credit, the note, the loop and the key to the forecast. While the map is not there, or cannot be, the
// column says so and the board is empty.
//
// The map is reduced once per picture and held (radarSmallCache), not on every frame of the loop: the Echo
// pays for every scaling. What is held is only what the board shows, and it is let go when the loop's pictures
// change and when the page is left (render.go).

// radarFit is how the whole picture w by h lies on the board: the part of it the board shows (Src, the
// whole width and the rows around its middle that fit: a little over 20 px of the 800 are left off
// together, top and bottom) and the board (Dst). Everything that stands on the map goes through at.
type radarFit struct {
	Src image.Rectangle // in the picture's own pixels
	Dst image.Rectangle // on the screen: the board
}

// radarFitFor is the fit of a picture w by h on board: as large as lets it cover the board, its middle on the
// board's.
func radarFitFor(board image.Rectangle, w, h int) radarFit {
	if w <= 0 || h <= 0 || board.Empty() {
		return radarFit{Dst: board}
	}
	k := max(float64(board.Dx())/float64(w), float64(board.Dy())/float64(h))
	sw := min(w, int(math.Round(float64(board.Dx())/k)))
	sh := min(h, int(math.Round(float64(board.Dy())/k)))
	x0, y0 := (w-sw)/2, (h-sh)/2
	return radarFit{Src: image.Rect(x0, y0, x0+sw, y0+sh), Dst: board}
}

// factor is how much smaller the map is on the board than on the picture.
func (f radarFit) factor() float64 {
	if f.Src.Dx() == 0 {
		return 1
	}
	return float64(f.Dst.Dx()) / float64(f.Src.Dx())
}

// at is where the point p of the picture is on the screen.
func (f radarFit) at(p image.Point) image.Point {
	k := f.factor()
	return image.Pt(
		f.Dst.Min.X+int(math.Round(float64(p.X-f.Src.Min.X)*k)),
		f.Dst.Min.Y+int(math.Round(float64(p.Y-f.Src.Min.Y)*k)))
}

// off is the shift alertShapes is given with the factor so that its (x-off)*factor, cut to a whole pixel,
// is the point's place on the screen: half a pixel more than at says, for the cutting.
func (f radarFit) off() image.Point {
	k := f.factor()
	return image.Pt(
		int(math.Round(float64(f.Src.Min.X)-(float64(f.Dst.Min.X)+0.5)/k)),
		int(math.Round(float64(f.Src.Min.Y)-(float64(f.Dst.Min.Y)+0.5)/k)))
}

// radarSmallMax is how many reduced pictures are held at most: the loop has fewer, and a view with more
// keeps the newest.
const radarSmallMax = 8

// radarSmallCache holds the pictures of the loop reduced for the board, each made once.
//
// By night the pictures held are the night's: each reduced and taken to the night's tone once, so the loop does not
// do that again on every frame. A change between day and night lets them go and makes them again.
type radarSmallCache struct {
	fit     radarFit
	night   bool
	entries []radarSmall
	made    int // how many pictures have been reduced so far (a test counts them)
}

// radarSmall is one reduced picture and the picture it is the reduction of. The picture is named by a weak
// pointer, so holding the reduction does not hold the 4 MB picture it came from once the loop has let it go.
type radarSmall struct {
	src weak.Pointer[image.RGBA]
	at  time.Time
	img *image.RGBA
}

// get is the reduction of frames[i] for fit: held from before, or made now. The pictures that are no longer
// in the loop are let go first, and the whole cache when the fit is another (a larger text, a new board).
func (c *radarSmallCache) get(frames []home.RadarFrame, i int, fit radarFit, night bool) *image.RGBA {
	if c.fit != fit || c.night != night {
		c.release()
		c.fit, c.night = fit, night
	}
	keep := c.entries[:0]
	for _, e := range c.entries {
		for _, f := range frames {
			if e.src == weak.Make(f.Image) && e.at.Equal(f.At) {
				keep = append(keep, e)
				break
			}
		}
	}
	clear(c.entries[len(keep):])
	c.entries = keep
	f := frames[i]
	src := weak.Make(f.Image)
	for _, e := range c.entries {
		if e.src == src && e.at.Equal(f.At) {
			return e.img
		}
	}
	img := radarReduce(f.Image, fit)
	if night {
		radarNightMap(img)
	}
	c.made++
	if len(c.entries) >= radarSmallMax {
		copy(c.entries, c.entries[1:])
		c.entries[len(c.entries)-1] = radarSmall{}
		c.entries = c.entries[:len(c.entries)-1]
	}
	c.entries = append(c.entries, radarSmall{src: src, at: f.At, img: img})
	return img
}

// release lets go of everything held.
func (c *radarSmallCache) release() {
	clear(c.entries)
	c.entries = nil
	c.fit, c.night = radarFit{}, false
}

// radarReduce is the part of src that fit says, reduced to the size of the board.
func radarReduce(src *image.RGBA, fit radarFit) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, fit.Dst.Dx(), fit.Dst.Dy()))
	xdraw.ApproxBiLinear.Scale(out, out.Rect, src, fit.Src.Add(src.Rect.Min), draw.Src, nil)
	return out
}

// radarFrameIndex is which of the n pictures of the loop is up at now: each past picture for a step, the
// newest for three (as radarPage plays them).
func radarFrameIndex(now time.Time, n int) int {
	cycle := int64(n+2) * radarStep.Milliseconds()
	return min(int(now.UnixMilli()%cycle/radarStep.Milliseconds()), n-1)
}

// radarLegend is the three steps of the legend: the word's key, and the rain map's own color for it. The
// colors are those of rainRamp in feature/home/radar_look.go, which paints the rain (the stops at 25, 38 and
// 50 dBZ: the soft green, the yellow, the red); a test reads them from there, so the legend is the map's.
var radarLegend = []struct {
	key string
	dBZ float32
	c   color.RGBA
}{
	{"ui_radar_rain_light", 25, color.RGBA{60, 175, 95, 255}},
	{"ui_radar_rain_moderate", 38, color.RGBA{240, 225, 60, 255}},
	{"ui_radar_rain_heavy", 50, color.RGBA{225, 45, 35, 255}},
}

// radarWord is the legend step's word in the language shown, each key a literal of its own (the tool that
// finds the keys in use reads literals only).
func radarWord(key string) string {
	switch key {
	case "ui_radar_rain_light":
		return tr("ui_radar_rain_light")
	case "ui_radar_rain_moderate":
		return tr("ui_radar_rain_moderate")
	case "ui_radar_rain_heavy":
		return tr("ui_radar_rain_heavy")
	}
	return key
}

// radarProblemClass says what kind of trouble the service's own text is about, by what such texts say, in the
// order they are asked: the service did not answer in time, it answered with an error, there was no connection.
var (
	radarSilentText  = []string{"timeout", "timed out", "deadline exceeded"}
	radarOfflineText = []string{"no such host", "connection refused", "connection reset", "unreachable", "no route", "dial tcp", "lookup ", "offline", "tls:"}
	radarErrorStatus = regexp.MustCompile(`(?:^|[\s:])[45]\d\d [A-Za-z]`)
)

// radarGone is why there is no rain map, in the screen's language: the class of what went wrong (no connection,
// the service does not answer, the service reports an error, or none of those), each with a literal key of its own.
// The text the service or the network gave is for the log (fetchRadar writes it there), not for the screen.
func radarGone(problem string) string {
	p := strings.ToLower(problem)
	has := func(words []string) bool {
		for _, w := range words {
			if strings.Contains(p, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has(radarSilentText):
		return tr("ui_radar_gone_silent")
	case radarErrorStatus.MatchString(problem) || strings.Contains(p, "not found") || strings.Contains(p, "longer than"):
		return tr("ui_radar_gone_error")
	case has(radarOfflineText):
		return tr("ui_radar_gone_offline")
	}
	return tr("ui_radar_gone_other")
}

// radarLineH is the height of one line of f, from its top to the foot of its descenders.
func radarLineH(f font.Face) int {
	m := f.Metrics()
	return m.Ascent.Ceil() + m.Descent.Ceil()
}

// radarCommand is the rain map page of the layout "command".
func (r *renderer) radarCommand(s scene) {
	night := nightNow(s.now)
	pg := newPageBuilder(r, pageWide, true, night)
	in, v := pg.In, s.radar
	fillCanvas(r.dst, in.Ground)
	pg.Head(tr("ui_radar"))
	pg.Clock(clockText(s.now)) // as bright as the forecast's

	key := r.weatherButton()
	if len(v.Frames) == 0 {
		r.radarSmall.release()
		pg.Frame()
		pg.Column("radar", []pageBlock{r.radarStateBlock(pg, v)})
		r.radarFootDraw(pg, r.radarFootPlan(pg, v, 0, key), -1, 0)
		r.radarKey(pg, key)
		pg.Done()
		return
	}

	n := len(v.Frames)
	i := radarFrameIndex(s.now, n)
	f := v.Frames[i]
	fit := radarFitFor(pg.F.Board, f.Image.Rect.Dx(), f.Image.Rect.Dy())

	// The column: the time of the picture, the legend, the warnings.
	rects, idx := []image.Rectangle(nil), []int(nil)
	label := clockText(f.At.Local())
	latest := ""
	if i == n-1 {
		latest = tr("ui_radar_latest")
	}
	pg.Column("radar", r.radarBlocks(pg, s.alerts.Here, night, label, latest, &rects, &idx))
	r.alertMu.Lock()
	r.pillsAt, r.pillsIdx = rects, idx
	r.alertMu.Unlock()

	// The board: the map (by night the night's, held), the warnings' shapes and the towns over it, taken to the
	// night's tone where they are over it; then, in the page's own inks and so not taken again, home, the note's
	// band and the corners.
	plan := r.radarFootPlan(pg, v, n, key)
	r.pageScale(pg.F.Scale, in)
	board := fit.Dst
	small := r.radarSmall.get(v.Frames, i, fit, night)
	draw.Draw(r.dst, board, small, image.Point{}, draw.Src)
	if night {
		// By night the shapes are drawn in the night's brightest red, with no dark edge: the page takes what
		// was laid over the map to the night's tone below, so the ink is the grey that toning makes that red.
		r.radarNightShapes(board, v, s.alerts.Near, fit)
	} else {
		alertShapes(r.dst.SubImage(board).(*image.RGBA), v, s.alerts.Near, fit.off(), fit.factor(), nil, &r.shapes)
	}

	arm := r.s(51) / 2
	keep := []image.Rectangle{
		image.Rect(board.Min.X, board.Min.Y, board.Min.X+arm, board.Min.Y+arm),
		image.Rect(board.Max.X-arm, board.Min.Y, board.Max.X, board.Min.Y+arm),
		image.Rect(board.Min.X, board.Max.Y-arm, board.Min.X+arm, board.Max.Y),
		image.Rect(board.Max.X-arm, board.Max.Y-arm, board.Max.X, board.Max.Y),
	}
	hp := fit.at(v.Home)
	hasHome := hp.In(board.Inset(r.s(10)))
	if hasHome {
		spot := image.Rect(hp.X-r.s(24), hp.Y-r.s(24), hp.X+r.s(24), hp.Y+r.s(24)).Intersect(board)
		pg.Slot("radar.home", spot)
		keep = append(keep, spot)
	}
	var band image.Rectangle
	var noteFace font.Face
	var noteText string
	if plan.NoteOver != "" {
		noteFace, noteText, band = r.radarNoteBand(plan.NoteOver, board)
		keep = append(keep, band)
	}
	places := make([]home.RadarPlace, 0, len(v.Places))
	for _, p := range v.Places {
		if at := fit.at(p.At); at.In(board) {
			places = append(places, home.RadarPlace{Name: p.Name, At: at, Pop: p.Pop})
		}
	}
	drawPlaces(r.dst, r.tiny, places, keep, func(b image.Rectangle) bool { return b.In(board) }, 14)
	// By day the map is in its own colors; by night what was laid over the night's map is taken to the night's.
	if night {
		r.radarNightOver(board, small)
	}
	if hasHome {
		r.radarHome(hp, in)
	}
	if !band.Empty() {
		r.radarNoteOver(pg, noteFace, noteText, band)
	}
	r.radarCorners(board, in)

	r.radarFootDraw(pg, plan, i, n)
	r.radarKey(pg, key)
	pg.Done()
}

// radarKey draws the key that turns to the forecast (or back to the rain map) in the place the tap finds
// it, and shows it pressed while a finger is on it.
func (r *renderer) radarKey(pg *pageBuilder, key image.Rectangle) {
	state := pageKeyNormal
	if r.pressed(key) {
		state = pageKeyDown
		r.press.shown = true
	}
	r.pageButton(key, tr("ui_forecast"), state, pg.In)
}

// radarStateBlock is the column while there is no picture: "being loaded", or what is the matter, in
// words that fill the column's height at most.
func (r *renderer) radarStateBlock(pg *pageBuilder, v home.RadarView) pageBlock {
	title, reason := tr("loading_the_rain_map"), ""
	if !v.Loading && v.Problem != "" {
		title, reason = strings.TrimRight(tr("no_rain_map"), ": ： "), radarGone(v.Problem) // by its class in the screen's language; the service's own words are in the log
	}
	room := pg.F.Column.Dy()
	lines := func(r *renderer, w int) (hf font.Face, head []string, wf font.Face, why []string) {
		// A single long word is made smaller, down to 60%, before it is cut.
		hf = r.pageFaceIn(pageStateSteps, title, w, 3, r.small, r.tiny)
		head = r.pageLines(hf, title, w, 3)
		wf = r.tiny
		most := max((room-len(head)*radarLineH(hf))/radarLineH(wf)-1, 0)
		if reason != "" && most > 0 {
			wf = r.pageFaceIn(pageStateSteps, reason, w, most, r.tiny)
			why = r.pageLines(wf, reason, w, most)
		}
		return hf, head, wf, why
	}
	return pageBlock{
		Name: "state", Weight: 9, Keep: true,
		Height: func(r *renderer, w int) int {
			hf, head, wf, why := lines(r, w)
			h := len(head)*radarLineH(hf) + len(why)*radarLineH(wf)
			if len(why) > 0 {
				h += r.s(10)
			}
			return min(h, room)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			hf, head, wf, why := lines(r, at.Dx())
			y := at.Min.Y
			for _, l := range head {
				r.text(hf, l, at.Min.X, y+hf.Metrics().Ascent.Ceil(), pg.In.Hot)
				y += radarLineH(hf)
			}
			y += r.s(10)
			for _, l := range why {
				r.text(wf, l, at.Min.X, y+wf.Metrics().Ascent.Ceil(), pg.In.Dim)
				y += radarLineH(wf)
			}
		},
	}
}

// radarTimeBlock is the picture's time: a word over it ("as of"), the time in the largest face that fits the
// column, and on the right of the word a mark when it is the newest picture of the loop.
func radarTimeBlock(label, value, latest string) pageBlock {
	faceFor := func(r *renderer, w int) font.Face {
		for _, f := range []font.Face{r.title, r.small} {
			if r.width(f, value) <= w {
				return f
			}
		}
		return r.pageTextFace(r.tiny, value, w, 1)
	}
	return pageBlock{
		Name: "time", Weight: 9,
		Height: func(r *renderer, w int) int {
			return radarLineH(r.tiny) + r.s(4) + radarLineH(faceFor(r, w))
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			y := at.Min.Y + r.tiny.Metrics().Ascent.Ceil()
			lf := r.pageTextFace(r.tiny, label, at.Dx(), 1)
			l := r.pageFit(lf, label, at.Dx())
			r.text(lf, l, at.Min.X, y, pg.In.Dim)
			if latest != "" {
				// In the small face, beside the word where there is room for it.
				if room := at.Dx() - r.width(lf, l) - r.s(12); room > r.width(r.micro, latest) {
					r.text(r.micro, latest, at.Max.X-r.width(r.micro, latest), y, pg.In.Accent)
				}
			}
			f := faceFor(r, at.Dx())
			y = at.Min.Y + radarLineH(r.tiny) + r.s(4) + f.Metrics().Ascent.Ceil()
			r.text(f, r.pageFit(f, value, at.Dx()), at.Min.X, y, pg.In.Hot)
		},
	}
}

// radarLegendColor is a step of the legend in the color it has on the page: by day the map's, by night the map's
// at night (radarNightColor, the same the picture goes through), so the legend is the map's by day and by night.
func radarLegendColor(c color.RGBA, night bool) color.RGBA {
	if night {
		return radarNightColor(c)
	}
	return c
}

// radarLegendBlock is the legend: a word over it, and a swatch in the map's color with its word for each step.
// Where the column is short (compact) it is one row of three fields in the three colors, each with its word.
func radarLegendBlock(night, compact bool) pageBlock {
	rowH := func(r *renderer) int { return radarLineH(r.tiny) + r.s(3) }
	if compact {
		return pageBlock{
			Name: "legend", Weight: 6, Keep: true,
			Height: func(r *renderer, w int) int { return radarLineH(r.micro) + r.s(10) },
			Draw: func(pg *pageBuilder, at image.Rectangle) {
				r := pg.r
				cell := (at.Dx() - 2*r.s(4)) / 3
				words := make([]string, len(radarLegend))
				for i, step := range radarLegend {
					words[i] = radarWord(step.key)
				}
				f := r.micro
				for _, w := range words {
					if g := r.pageFaceIn(pageStateSteps, w, cell-r.s(8), 1, r.micro); g.Metrics().Height < f.Metrics().Height {
						f = g
					}
				}
				for i, step := range radarLegend {
					b := image.Rect(at.Min.X+i*(cell+r.s(4)), at.Min.Y, at.Min.X+i*(cell+r.s(4))+cell, at.Max.Y)
					fill := radarLegendColor(step.c, night)
					ink := inkOn(fill)
					if night {
						ink = nightTone(ink)
					}
					r.pageFill(b, fill, 1)
					text := r.pageFit(f, words[i], b.Dx()-r.s(8))
					r.text(f, text, b.Min.X+(b.Dx()-r.width(f, text))/2, b.Min.Y+(b.Dy()+capHeight(f))/2, ink)
				}
			},
		}
	}
	return pageBlock{
		Name: "legend", Weight: 6, Keep: true,
		Height: func(r *renderer, w int) int { return radarLineH(r.tiny) + r.s(1) + len(radarLegend)*rowH(r) },
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			hf := r.pageTextFace(r.tiny, tr("ui_radar_rain"), at.Dx(), 1)
			r.text(hf, r.pageFit(hf, tr("ui_radar_rain"), at.Dx()), at.Min.X, at.Min.Y+r.tiny.Metrics().Ascent.Ceil(), pg.In.Dim)
			y := at.Min.Y + radarLineH(r.tiny) + r.s(1)
			sw, sh := r.s(26), r.s(15)
			for _, step := range radarLegend {
				c := radarLegendColor(step.c, night)
				mid := y + radarLineH(r.tiny)/2
				r.pageFill(image.Rect(at.Min.X, mid-sh/2, at.Min.X+sw, mid-sh/2+sh), c, 1)
				x := at.Min.X + sw + r.s(10)
				word := radarWord(step.key)
				wf := r.pageTextFace(r.tiny, word, at.Max.X-x, 1)
				r.text(wf, r.pageFit(wf, word, at.Max.X-x), x, y+r.tiny.Metrics().Ascent.Ceil(), pg.In.Hot)
				y += rowH(r)
			}
		},
	}
}

// radarWarningsBlock is a chip for each kind of warning at home, up to most of them (the same chip the forecast
// has), in the warning's color, as wide as the column; where there are more kinds than that the last chip
// carries a badge with the number of the rest, which is never left out. Each chip is the place a tap opens that
// warning's page: where it was drawn is handed back in rects and idx, as alertPills does for the old page.
func radarWarningsBlock(here []home.Alert, most int, night bool, rects *[]image.Rectangle, idx *[]int) pageBlock {
	kinds := alertKinds(here)
	more := 0
	if len(kinds) > most {
		kinds, more = kinds[:most], len(kinds)-most
	}
	badge := func(i int) int { // the badge is on the last chip only
		if i == len(kinds)-1 {
			return more
		}
		return 0
	}
	gap := func(r *renderer) int { return r.s(6) }
	return pageBlock{
		Name: "warnings", Weight: 8, Keep: true,
		Height: func(r *renderer, w int) int {
			if len(kinds) == 0 {
				return 0
			}
			return len(kinds)*r.pageChipH() + (len(kinds)-1)*gap(r)
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			y := at.Min.Y
			f := r.tiny // one face for all the chips: the smallest any of them needs (pageChipFace)
			for i, k := range kinds {
				if g := r.pageChipFace(r.pageChipRoom(at.Dx(), badge(i)), k.event); g.Metrics().Height < f.Metrics().Height {
					f = g
				}
			}
			for i, k := range kinds {
				b := image.Rect(at.Min.X, y, at.Max.X, y+r.pageChipH())
				r.pageChip(b, f, k.event, badge(i), pageChipInks(k.color, pg.In, night))
				*rects, *idx = append(*rects, b), append(*idx, k.idx)
				y += r.pageChipH() + gap(r)
			}
		},
	}
}

// radarBlocks are the column's blocks as the column is tall: the time of the picture, the legend and the warnings;
// where they do not all fit, the warnings are condensed to one chip with the badge of the rest, then the legend to
// one row, and then the time is what gives way: the legend, in the map's colors, is always there.
func (r *renderer) radarBlocks(pg *pageBuilder, here []home.Alert, night bool, label, latest string, rects *[]image.Rectangle, idx *[]int) []pageBlock {
	clock := radarTimeBlock(tr("ui_radar_asof"), label, latest)
	w, room, gap := pg.F.Column.Dx(), pg.F.Column.Dy(), r.s(14)
	tall := func(blocks ...pageBlock) bool {
		total, n := 0, 0
		for _, b := range blocks {
			if h := b.Height(r, w); h > 0 {
				total += h
				n++
			}
		}
		return total+max(n-1, 0)*gap <= room
	}
	var blocks []pageBlock
	for _, try := range []struct {
		warn    int
		compact bool
	}{{3, false}, {1, false}, {1, true}} {
		*rects, *idx = nil, nil
		blocks = []pageBlock{clock, radarLegendBlock(night, try.compact), radarWarningsBlock(here, try.warn, night, rects, idx)}
		if tall(blocks...) {
			return blocks
		}
	}
	// The time gives way, by its weight; the legend and the warnings are Keep.
	return blocks
}

// radarFootPlan is what goes under the board, laid out: the credit (which is always shown, whole), the note
// on why the source is not the one chosen, and the loop. They stand left of the key, in the foot. Where the
// foot has no line left for the note it goes over the bottom of the map instead: it is not left out.
type radarFootPlan struct {
	Area     image.Rectangle // the foot, less the key
	Face     font.Face
	Step     int      // from one line to the next
	Top      int      // where the first line begins
	Note     string   // in the foot
	NoteOver string   // over the map
	Credit   []string // the lines of it
	Bars     image.Rectangle
}

func (r *renderer) radarFootPlan(pg *pageBuilder, v home.RadarView, n int, key image.Rectangle) radarFootPlan {
	foot := pg.F.Foot
	area := image.Rect(foot.Min.X, foot.Min.Y, max(key.Min.X-r.s(16), foot.Min.X+r.s(40)), foot.Max.Y)
	// One face for the foot's lines: the largest, down to 70%, in which the credit is in two lines at most
	// (broken only between its entries) and the note in one; only past that are they cut.
	face := r.pageShrink(r.micro, func(g font.Face) bool {
		lines := radarCreditLines(r, g, v.Credit, area.Dx())
		if len(lines) > 2 || v.Note != "" && r.width(g, v.Note) > area.Dx() {
			return false
		}
		for _, l := range lines {
			if r.width(g, l) > area.Dx() {
				return false
			}
		}
		return true
	})
	p := radarFootPlan{Area: area, Face: face, Step: face.Metrics().Height.Ceil(), Top: area.Min.Y}
	// The loop's bars stand at one place, the foot's bottom, whatever the lines above them are.
	barsH := 0
	if n > 1 {
		barsH = r.s(6) + r.s(6)
		p.Bars = image.Rect(area.Min.X, area.Max.Y-r.s(6), area.Max.X, area.Max.Y)
	}
	lines := max((area.Dy()-barsH)/p.Step, 1)
	if v.Credit != "" {
		p.Credit = radarCreditLines(r, p.Face, v.Credit, area.Dx())
		if m := min(lines, 3); len(p.Credit) > m {
			p.Credit = append(p.Credit[:m-1], strings.Join(p.Credit[m-1:], " · "))
		}
	}
	if v.Note != "" {
		if len(p.Credit) < lines {
			p.Note = r.pageFit(p.Face, v.Note, area.Dx())
		} else {
			p.NoteOver = v.Note
		}
	}
	return p
}

// radarCreditLines is the credit in lines no wider than w in face f, broken only between its entries (the
// parts that a "·" sets apart: a name is not split), each line as many entries as hold. A credit of one entry is
// broken at its words.
func radarCreditLines(r *renderer, f font.Face, credit string, w int) []string {
	var entries []string
	for _, e := range strings.Split(credit, "·") {
		if e = strings.TrimSpace(e); e != "" {
			entries = append(entries, e)
		}
	}
	if len(entries) < 2 {
		return r.wrap(f, strings.TrimSpace(credit), w)
	}
	var lines []string
	cur := ""
	for _, e := range entries {
		next := e
		if cur != "" {
			next = cur + " · " + e
		}
		if cur != "" && r.width(f, next) > w {
			lines, cur = append(lines, cur), e
			continue
		}
		cur = next
	}
	return append(lines, cur)
}

// radarFootDraw writes the foot as it was planned: the note, the credit, and the loop with picture i of n lit.
func (r *renderer) radarFootDraw(pg *pageBuilder, p radarFootPlan, i, n int) {
	in := pg.In
	asc := p.Face.Metrics().Ascent.Ceil()
	y := p.Top
	if p.Note != "" {
		r.text(p.Face, p.Note, p.Area.Min.X, y+asc, in.Alert)
		y += p.Step
	}
	for _, l := range p.Credit {
		r.text(p.Face, r.pageFit(p.Face, l, p.Area.Dx()), p.Area.Min.X, y+asc, in.Dim)
		y += p.Step
	}
	if p.Bars.Empty() || n < 2 {
		return
	}
	gap := r.s(5)
	w := min(p.Bars.Dx(), n*r.s(64))
	seg := (w - (n-1)*gap) / n
	for k := 0; k < n; k++ {
		c, a := in.Line, 0.8
		if k == i {
			c, a = in.Accent, 1
		}
		x := p.Bars.Min.X + k*(seg+gap)
		r.pageFill(image.Rect(x, p.Bars.Min.Y, x+seg, p.Bars.Max.Y), c, a)
	}
}

// radarNoteBand is where the note stands over the bottom of the map, in what face and cut to what: it draws nothing
// (the places are kept off it first), radarNoteOver does, after the map is in its tone.
func (r *renderer) radarNoteBand(note string, board image.Rectangle) (f font.Face, text string, band image.Rectangle) {
	pad := r.s(8)
	f = r.pageTextFace(r.micro, note, board.Dx()-2*pad, 1)
	text = r.pageFit(f, note, board.Dx()-2*pad)
	band = image.Rect(board.Min.X, board.Max.Y-radarLineH(f)-2*pad, board.Min.X+r.width(f, text)+2*pad, board.Max.Y)
	return f, text, band
}

// radarNoteOver writes the note on its dark band, in the page's own ink (by night the brightest).
func (r *renderer) radarNoteOver(pg *pageBuilder, f font.Face, text string, band image.Rectangle) {
	washOver(r.dst, band, color.RGBA{0, 0, 0, 170})
	pad := r.s(8)
	r.text(f, text, band.Min.X+pad, band.Min.Y+pad+f.Metrics().Ascent.Ceil(), pg.In.Alert)
}

// radarHome is the home marker: a ring in the bright color (by day the warm, by night the brightest) with a dark
// edge and a dark core, readable over rain and map alike.
func (r *renderer) radarHome(c image.Point, in pageInk) {
	r.radarDisc(c, float64(r.s(11)), in.Ground, 0.9)
	r.radarDisc(c, float64(r.s(10)), in.Alert, 1)
	r.radarDisc(c, float64(r.s(7)), in.Ground, 1)
}

// radarDisc is a disc of the given radius at c, the edge smoothed.
func (r *renderer) radarDisc(c image.Point, rad float64, col color.RGBA, a float64) {
	m := int(math.Ceil(rad)) + 1
	for y := c.Y - m; y <= c.Y+m; y++ {
		for x := c.X - m; x <= c.X+m; x++ {
			d := math.Hypot(float64(x-c.X), float64(y-c.Y))
			r.blendAt(x, y, col, math.Max(0, math.Min(1, rad+0.5-d))*a)
		}
	}
}

// radarCorners are the board's four corners (the frame's own, pagePanel's: an arm of 25 units, 2 thick, in
// the accent), drawn over the map after it: the frame lays its panel under the content and would cover the map.
func (r *renderer) radarCorners(b image.Rectangle, in pageInk) {
	arm, t := r.s(51)/2, max(2, r.s(9)/4)
	for _, c := range []struct{ x, y, dx, dy int }{
		{b.Min.X, b.Min.Y, 1, 1}, {b.Max.X, b.Min.Y, -1, 1}, {b.Min.X, b.Max.Y, 1, -1}, {b.Max.X, b.Max.Y, -1, -1},
	} {
		hx, vy, vx, hy := c.x, c.y, c.x, c.y
		if c.dx < 0 {
			hx -= arm
			vx -= t
		}
		if c.dy < 0 {
			vy -= t
			hy -= arm
		}
		r.pageFill(image.Rect(hx, vy, hx+arm, vy+t), in.Accent, 1)
		r.pageFill(image.Rect(vx, hy, vx+t, hy+arm), in.Accent, 1)
	}
}

// The rain by night. The night's tone is a brightness, and the rain map's colors have their brightness the wrong
// way round for it: the red of heavy rain is darker than the green of light rain. So the rain is given a
// brightness of its own, by its color: the greens the dimmest, the yellow and the orange brighter, the red and
// the hail's magenta the brightest. The legend takes its colors through the same (radarNightColor), so the map and
// the legend are one, and the heavier the rain the brighter it is.

// radarNightAnchors are the hues, in degrees, of the rain map's colors (rainRamp in feature/home/radar_look.go)
// from the green of light rain down to the red, and the brightness, of 255, the night gives each.
var radarNightAnchors = [...]struct{ hue, lum float64 }{{155, 60}, {138, 110}, {55, 180}, {32, 215}, {3, 255}}

// radarNightLum is the brightness, of 255, a pixel of the rain map has by night: that of its own color where it
// is not rain (the ground, the sea, the land), and that of its rain where it is, by its hue. A color is rain by
// how far it is from grey, and in between the two are mixed, so the edge of the rain is as soft as by day.
func radarNightLum(c color.RGBA) int {
	r, g, b := int(c.R), int(c.G), int(c.B)
	plain := (299*r + 587*g + 114*b) / 1000
	mx, mn := max(r, g, b), min(r, g, b)
	sat := mx - mn
	if sat < 60 {
		return plain
	}
	d := float64(sat)
	var h float64
	switch mx {
	case r:
		h = 60 * (float64(g-b) / d)
	case g:
		h = 60 * (2 + float64(b-r)/d)
	default:
		h = 60 * (4 + float64(r-g)/d)
	}
	if h < 0 {
		h += 360
	}
	var rain float64
	switch {
	case h >= 295 || h <= radarNightAnchors[len(radarNightAnchors)-1].hue:
		rain = radarNightAnchors[len(radarNightAnchors)-1].lum // the red and the magenta
	case h > radarNightAnchors[0].hue:
		return plain // blue, cyan: the sea, not rain
	default:
		for i := 1; i < len(radarNightAnchors); i++ {
			lo, hi := radarNightAnchors[i-1], radarNightAnchors[i]
			if h >= hi.hue {
				rain = lo.lum + (hi.lum-lo.lum)*(lo.hue-h)/(lo.hue-hi.hue)
				break
			}
		}
	}
	w := math.Min(1, float64(sat-60)/50)
	return int(math.Round(float64(plain)*(1-w) + rain*w))
}

// radarNightColor is a color of the rain map as the night shows it.
func radarNightColor(c color.RGBA) color.RGBA {
	l := uint8(radarNightLum(c))
	return nightTone(color.RGBA{l, l, l, 255})
}

// radarNightMap takes a reduced picture to the night's tone, pixel by pixel, in place.
func radarNightMap(img *image.RGBA) {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		c := radarNightColor(color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 255})
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, 0, 255
	}
}

// radarNightShapes lays the warnings' shapes over the night's map in the grey that radarNightOver takes to the
// night's brightest red (the page's Hot), with no dark edge, so the outline is lighter than the ground and does
// not cover the rain.
func (r *renderer) radarNightShapes(board image.Rectangle, v home.RadarView, alerts []home.Alert, fit radarFit) {
	l := uint8(pageLum(pageInks(false).Hot) / 1000)
	ink := make([]home.Alert, len(alerts))
	for i, a := range alerts {
		a.Color = color.RGBA{l, l, l, a.Color.A}
		ink[i] = a
	}
	alertShapesWith(r.dst.SubImage(board).(*image.RGBA), v, ink, fit.off(), fit.factor(), nil, &r.shapes, false)
}

// radarNightOver takes to the night's tone what was drawn over the night's map in b since it was laid there:
// the pixels that are not the map's, the warnings' shapes and the names of the places. The map is not done again.
func (r *renderer) radarNightOver(b image.Rectangle, small *image.RGBA) {
	b = b.Intersect(r.dst.Rect)
	n := b.Dx() * 4
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := r.dst.Pix[r.dst.PixOffset(b.Min.X, y):][:n:n]
		was := small.Pix[small.PixOffset(small.Rect.Min.X, small.Rect.Min.Y+y-b.Min.Y):][:n:n]
		if bytes.Equal(row, was) {
			continue
		}
		for x := 0; x+3 < len(row); x += 4 {
			if row[x] == was[x] && row[x+1] == was[x+1] && row[x+2] == was[x+2] {
				continue
			}
			c := nightTone(color.RGBA{row[x], row[x+1], row[x+2], 255})
			row[x], row[x+1], row[x+2], row[x+3] = c.R, c.G, 0, 255
		}
	}
}
