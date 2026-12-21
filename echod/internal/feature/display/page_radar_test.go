//go:build !dot && !spot

package display

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
)

// The rain map in the layout "command" (page_radar.go): where what stands on the map is, the reduction held
// once per picture, the page in its states and sizes, by day and by night.

// radarFrames makes n pictures w by h, each its own image, ten minutes apart, the newest at pageTestTime, filled
// by paint (a plain grey where it is nil).
func radarFrames(n, w, h int, paint func(*image.RGBA)) []home.RadarFrame {
	var out []home.RadarFrame
	for i := 0; i < n; i++ {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if paint == nil {
			for k := 0; k < len(img.Pix); k += 4 {
				img.Pix[k], img.Pix[k+1], img.Pix[k+2], img.Pix[k+3] = 0x40, 0x40, 0x40, 255
			}
		} else {
			paint(img)
		}
		out = append(out, home.RadarFrame{Image: img, At: pageTestTime.Add(-time.Duration(n-1-i) * 10 * time.Minute)})
	}
	return out
}

// radarSampleMap is a made-up map for looking at: sea and land, and rain in the rain map's own steps.
func radarSampleMap(img *image.RGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	blobs := []struct{ x, y, rx, ry, peak float64 }{{860, 300, 200, 110, 1}, {470, 520, 150, 80, 0.7}, {1000, 600, 90, 50, 0.5}}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x), float64(y)
			land := 0.5 + 0.25*math.Sin(fx/130+fy/90) + 0.2*math.Sin(fx/47-fy/61)
			base := lerp(color.RGBA{10, 28, 38, 255}, color.RGBA{34, 58, 52, 255}, max(0, min(1, land)))
			rain := 0.0
			for _, b := range blobs {
				d := math.Hypot((fx-b.x)/b.rx, (fy-b.y)/b.ry)
				rain = max(rain, b.peak*math.Exp(-d*d*1.6))
			}
			c := base
			if rain > 0.08 {
				stop := radarLegend[0].c
				switch {
				case rain > 0.75:
					stop = radarLegend[2].c
				case rain > 0.4:
					stop = radarLegend[1].c
				}
				c = lerp(base, stop, min(1, (rain-0.08)*1.5)*0.85)
			}
			img.SetRGBA(x, y, c)
		}
	}
}

// radarScene is the rain map with home in the middle, towns, the credit and, where asked, the note and warnings.
func radarScene(frames []home.RadarFrame, note bool, alerts home.AlertView) scene {
	v := home.RadarView{
		Frames: frames, Home: image.Pt(640, 400),
		Places: []home.RadarPlace{
			{Name: "Musterstadt", At: image.Pt(780, 560), Pop: 900000}, {Name: "Beispielburg", At: image.Pt(960, 225), Pop: 500000},
			{Name: "Probehausen", At: image.Pt(330, 300), Pop: 300000}, {Name: "Nirgendwo", At: image.Pt(1100, 470), Pop: 100000},
		},
		Credit: "Radar RainViewer · Clouds NOAA · Map NASA · Places GeoNames",
	}
	if note {
		v.Note = "Quelle gewechselt: Radar nicht erreichbar"
	}
	// The warnings' shapes round (-96.0, 41.35) are on the picture: that place is at its middle.
	c0 := home.RadarView{}.Pixel(-96.0, 41.35)
	v.Origin = image.Pt(c0.X-640, c0.Y-400)
	s := scene{now: pageTestTime, phase: "idle", showWeather: true, showRadar: true, weather: hassSunny(), radar: v, alerts: alerts}
	// The moment (within the same second) at which the newest picture of the loop is up.
	for k := 0; k < len(frames)+2 && len(frames) > 0; k++ {
		if s.now = pageTestTime.Add(time.Duration(k) * radarStep); radarFrameIndex(s.now, len(frames)) == len(frames)-1 {
			break
		}
	}
	return s
}

// radarWarnings are three kinds of warning at home, in three colors, with a shape for the first.
func radarWarnings() home.AlertView {
	ring := [][][2]float64{{{-97.1, 41.9}, {-94.9, 41.9}, {-94.9, 40.8}, {-97.1, 40.8}}}
	a := []home.Alert{
		{ID: "1", Event: "Sturmwarnung", Color: color.RGBA{220, 40, 60, 255}, Here: true, Storm: true, Rings: ring},
		{ID: "2", Event: "Starkregen", Color: color.RGBA{240, 170, 40, 255}, Here: true},
		{ID: "3", Event: "Frost", Color: color.RGBA{60, 140, 230, 255}, Here: true},
	}
	return home.AlertView{Here: a, Near: a[:1]}
}

