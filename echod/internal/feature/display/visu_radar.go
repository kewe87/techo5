//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"time"
	"weak"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The rain map in the layout "command" (jarvis-visus-design.md, "Aufbau einer Visu"): in the column the time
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
type radarSmallCache struct {
	fit     radarFit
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
func (c *radarSmallCache) get(frames []home.RadarFrame, i int, fit radarFit) *image.RGBA {
	if c.fit != fit {
		c.release()
		c.fit = fit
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
	c.fit = radarFit{}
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

// radarFace is the first of the faces in which text fits whole in a column w wide and at most most lines, each
// taken down to 70% (visuTextFace) before the next, smaller one is tried; the last, shrunk, if none does, for
// the text to be cut then. A word is never broken, so a long one gets a smaller face rather than losing its end.
func (r *renderer) radarFace(text string, w, most int, faces ...font.Face) font.Face {
	text = strings.TrimSpace(text)
	var g font.Face
	for _, f := range faces {
		g = r.visuTextFace(f, text, w, most)
		lines := r.wrap(g, text, w)
		whole := len(lines) <= most
		for _, l := range lines {
			whole = whole && r.width(g, l) <= w
		}
		if whole {
			return g
		}
	}
	return g
}

// radarLineH is the height of one line of f, from its top to the foot of its descenders.
func radarLineH(f font.Face) int {
	m := f.Metrics()
	return m.Ascent.Ceil() + m.Descent.Ceil()
}

// radarCommand is the rain map page of the layout "command".
func (r *renderer) radarCommand(s scene) {
	night := nightNow(s.now)
	pg := newVisuPage(r, visuWide, true, night)
	in, v := pg.In, s.radar
	fillCanvas(r.dst, in.Ground)
	pg.Head(tr("ui_radar"))
	// The clock at the head's right, on the title's line, in the dim as the corner clock is.
	t := clockText(s.now)
	h := pg.F.Head
	r.text(r.small, t, h.Max.X-r.width(r.small, t), h.Min.Y+(h.Dy()+capHeight(r.small))/2, in.Dim)

	key := r.weatherButton()
	if len(v.Frames) == 0 {
		r.radarSmall.release()
		pg.Frame()
		pg.Column("radar", []visuBlock{r.radarStateBlock(pg, v)})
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
	pg.Column("radar", []visuBlock{
		radarTimeBlock(tr("ui_radar_asof"), label, latest),
		radarLegendBlock(night),
		radarWarningsBlock(s.alerts.Here, night, &rects, &idx),
	})
	r.alertMu.Lock()
	r.pillsAt, r.pillsIdx = rects, idx
	r.alertMu.Unlock()

	// The board: the map, the warnings' shapes, home, the towns; at night all of it in the night's tone;
	// the corners last, over the map.
	plan := r.radarFootPlan(pg, v, n, key)
	r.visuScale(pg.F.Scale, in)
	board := fit.Dst
	draw.Draw(r.dst, board, r.radarSmall.get(v.Frames, i, fit), image.Point{}, draw.Src)
	alertShapes(r.dst.SubImage(board).(*image.RGBA), v, s.alerts.Near, fit.off(), fit.factor(), nil, &r.shapes)

	arm := r.s(51) / 2
	keep := []image.Rectangle{
		image.Rect(board.Min.X, board.Min.Y, board.Min.X+arm, board.Min.Y+arm),
		image.Rect(board.Max.X-arm, board.Min.Y, board.Max.X, board.Min.Y+arm),
		image.Rect(board.Min.X, board.Max.Y-arm, board.Min.X+arm, board.Max.Y),
		image.Rect(board.Max.X-arm, board.Max.Y-arm, board.Max.X, board.Max.Y),
	}
	if hp := fit.at(v.Home); hp.In(board.Inset(r.s(10))) {
		spot := image.Rect(hp.X-r.s(24), hp.Y-r.s(24), hp.X+r.s(24), hp.Y+r.s(24)).Intersect(board)
		r.radarHome(hp, in)
		pg.Slot("radar.home", spot)
		keep = append(keep, spot)
	}
	if plan.NoteOver != "" {
		band := r.radarNoteOver(pg, plan.NoteOver, board)
		keep = append(keep, band)
	}
	places := make([]home.RadarPlace, 0, len(v.Places))
	for _, p := range v.Places {
		if at := fit.at(p.At); at.In(board) {
			places = append(places, home.RadarPlace{Name: p.Name, At: at, Pop: p.Pop})
		}
	}
	drawPlaces(r.dst, r.tiny, places, keep, func(b image.Rectangle) bool { return b.In(board) }, 14)
	// By day the map is in its own colors; by night all of the board is in the night's.
	if night {
		r.radarNight(board)
	}
	r.radarCorners(board, in)

	r.radarFootDraw(pg, plan, i, n)
	r.radarKey(pg, key)
	pg.Done()
}

// radarKey draws the key that turns to the forecast (or back to the rain map) in the place the tap finds
// it, and shows it pressed while a finger is on it.
func (r *renderer) radarKey(pg *visuPage, key image.Rectangle) {
	state := visuKeyNormal
	if r.pressed(key) {
		state = visuKeyDown
		r.press.shown = true
	}
	r.visuKey(key, tr("ui_forecast"), state, pg.In)
}

// radarStateBlock is the column while there is no picture: "being loaded", or what is the matter, in
// words that fill the column's height at most.
func (r *renderer) radarStateBlock(pg *visuPage, v home.RadarView) visuBlock {
	title, reason := tr("loading_the_rain_map"), ""
	if !v.Loading && v.Problem != "" {
		title, reason = strings.TrimRight(tr("no_rain_map"), ": ： "), v.Problem
	}
	room := pg.F.Column.Dy()
	lines := func(r *renderer, w int) (hf font.Face, head []string, wf font.Face, why []string) {
		hf = r.radarFace(title, w, 3, r.small, r.tiny)
		head = r.visuLines(hf, title, w, 3)
		wf = r.tiny
		most := max((room-len(head)*radarLineH(hf))/radarLineH(wf)-1, 0)
		if reason != "" && most > 0 {
			wf = r.visuTextFace(r.tiny, reason, w, most)
			why = r.visuLines(wf, reason, w, most)
		}
		return hf, head, wf, why
	}
	return visuBlock{
		Name: "state", Weight: 9, Keep: true,
		Height: func(r *renderer, w int) int {
			hf, head, wf, why := lines(r, w)
			h := len(head)*radarLineH(hf) + len(why)*radarLineH(wf)
			if len(why) > 0 {
				h += r.s(10)
			}
			return min(h, room)
		},
		Draw: func(pg *visuPage, at image.Rectangle) {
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
func radarTimeBlock(label, value, latest string) visuBlock {
	faceFor := func(r *renderer, w int) font.Face {
		for _, f := range []font.Face{r.title, r.small} {
			if r.width(f, value) <= w {
				return f
			}
		}
		return r.visuTextFace(r.tiny, value, w, 1)
	}
	return visuBlock{
		Name: "time", Weight: 9,
		Height: func(r *renderer, w int) int {
			return radarLineH(r.tiny) + r.s(4) + radarLineH(faceFor(r, w))
		},
		Draw: func(pg *visuPage, at image.Rectangle) {
			r := pg.r
			y := at.Min.Y + r.tiny.Metrics().Ascent.Ceil()
			lf := r.visuTextFace(r.tiny, label, at.Dx(), 1)
			l := r.visuFit(lf, label, at.Dx())
			r.text(lf, l, at.Min.X, y, pg.In.Dim)
			if latest != "" {
				// In the small face, beside the word where there is room for it.
				if room := at.Dx() - r.width(lf, l) - r.s(12); room > r.width(r.micro, latest) {
					r.text(r.micro, latest, at.Max.X-r.width(r.micro, latest), y, pg.In.Accent)
				}
			}
			f := faceFor(r, at.Dx())
			y = at.Min.Y + radarLineH(r.tiny) + r.s(4) + f.Metrics().Ascent.Ceil()
			r.text(f, r.visuFit(f, value, at.Dx()), at.Min.X, y, pg.In.Hot)
		},
	}
}

// radarLegendBlock is the legend: a word over it, and a swatch in the map's color with its word for each step.
func radarLegendBlock(night bool) visuBlock {
	rowH := func(r *renderer) int { return radarLineH(r.tiny) + r.s(3) }
	return visuBlock{
		Name: "legend", Weight: 6,
		Height: func(r *renderer, w int) int { return radarLineH(r.tiny) + r.s(1) + len(radarLegend)*rowH(r) },
		Draw: func(pg *visuPage, at image.Rectangle) {
			r := pg.r
			hf := r.visuTextFace(r.tiny, tr("ui_radar_rain"), at.Dx(), 1)
			r.text(hf, r.visuFit(hf, tr("ui_radar_rain"), at.Dx()), at.Min.X, at.Min.Y+r.tiny.Metrics().Ascent.Ceil(), pg.In.Dim)
			y := at.Min.Y + radarLineH(r.tiny) + r.s(1)
			sw, sh := r.s(26), r.s(15)
			for _, step := range radarLegend {
				c := step.c
				if night {
					c = nightTone(c)
				}
				mid := y + radarLineH(r.tiny)/2
				r.visuFill(image.Rect(at.Min.X, mid-sh/2, at.Min.X+sw, mid-sh/2+sh), c, 1)
				x := at.Min.X + sw + r.s(10)
				word := radarWord(step.key)
				wf := r.visuTextFace(r.tiny, word, at.Max.X-x, 1)
				r.text(wf, r.visuFit(wf, word, at.Max.X-x), x, y+r.tiny.Metrics().Ascent.Ceil(), pg.In.Hot)
				y += rowH(r)
			}
		},
	}
}

// radarWarningsBlock is a pill for each kind of warning at home (three, and one for the rest), in the
// warning's color, as wide as the column. Each is the place a tap opens that warning's page: where it was
// drawn is handed back in rects and idx, as alertPills does for the old page.
func radarWarningsBlock(here []home.Alert, night bool, rects *[]image.Rectangle, idx *[]int) visuBlock {
	type pill struct {
		label string
		c     color.RGBA
		idx   int
	}
	pills := func() []pill {
		kinds := alertKinds(here)
		var out []pill
		for i, k := range kinds {
			if i == 3 && len(kinds) > 4 {
				out = append(out, pill{"+" + itoa(len(kinds)-i), color.RGBA{60, 56, 52, 255}, k.idx})
				break
			}
			out = append(out, pill{k.event, k.color, k.idx})
		}
		return out
	}()
	pillH := func(r *renderer) int { return max(r.s(34), capHeight(r.tiny)+r.s(18)) }
	return visuBlock{
		Name: "warnings", Weight: 8, Keep: true,
		Height: func(r *renderer, w int) int {
			if len(pills) == 0 {
				return 0
			}
			return len(pills)*pillH(r) + (len(pills)-1)*r.s(6)
		},
		Draw: func(pg *visuPage, at image.Rectangle) {
			r := pg.r
			y := at.Min.Y
			// One face for all the pills: the smallest any of them needs.
			pad := r.s(8)
			room := at.Dx() - 2*pad - pillH(r)/4
			pf := r.tiny
			for _, p := range pills {
				if g := r.radarFace(p.label, room, 1, r.tiny, r.micro); g.Metrics().Height < pf.Metrics().Height {
					pf = g
				}
			}
			for _, p := range pills {
				b := image.Rect(at.Min.X, y, at.Max.X, y+pillH(r))
				c := p.c
				if night {
					c = nightTone(c)
				}
				ink := inkOn(c)
				if night {
					ink = nightTone(ink)
				}
				r.visuPoly(visuKeyShape(b, 0), c, 1)
				text := r.visuFit(pf, p.label, room)
				r.text(pf, text, b.Min.X+pad+b.Dy()/6, b.Min.Y+(b.Dy()+capHeight(pf))/2, ink)
				*rects, *idx = append(*rects, b), append(*idx, p.idx)
				y += pillH(r) + r.s(6)
			}
		},
	}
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

func (r *renderer) radarFootPlan(pg *visuPage, v home.RadarView, n int, key image.Rectangle) radarFootPlan {
	foot := pg.F.Foot
	area := image.Rect(foot.Min.X, foot.Min.Y, max(key.Min.X-r.s(16), foot.Min.X+r.s(40)), foot.Max.Y)
	// One face for the foot's lines: the largest, down to 70%, in which the credit is in two lines at most
	// and the note in one; only past that are they cut.
	face := r.visuShrink(r.micro, func(g font.Face) bool {
		lines := r.wrap(g, strings.TrimSpace(v.Credit), area.Dx())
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
	p := radarFootPlan{Area: area, Face: face, Step: face.Metrics().Height.Ceil()}
	barsH := 0
	if n > 1 {
		barsH = r.s(8) + r.s(6)
	}
	lines := max((area.Dy()-barsH)/p.Step, 1)
	if v.Credit != "" {
		p.Credit = r.visuLines(p.Face, v.Credit, area.Dx(), min(lines, 3))
	}
	used := len(p.Credit)
	if v.Note != "" {
		if used < lines {
			p.Note = r.visuFit(p.Face, v.Note, area.Dx())
			used++
		} else {
			p.NoteOver = v.Note
		}
	}
	total := used*p.Step + barsH
	p.Top = area.Min.Y + max((area.Dy()-total)/2, 0)
	if n > 1 {
		y := p.Top + used*p.Step + r.s(8)
		p.Bars = image.Rect(area.Min.X, y, area.Max.X, y+r.s(6))
	}
	return p
}

// radarFootDraw writes the foot as it was planned: the note, the credit, and the loop with picture i of n lit.
func (r *renderer) radarFootDraw(pg *visuPage, p radarFootPlan, i, n int) {
	in := pg.In
	asc := p.Face.Metrics().Ascent.Ceil()
	y := p.Top
	if p.Note != "" {
		r.text(p.Face, p.Note, p.Area.Min.X, y+asc, in.Alert)
		y += p.Step
	}
	for _, l := range p.Credit {
		r.text(p.Face, l, p.Area.Min.X, y+asc, in.Dim)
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
		r.visuFill(image.Rect(x, p.Bars.Min.Y, x+seg, p.Bars.Max.Y), c, a)
	}
}

// radarNoteOver writes the note over the bottom of the map, on a dark band, and says where the band is.
func (r *renderer) radarNoteOver(pg *visuPage, note string, board image.Rectangle) image.Rectangle {
	pad := r.s(8)
	f := r.visuTextFace(r.micro, note, board.Dx()-2*pad, 1)
	text := r.visuFit(f, note, board.Dx()-2*pad)
	band := image.Rect(board.Min.X, board.Max.Y-radarLineH(f)-2*pad, board.Min.X+r.width(f, text)+2*pad, board.Max.Y)
	washOver(r.dst, band, color.RGBA{0, 0, 0, 170})
	r.text(f, text, band.Min.X+pad, band.Min.Y+pad+f.Metrics().Ascent.Ceil(), pg.In.Alert)
	return band
}

// radarHome is the home marker: a ring in the warm color with a dark edge and a dark core, readable over rain
// and map alike.
func (r *renderer) radarHome(c image.Point, in visuInk) {
	r.radarDisc(c, float64(r.s(11)), in.Ground, 0.9)
	r.radarDisc(c, float64(r.s(10)), in.Warm, 1)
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

// radarCorners are the board's four corners (the frame's own, visuPanel's: an arm of 25 units, 2 thick, in
// the accent), drawn over the map after it: the frame lays its panel under the content and would cover the map.
func (r *renderer) radarCorners(b image.Rectangle, in visuInk) {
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
		r.visuFill(image.Rect(hx, vy, hx+arm, vy+t), in.Accent, 1)
		r.visuFill(image.Rect(vx, hy, vx+t, hy+arm), in.Accent, 1)
	}
}

// radarNight takes b to the night's tone, pixel by pixel: the map, what stands on it and the words over it.
func (r *renderer) radarNight(b image.Rectangle) {
	b = b.Intersect(r.dst.Rect)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := r.dst.Pix[r.dst.PixOffset(b.Min.X, y):]
		for x := 0; x < b.Dx(); x++ {
			p := row[x*4 : x*4+4 : x*4+4]
			c := nightTone(color.RGBA{p[0], p[1], p[2], 255})
			p[0], p[1], p[2], p[3] = c.R, c.G, 0, 255
		}
	}
}