// radarDraw is the page for s drawn with the ring held off, so only what the page draws is looked at.
func radarDraw(s scene) (*image.RGBA, *renderer) {
	s.dock = dockView{layer: true}
	return pageDraw(s)
}

func useNight(t *testing.T) {
	t.Helper()
	if err := config.Set().Screen().NightOverride("on", pageTestTime.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().NightOverride("", 0) })
	if !nightNow(pageTestTime) {
		t.Fatal("the night did not come")
	}
}

// useClock sets 12 or 24 hours for the test.
func useClock(t *testing.T, h24 bool) {
	t.Helper()
	was := clock24.Load()
	t.Cleanup(func() { clock24.Store(was) })
	clock24.Store(h24)
}

func useLanguage(t *testing.T, lang string) {
	t.Helper()
	if err := config.Set().Screen().Language(lang); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
}

// The map lies on the board at 0.69 of its size, its middle on the board's, the rows that do not fit left
// off together at the top and the bottom (a little over 20 of 800).
func TestRadarFit(t *testing.T) {
	useCommand(t)
	a := pageFrame(show8Wide, show8High, pageWide, true, 100)
	fit := radarFitFor(a.Board, show8Wide, show8High)
	if k := fit.factor(); k < 0.685 || k > 0.695 {
		t.Errorf("factor %.4f, want about 0.69", k)
	}
	// On the screen the map is 551 rows tall, the board (the frame's, 527 rows) takes all but about 24: the
	// design says about 21, for a board of 530.
	if cut := float64(show8High)*fit.factor() - float64(a.Board.Dy()); cut < 19 || cut > 26 {
		t.Errorf("%.1f px left off, want about 21 to 24", cut)
	}
	if d := fit.Src.Min.Y - (show8High - fit.Src.Max.Y); fit.Src.Min.X != 0 || fit.Src.Max.X != show8Wide || d < -1 || d > 1 {
		t.Errorf("not the middle of the map: %v", fit.Src)
	}
	mid := fit.at(image.Pt(show8Wide/2, show8High/2))
	if c := image.Pt((a.Board.Min.X+a.Board.Max.X)/2, (a.Board.Min.Y+a.Board.Max.Y)/2); mid.Sub(c).X > 1 || c.Sub(mid).X > 1 || mid.Sub(c).Y > 1 || c.Sub(mid).Y > 1 {
		t.Errorf("the map's middle is at %v, the board's at %v", mid, c)
	}
	// At 150% the board is shorter and more of the map's rows are left off; the factor stays.
	b := pageFrame(show8Wide, show8High, pageWide, true, 150)
	tall := radarFitFor(b.Board, show8Wide, show8High)
	if tall.Src.Dy() >= fit.Src.Dy() || math.Abs(tall.factor()-fit.factor()) > 0.002 {
		t.Errorf("at 150%%: %v factor %.4f; at 100%%: %v factor %.4f", tall.Src, tall.factor(), fit.Src, fit.factor())
	}
}

// features of the old page and the new, found by color in their pictures.
func centroid(img *image.RGBA, win image.Rectangle, near func(color.RGBA) bool) (x, y float64, n int) {
	win = win.Intersect(img.Rect)
	for py := win.Min.Y; py < win.Max.Y; py++ {
		for px := win.Min.X; px < win.Max.X; px++ {
			if near(img.RGBAAt(px, py)) {
				x, y, n = x+float64(px), y+float64(py), n+1
			}
		}
	}
	if n > 0 {
		x, y = x/float64(n), y/float64(n)
	}
	return x, y, n
}

func colorNear(a, b color.RGBA, d int) bool {
	abs := func(v int) int { return max(v, -v) }
	return abs(int(a.R)-int(b.R))+abs(int(a.G)-int(b.G))+abs(int(a.B)-int(b.B)) <= d
}

// Home, the towns and the warnings' shapes are on the reduced map where they were on the old one: the same
// point of the map, to a pixel. The old page is the same screen with the layout not asked for. The check is
// run with the true factor and with a wrong one, which it must fail, or it checks nothing.
func TestRadarMarksSitWhereTheyWereOnTheOldMap(t *testing.T) {
	useCommand(t)
	frames := radarFrames(3, show8Wide, show8High, nil)

	// A warning's shape, a rectangle round home: its corners are chosen in the old picture's pixels.
	const lonH, latH = -96.0, 41.3
	v0 := home.RadarView{}
	c0 := v0.Pixel(lonH, latH)
	origin := image.Pt(c0.X-640, c0.Y-400)
	ring := [][][2]float64{{{lonH - 1.2, latH + 0.7}, {lonH + 1.2, latH + 0.7}, {lonH + 1.2, latH - 0.7}, {lonH - 1.2, latH - 0.7}}}
	magenta := color.RGBA{255, 0, 255, 255}
	alert := home.Alert{ID: "a", Event: "Storm", Color: magenta, Here: false, Storm: true, Rings: ring}
	s := radarScene(frames, false, home.AlertView{Near: []home.Alert{alert}})
	s.radar.Origin = origin
	s.radar.Home = image.Pt(560, 340) // off the map's middle, which no factor moves
	s.radar.Places = []home.RadarPlace{{Name: "Omaha", At: image.Pt(200, 200)}, {Name: "Lincoln", At: image.Pt(1000, 650)}}
	// Near, not here: drawn as shapes without a pill, but bold needs Here.
	s.alerts.Near[0].Here = true
	s.alerts.Here = nil

	// The old page.
	was := show8Clock
	show8Clock = func() bool { return false }
	old, _ := radarDraw(s)
	show8Clock = was
	neu, r := radarDraw(s)
	board := pageFrame(r.w, r.h, pageWide, true, 0).Board
	in := pageInks(false)

	// Where each is on the old page.
	oh := func() image.Point {
		h := s.radar.Home
		x, y, n := centroid(old, image.Rect(h.X-14, h.Y-14, h.X+14, h.Y+14), func(c color.RGBA) bool { return c == amber })
		if n < 20 {
			t.Fatalf("home ring not found on the old page (%d pixels)", n)
		}
		return image.Pt(int(math.Round(x)), int(math.Round(y)))
	}()
	oldAt := func(p image.Point) (float64, float64) {
		x, y, n := centroid(old, image.Rect(p.X-4, p.Y-4, p.X+5, p.Y+5), func(c color.RGBA) bool { return c == placeInk })
		if n < 10 {
			t.Fatalf("town dot at %v not found on the old page (%d pixels)", p, n)
		}
		return x, y
	}
	// Left edge: on row 400, in the old picture's columns around 640-218. Top edge: the same by columns.
	leftOld := func() float64 {
		var sum float64
		var n int
		for x := 300; x < 520; x++ {
			if old.RGBAAt(x, 400) == magenta {
				sum, n = sum+float64(x), n+1
			}
		}
		if n == 0 {
			t.Fatal("the shape's left edge is not on the old page")
		}
		return sum / float64(n)
	}()
	topOld := func() float64 {
		var sum float64
		var n int
		for y := 150; y < 330; y++ {
			if old.RGBAAt(640, y) == magenta {
				sum, n = sum+float64(y), n+1
			}
		}
		if n == 0 {
			t.Fatal("the shape's top edge is not on the old page")
		}
		return sum / float64(n)
	}()

	check := func(k float64) (errs []string) {
		// Where an old point is on the screen, by the board's middle and the factor k, independently of radarFit.
		mapX := func(x float64) float64 { return float64(board.Min.X+board.Max.X)/2 + (x-640)*k }
		mapY := func(y float64) float64 { return float64(board.Min.Y+board.Max.Y)/2 + (y-400)*k }
		near := func(what string, got, want float64) {
			if math.Abs(got-want) > 1 {
				errs = append(errs, fmt.Sprintf("%s: %.1f, want %.1f", what, got, want))
			}
		}
		// Home.
		x, y, n := centroid(neu, image.Rect(0, 0, r.w, r.h).Intersect(board), func(c color.RGBA) bool { return colorNear(c, in.Warm, 24) })
		if n < 20 {
			errs = append(errs, "home: not found")
		} else {
			near("home x", x, mapX(float64(oh.X)))
			near("home y", y, mapY(float64(oh.Y)))
		}
		// The towns' dots.
		for _, p := range s.radar.Places {
			ox, oy := oldAt(p.At)
			wx, wy := mapX(ox), mapY(oy)
			x, y, n := centroid(neu, image.Rect(int(wx)-4, int(wy)-4, int(wx)+6, int(wy)+6), func(c color.RGBA) bool { return c == placeInk })
			if n < 10 {
				errs = append(errs, p.Name+": the dot is not there")
				continue
			}
			near(p.Name+" x", x, wx)
			near(p.Name+" y", y, wy)
		}
		// The shape: its left edge on the row of the map's middle, its top edge on the column of the middle.
		wantX, wantY := mapX(leftOld), mapY(topOld)
		var sx, sy float64
		var nx, ny int
		for px := int(wantX) - 12; px < int(wantX)+13; px++ {
			if colorNear(neu.RGBAAt(px, int(mapY(400))), magenta, 30) {
				sx, nx = sx+float64(px), nx+1
			}
		}
		for py := int(wantY) - 12; py < int(wantY)+13; py++ {
			if colorNear(neu.RGBAAt(int(mapX(640)), py), magenta, 30) {
				sy, ny = sy+float64(py), ny+1
			}
		}
		if nx == 0 || ny == 0 {
			errs = append(errs, "shape: not found")
		} else {
			near("shape left", sx/float64(nx), wantX)
			near("shape top", sy/float64(ny), wantY)
		}
		return errs
	}
	if errs := check(float64(board.Dx()) / float64(show8Wide)); len(errs) != 0 {
		t.Errorf("marks off the map's places:\n%s", strings.Join(errs, "\n"))
	}
	// Negative control: a wrong factor (0.75 for 0.69) puts every mark off, and the check says so for each kind.
	errs := check(0.75)
	for _, kind := range []string{"home", "Omaha", "Lincoln", "shape"} {
		if !slices.ContainsFunc(errs, func(e string) bool { return strings.HasPrefix(e, kind) }) {
			t.Errorf("with a wrong factor the check did not fail for %s: %v", kind, errs)
		}
	}
}

// Each picture is reduced once, however long the loop plays; those the loop lets go are let go (and the
// 4 MB pictures they came from are not held by the cache); leaving the page lets go of all.
func TestRadarSmallCacheMakesEachOnceAndLetsGo(t *testing.T) {
	useCommand(t)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	const n = 4
	loop := func(s scene) {
		for k := 0; k < 3*(n+2); k++ {
			s.now = pageTestTime.Add(time.Duration(k) * radarStep)
			r.draw(s)
		}
	}
	first := radarFrames(n, show8Wide, show8High, nil)
	var weakSrc []weak.Pointer[image.RGBA]
	for _, f := range first {
		weakSrc = append(weakSrc, weak.Make(f.Image))
	}
	s := radarScene(first, false, home.AlertView{})
	loop(s)
	if r.radarSmall.made != n || len(r.radarSmall.entries) != n {
		t.Fatalf("after three rounds of the loop: %d made, %d held, want %d of each", r.radarSmall.made, len(r.radarSmall.entries), n)
	}
	// New pictures: the old are let go, the new made once.
	s.radar.Frames = radarFrames(n, show8Wide, show8High, nil)
	for i := range s.radar.Frames {
		s.radar.Frames[i].At = s.radar.Frames[i].At.Add(10 * time.Minute)
	}
	first = nil
	loop(s)
	if r.radarSmall.made != 2*n || len(r.radarSmall.entries) != n {
		t.Fatalf("after new pictures: %d made, %d held, want %d and %d", r.radarSmall.made, len(r.radarSmall.entries), 2*n, n)
	}
	runtime.GC()
	runtime.GC()
	for i, w := range weakSrc {
		if w.Value() != nil {
			t.Errorf("the first picture %d is still held after the loop let it go", i)
		}
	}
	// Leaving the page.
	r.draw(pageWeather())
	if len(r.radarSmall.entries) != 0 || r.radarSmall.made != 2*n {
		t.Errorf("after leaving: %d held", len(r.radarSmall.entries))
	}
	// A loop longer than the cache keeps to its bound.
	s.radar.Frames = radarFrames(radarSmallMax+4, show8Wide, show8High, nil)
	loop(s)
	if len(r.radarSmall.entries) > radarSmallMax {
		t.Errorf("%d held, the bound is %d", len(r.radarSmall.entries), radarSmallMax)
	}
}

// The frames are reduced for the board once; the page with the pictures held is drawn from them, no more
// scalings. A different text size is another board: the held pictures are made again for it, and not before.
func TestRadarSmallCacheFollowsTheBoard(t *testing.T) {
	useCommand(t)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	s := radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{})
	r.draw(s)
	r.draw(s)
	made := r.radarSmall.made
	if made != 1 {
		t.Fatalf("%d made for one picture shown twice", made)
	}
	_ = config.Set().Screen().TextSize(150)
	r.draw(s)
	if r.radarSmall.made != 2 || len(r.radarSmall.entries) != 1 {
		t.Errorf("at 150%%: %d made, %d held", r.radarSmall.made, len(r.radarSmall.entries))
	}
}

// The legend's colors are the rain map's: each stop is one of rainRamp's, in feature/home/radar_look.go, which
// paints the rain.
func TestRadarLegendIsTheMapsColors(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "home", "radar_look.go"))
	if err != nil {
		t.Fatal(err)
	}
	table := strings.SplitAfter(string(src), "var rainRamp")
	if len(table) != 2 {
		t.Fatal("rainRamp is not in radar_look.go")
	}
	stops := regexp.MustCompile(`\{(\d+), (\d+), (\d+), (\d+), (\d+)\},`).FindAllStringSubmatch(strings.SplitN(table[1], "}\n", 2)[0]+"}\n", -1)
	if len(stops) < 6 {
		t.Fatalf("read %d stops of rainRamp", len(stops))
	}
	for _, step := range radarLegend {
		found := false
		for _, m := range stops {
			var v [5]int
			for i := range v {
				v[i], _ = strconv.Atoi(m[i+1])
			}
			if float32(v[0]) == step.dBZ && uint8(v[1]) == step.c.R && uint8(v[2]) == step.c.G && uint8(v[3]) == step.c.B {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: %v at %v dBZ is no stop of rainRamp", step.key, step.c, step.dBZ)
		}
	}
	// The three are the green, the yellow and the red: in the order of the rain's strength.
	if len(radarLegend) != 3 || !(radarLegend[0].dBZ < radarLegend[1].dBZ && radarLegend[1].dBZ < radarLegend[2].dBZ) {
		t.Errorf("the legend's steps are not three, light to heavy: %v", radarLegend)
	}
	// And the page shows them: each color is in the column.
	useCommand(t)
	img, r := radarDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{}))
	col := pageFrame(r.w, r.h, pageWide, true, 0).Column
	for _, step := range radarLegend {
		if _, _, n := centroid(img, col, func(c color.RGBA) bool { return c == step.c }); n < 100 {
			t.Errorf("%s: %v is in the column in %d pixels", step.key, step.c, n)
		}
	}
}

// The loop's picture is the same one as the old page's: each past one for a step, the newest for three.
func TestRadarFrameIndexIsTheOldLoop(t *testing.T) {
	for _, n := range []int{1, 2, 6, 7} {
		for k := 0; k < 4*(n+2); k++ {
			now := pageTestTime.Add(time.Duration(k) * radarStep / 2)
			cycle := int64(n+2) * radarStep.Milliseconds()
			want := int(now.UnixMilli() % cycle / radarStep.Milliseconds())
			if want >= n {
				want = n - 1
			}
			if got := radarFrameIndex(now, n); got != want {
				t.Fatalf("n %d at %v: picture %d, the old loop plays %d", n, now, got, want)
			}
		}
	}
}

// radarCases are the states the page is looked at in: the text sizes, the languages, day and night, 12
// and 24 hours.
type radarCase struct {
	pct   int
	lang  string
	night bool
	h24   bool
}

func (c radarCase) String() string {
	return fmt.Sprintf("%d%% %s night %v 24h %v", c.pct, c.lang, c.night, c.h24)
}

func radarCases() []radarCase {
	var out []radarCase
	for _, pct := range []int{100, 150} {
		for _, lang := range []string{"de", "pl"} {
			for _, night := range []bool{false, true} {
				for _, h24 := range []bool{true, false} {
					out = append(out, radarCase{pct, lang, night, h24})
				}
			}
		}
	}
	return out
}

func (c radarCase) use(t *testing.T) {
	t.Helper()
	useCommand(t)
	_ = config.Set().Screen().TextSize(c.pct)
	useLanguage(t, c.lang)
	useClock(t, c.h24)
	if c.night {
		useNight(t)
	}
}

// radarStates are the pages' scenes: the rain with towns, warnings and a note, a long credit, loading, and
// not available with a long reason.
func radarStates() map[string]scene {
	frames := radarFrames(4, show8Wide, show8High, radarSampleMap)
	loading := radarScene(nil, false, home.AlertView{})
	loading.radar.Loading = true
	gone := radarScene(nil, false, home.AlertView{})
	gone.radar.Problem = "the service answered 503 Service Unavailable for every one of the pictures asked for, twice"
	gone.radar.Credit = ""
	return map[string]scene{
		"rain":      radarScene(frames, true, radarWarnings()),
		"rain-bare": radarScene(frames, false, home.AlertView{}),
		"loading":   loading,
		"gone":      gone,
	}
}

// Nothing of the page is in the ring's field, nothing between its areas, nothing runs out of its place; by
// night every pixel is in the night's tone; the key and the warnings' pills are where they are drawn.
func TestRadarPageStaysInItsAreas(t *testing.T) {
	for _, c := range radarCases() {
		for name, s := range radarStates() {
			func() {
				c.use(t)
				img, r := radarDraw(s)
				a := pageFrame(r.w, r.h, pageWide, true, c.pct)
				in := pageInks(c.night)
				what := name + " " + c.String()
				if n := stray(img, in.Ground, a.Head, a.Column, a.Scale, a.Board, a.Foot); n > 0 {
					t.Errorf("%s: %d pixels outside the areas", what, n)
				}
				if p, ok := onlyColor(img, a.Ring, in.Ground); !ok {
					t.Errorf("%s: something is drawn in the ring's field, at %v", what, p)
				}
				if key := r.weatherButton(); !key.In(a.Foot) || key.Overlaps(a.Ring) {
					t.Errorf("%s: the key %v is not in the foot %v", what, key, a.Foot)
				}
				if c.night {
					for y := 0; y < r.h; y++ {
						for x := 0; x < r.w; x++ {
							if p := img.RGBAAt(x, y); p.B != 0 || p.G > p.R {
								t.Fatalf("%s: %v at %d,%d is not in the night's tone", what, p, x, y)
							}
						}
					}
				}
				// The key is drawn in the rectangle the tap finds, edge to edge.
				if got := drawnBox(img, r.weatherButton().Inset(-r.s(8)), in.Ground); !boxNear(got, r.weatherButton(), 1) {
					t.Errorf("%s: the key is drawn in %v, the tap finds %v", what, got, r.weatherButton())
				}
				// Each pill is where the tap finds it.
				r.alertMu.Lock()
				pills := slices.Clone(r.pillsAt)
				r.alertMu.Unlock()
				if n := len(pills); name == "rain" && n != 3 && n != 1 || name != "rain" && n != 0 { // three chips, or one with the badge where the column is short
					t.Errorf("%s: %d pills", what, n)
				}
				for _, p := range pills {
					if !p.In(a.Column) || p.Overlaps(a.Ring) {
						t.Errorf("%s: pill %v is not in the column", what, p)
					}
					if got := drawnBox(img, p.Inset(-r.s(4)), in.Ground); !boxNear(got, p, 1) {
						t.Errorf("%s: a pill is drawn in %v, the tap finds %v", what, got, p)
					}
				}
			}()
		}
	}
}

// drawnBox is the box round the pixels of b that are not ground.
func drawnBox(img *image.RGBA, b image.Rectangle, ground color.RGBA) image.Rectangle {
	var out image.Rectangle
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if !colorNear(img.RGBAAt(x, y), ground, 24) {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out
}

func boxNear(a, b image.Rectangle, d int) bool {
	abs := func(v int) int { return max(v, -v) }
	return abs(a.Min.X-b.Min.X) <= d && abs(a.Min.Y-b.Min.Y) <= d && abs(a.Max.X-b.Max.X) <= d && abs(a.Max.Y-b.Max.Y) <= d
}

// The credit is shown whole whatever the size and the language; the note is in the foot or, where the foot has
// no line for it, over the map, and then not hidden; the loop has a bar for each picture.
func TestRadarFootKeepsTheCreditWhole(t *testing.T) {
	for _, c := range radarCases() {
		c.use(t)
		img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
		r := newRenderer(img)
		s := radarScene(radarFrames(6, show8Wide, show8High, nil), true, home.AlertView{})
		pg := newPageBuilder(r, pageWide, true, c.night)
		p := r.radarFootPlan(pg, s.radar, 6, r.weatherButton())
		if got := strings.Join(p.Credit, " · "); got != s.radar.Credit {
			t.Errorf("%s: the credit shows as %q", c, got)
		}
		if p.Note == "" && p.NoteOver == "" || p.Note != "" && p.NoteOver != "" {
			t.Errorf("%s: the note is %q in the foot and %q over the map", c, p.Note, p.NoteOver)
		}
		if p.Note != "" && strings.HasSuffix(p.Note, "…") {
			t.Errorf("%s: the note in the foot is cut: %q", c, p.Note)
		}
		if p.Bars.Empty() || !p.Bars.In(pg.F.Foot) {
			t.Errorf("%s: the loop's bars %v are not in the foot %v", c, p.Bars, pg.F.Foot)
		}
		bottom := p.Top + (len(p.Credit)+map[bool]int{true: 1, false: 0}[p.Note != ""])*p.Step
		if bottom > p.Bars.Min.Y || p.Top < pg.F.Foot.Min.Y {
			t.Errorf("%s: the foot's lines run %d..%d, the bars begin at %d, the foot at %d", c, p.Top, bottom, p.Bars.Min.Y, pg.F.Foot.Min.Y)
		}
	}
}

// The note over the map, where there is one, is in the picture and not over a town's name or the corners.
func TestRadarNoteIsSomewhere(t *testing.T) {
	c := radarCase{150, "pl", false, true}
	c.use(t)
	img, r := radarDraw(radarScene(radarFrames(6, show8Wide, show8High, radarSampleMap), true, home.AlertView{}))
	a := pageFrame(r.w, r.h, pageWide, true, 150)
	pg := newPageBuilder(r, pageWide, true, false)
	p := r.radarFootPlan(pg, radarScene(nil, true, home.AlertView{}).radar, 6, r.weatherButton())
	if p.NoteOver == "" {
		t.Skip("the note fits in the foot at 150%")
	}
	if _, _, n := centroid(img, a.Board, func(col color.RGBA) bool { return colorNear(col, pageInks(false).Warm, 40) }); n < 50 {
		t.Errorf("the note over the map is not there (%d pixels in the warm color)", n)
	}
}

// The corners over the map are the frame's own corners.
func TestRadarCornersAreTheFrames(t *testing.T) {
	useCommand(t)
	in := pageInks(false)
	b := image.Rect(345, 122, 1227, 652)
	a := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	ra := newRenderer(a)
	fillCanvas(a, in.Ground)
	ra.pagePanel(b, in)
	c := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	rc := newRenderer(c)
	fillCanvas(c, in.Ground)
	rc.radarCorners(b, in)
	arm := ra.s(51) / 2
	for _, sq := range []image.Rectangle{
		image.Rect(b.Min.X, b.Min.Y, b.Min.X+arm, b.Min.Y+arm), image.Rect(b.Max.X-arm, b.Min.Y, b.Max.X, b.Min.Y+arm),
		image.Rect(b.Min.X, b.Max.Y-arm, b.Min.X+arm, b.Max.Y), image.Rect(b.Max.X-arm, b.Max.Y-arm, b.Max.X, b.Max.Y),
	} {
		for y := sq.Min.Y; y < sq.Max.Y; y++ {
			for x := sq.Min.X; x < sq.Max.X; x++ {
				if got, want := c.RGBAAt(x, y), a.RGBAAt(x, y); colorNear(want, in.Accent, 6) && got != want {
					t.Fatalf("corner pixel %d,%d: %v, the frame's is %v", x, y, got, want)
				}
			}
		}
	}
	if _, _, n := centroid(c, b, func(col color.RGBA) bool { return col == in.Accent }); n < 4*2*arm*2-100 {
		t.Errorf("only %d pixels of corner", n)
	}
}

// While the map is loading or cannot be had the column says so and the board is empty: the panel and its
// corners, nothing else; the key and the credit stay.
func TestRadarLoadingAndGone(t *testing.T) {
	for name, want := range map[string]string{"loading": "geladen", "gone": "503"} {
		useCommand(t)
		useLanguage(t, "de")
		s := radarStates()[name]
		img, r := radarDraw(s)
		a := pageFrame(r.w, r.h, pageWide, true, 0)
		in := pageInks(false)
		if _, _, n := centroid(img, a.Column, func(c color.RGBA) bool { return !colorNear(c, in.Ground, 30) }); n < 200 {
			t.Errorf("%s: the column says nothing (%d pixels)", name, n)
		}
		// The board has the panel's fill and the corners only: no pixel of another color.
		panel := image.NewRGBA(image.Rect(0, 0, r.w, r.h))
		rp := newRenderer(panel)
		fillCanvas(panel, in.Ground)
		rp.pagePanel(a.Board, in)
		for y := a.Board.Min.Y; y < a.Board.Max.Y; y++ {
			for x := a.Board.Min.X; x < a.Board.Max.X; x++ {
				if img.RGBAAt(x, y) != panel.RGBAAt(x, y) {
					t.Fatalf("%s: the board is not empty at %d,%d", name, x, y)
				}
			}
		}
		if got := drawnBox(img, r.weatherButton().Inset(-r.s(8)), in.Ground); !boxNear(got, r.weatherButton(), 1) {
			t.Errorf("%s: the key is drawn in %v, the tap finds %v", name, got, r.weatherButton())
		}
		if name == "gone" && !strings.Contains(s.radar.Problem, want) {
			t.Fatal("test setup")
		}
		if r.radarSmall.made != 0 || len(r.radarSmall.entries) != 0 {
			t.Errorf("%s: a picture reduced with none to show", name)
		}
	}
}

// With a pack naming only some of the radar's blocks, the page is still there: the state and the warnings are
// Keep and stay, the time goes where the pack leaves it out.
func TestRadarPackChoosesBlocks(t *testing.T) {
	useCommand(t)
	was := pageOrderOf
	t.Cleanup(func() { pageOrderOf = was })
	pageOrderOf = func(page string) []string {
		if page == "radar" {
			return []string{"legend"}
		}
		return nil
	}
	in := pageInks(false)
	s := radarStates()
	img, r := radarDraw(s["rain"])
	col := pageFrame(r.w, r.h, pageWide, true, 0).Column
	if _, _, n := centroid(img, col, func(c color.RGBA) bool { return c == radarLegend[0].c }); n < 100 {
		t.Error("the legend the pack names is not there")
	}
	if _, _, n := centroid(img, col, func(c color.RGBA) bool { return colorNear(c, s["rain"].alerts.Here[0].Color, 10) }); n < 500 {
		t.Error("the warnings are gone though no pack may take them out")
	}
	img2, _ := radarDraw(s["loading"])
	if _, _, n := centroid(img2, col, func(c color.RGBA) bool { return !colorNear(c, in.Ground, 30) }); n < 200 {
		t.Error("the state is gone")
	}
	// The pack's list accepts the name.
	if !slices.Contains(skinpack.PageBlocks["radar"], "state") {
		t.Error("a pack cannot name the state")
	}
}

// The place for home is named, around the mark.
func TestRadarHomeHasItsPlace(t *testing.T) {
	useCommand(t)
	_, r := radarDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{}))
	var at image.Rectangle
	for _, sl := range r.pageSlotsAt() {
		if sl.Name == "radar.home" {
			at = sl.At
		}
	}
	a := pageFrame(show8Wide, show8High, pageWide, true, 0)
	if at.Empty() || !at.In(a.Board) {
		t.Fatalf("the place radar.home is %v, the board is %v", at, a.Board)
	}
	mid := image.Pt((at.Min.X+at.Max.X)/2, (at.Min.Y+at.Max.Y)/2)
	if want := image.Pt((a.Board.Min.X+a.Board.Max.X)/2, (a.Board.Min.Y+a.Board.Max.Y)/2); mid.Sub(want).X > 2 || want.Sub(mid).X > 2 {
		t.Errorf("home's place is at %v, the middle of the board at %v", mid, want)
	}
}

// The old page is as it was for a screen that does not ask for the layout.
func TestRadarClassicStillDrawsItsOwnPage(t *testing.T) {
	useClassic(t)
	img, _ := pageDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{}))
	if c := img.RGBAAt(640, 400); c == walnut {
		t.Errorf("no map on the classic page: %v", c)
	}
	// The picture fills the screen: the old page draws it one to one.
	if c := img.RGBAAt(20, 400); c != (color.RGBA{0x40, 0x40, 0x40, 255}) {
		t.Errorf("the map's left edge is %v on the classic page", c)
	}
}

// BenchmarkRadarPage is a frame of the old page and of the new, the pictures held: what the loop pays
// for each step.
func BenchmarkRadarPage(b *testing.B) {
	for _, mode := range []string{"old", "new"} {
		b.Run(mode, func(b *testing.B) {
			useConfig(b, filepath.Join(b.TempDir(), "state.json"))
			was, wasPreview := show8Clock, skinPreview
			show8Clock = func() bool { return mode == "new" }
			skinPreview = skinJarvis
			applyTheme(current())
			b.Cleanup(func() { show8Clock, skinPreview = was, wasPreview; applyTheme(current()) })
			img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
			r := newRenderer(img)
			s := radarScene(radarFrames(7, show8Wide, show8High, radarSampleMap), true, radarWarnings())
			s.dock = dockView{layer: true}
			for k := 0; k < 9; k++ { // every picture once, so the new page has them reduced
				s.now = pageTestTime.Add(time.Duration(k) * radarStep)
				r.draw(s)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.now = pageTestTime.Add(time.Duration(i%9) * radarStep)
				r.draw(s)
			}
		})
	}
}

// BenchmarkRadarReduce is the one-time cost of reducing a picture for the board.
func BenchmarkRadarReduce(b *testing.B) {
	src := radarFrames(1, show8Wide, show8High, radarSampleMap)[0].Image
	fit := radarFitFor(pageFrame(show8Wide, show8High, pageWide, true, 0).Board, show8Wide, show8High)
	for i := 0; i < b.N; i++ {
		radarReduce(src, fit)
	}
}

// With RADAR_SHOTS set, the page is written there as PNGs, in the Jarvis skin on a Show 8, in German, with the
// ring at rest: to look at.
func TestRadarShots(t *testing.T) {
	dir := os.Getenv("RADAR_SHOTS")
	if dir == "" {
		t.Skip("RADAR_SHOTS is not set")
	}
	write := func(name string, c radarCase, s scene) {
		t.Helper()
		c.use(t)
		img, _ := pageDraw(s)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	states := radarStates()
	base := radarCase{100, "de", false, true}
	write("rain", base, states["rain-bare"])
	write("rain-places-note", base, states["rain"])
	write("warning-area", base, radarScene(radarFrames(4, show8Wide, show8High, radarSampleMap), false, radarWarnings()))
	write("loading", base, states["loading"])
	write("unavailable", base, states["gone"])
	write("rain-150", radarCase{150, "de", false, true}, states["rain"])
	write("rain-night", radarCase{100, "de", true, true}, states["rain"])
	write("rain-long-words", radarCase{100, "pl", false, false}, states["rain"])
	write("rain-long-words-150", radarCase{150, "pl", false, false}, states["rain"])
	write("loading-150", radarCase{150, "de", false, true}, states["loading"])
	write("unavailable-150", radarCase{150, "de", false, true}, states["gone"])
}
