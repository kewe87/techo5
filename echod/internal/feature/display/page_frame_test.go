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
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// The frame of the pages in the layout "command" (page_frame.go): the areas, the colors, the drawing the
// pages share. A sample page, drawn in both widths of the column, stands in for the pages that come.

// areaClashes says what is wrong with the areas: one over another, one over the ring's field, one off the
// panel. Empty is right.
func areaClashes(w, h int, a pageAreas) []string {
	named := []struct {
		name string
		r    image.Rectangle
	}{{"head", a.Head}, {"column", a.Column}, {"scale", a.Scale}, {"board", a.Board}, {"foot", a.Foot}, {"ring", a.Ring}}
	var out []string
	for i, x := range named {
		if x.r.Empty() {
			if x.name != "foot" {
				out = append(out, x.name+" is empty")
			}
			continue
		}
		if !x.r.In(image.Rect(0, 0, w, h)) {
			out = append(out, x.name+" is off the panel")
		}
		for _, y := range named[i+1:] {
			if !y.r.Empty() && x.r.Overlaps(y.r) {
				out = append(out, x.name+" is over "+y.name)
			}
		}
	}
	if !a.Inner.In(a.Board) {
		out = append(out, "inner is not in the board")
	}
	return out
}

// Every area clear of every other and of the ring's field, in both widths, with the foot and without, on
// the Show's panels, at 100% and at 150%; the column ends above the ring's field, and the board and the foot
// begin right of it.
func TestPageFrameAreasAreClear(t *testing.T) {
	for _, panel := range showPanels() {
		for _, col := range []pageCol{pageWide, pageNarrow} {
			for _, foot := range []bool{true, false} {
				for _, pct := range []int{0, 100, 125, 150} {
					a := pageFrame(panel.wide, panel.high, col, foot, pct)
					for _, c := range areaClashes(panel.wide, panel.high, a) {
						t.Errorf("%s col %d foot %v %d%%: %s", panel.name, col, foot, pct, c)
					}
					if a.Column.Max.Y > a.Ring.Min.Y {
						t.Errorf("%s col %d %d%%: the column ends at %d, the ring's field begins at %d", panel.name, col, pct, a.Column.Max.Y, a.Ring.Min.Y)
					}
					if a.Board.Min.X < footStartFor2(panel.wide, panel.high) {
						t.Errorf("%s col %d: the board begins at %d, left of the foot's start", panel.name, col, a.Board.Min.X)
					}
					if foot != !a.Foot.Empty() {
						t.Errorf("%s col %d foot %v: the foot is %v", panel.name, col, foot, a.Foot)
					}
				}
			}
		}
	}
}

// footStartFor2 is where the foot's lines begin in the layout "command", whatever the skin in force.
func footStartFor2(w, h int) int {
	return ringFieldFor(w, h).Max.X + (&paint{sNum: w, sDen: drawnFor}).s(16)
}

// The check that finds a clash finds one: areas moved over each other, over the ring, off the panel.
func TestPageFrameClashCheckFindsClashes(t *testing.T) {
	w, h := show8Wide, show8High
	good := pageFrame(w, h, pageWide, true, 100)
	if c := areaClashes(w, h, good); len(c) != 0 {
		t.Fatalf("the frame itself clashes: %v", c)
	}
	for name, mutate := range map[string]func(*pageAreas){
		"column over the ring": func(a *pageAreas) { a.Column.Max.Y = a.Ring.Min.Y + 10 },
		"board over the scale": func(a *pageAreas) { a.Board.Min.X = a.Scale.Min.X },
		"foot over the board":  func(a *pageAreas) { a.Foot.Min.Y = a.Board.Max.Y - 5 },
		"head over the column": func(a *pageAreas) { a.Head.Max.Y = a.Column.Min.Y + 1 },
		"off the panel":        func(a *pageAreas) { a.Board.Max.X = w + 4 },
	} {
		a := good
		mutate(&a)
		if len(areaClashes(w, h, a)) == 0 {
			t.Errorf("%s: not found", name)
		}
	}
}

// The Show 8's areas as the design gives them, in pixels (units of 4/3, to a pixel for rounding).
func TestPageFrameShow8Measures(t *testing.T) {
	near := func(what string, got, want int) {
		t.Helper()
		if got < want-1 || got > want+1 {
			t.Errorf("%s: %d, want %d", what, got, want)
		}
	}
	w := pageFrame(show8Wide, show8High, pageWide, true, 100)
	near("column left", w.Column.Min.X, 53)
	near("column top", w.Column.Min.Y, 122)
	near("column bottom", w.Column.Max.Y, 627)
	near("wide: the scale's line", w.Scale.Max.X-2, 310)
	near("wide: the board's left", w.Board.Min.X, 345)
	near("board right", w.Board.Max.X, 1227)
	near("board top", w.Board.Min.Y, 122)
	near("ring left", w.Ring.Min.X, 53)
	near("ring bottom", w.Ring.Max.Y, 773)
	n := pageFrame(show8Wide, show8High, pageNarrow, false, 100)
	near("narrow: the scale's line", n.Scale.Max.X-2, 187)
	near("narrow: the board's left", n.Board.Min.X, 205)
	near("no foot: the board's bottom", n.Board.Max.Y, 773)
}

// At 150% the head and the foot are taller, the column starts lower and the board is shorter.
func TestPageFrameTextSizeMakesRoom(t *testing.T) {
	a, b := pageFrame(show8Wide, show8High, pageWide, true, 100), pageFrame(show8Wide, show8High, pageWide, true, 150)
	if b.Head.Dy() <= a.Head.Dy() || b.Foot.Dy() <= a.Foot.Dy() || b.Column.Min.Y <= a.Column.Min.Y || b.Board.Dy() >= a.Board.Dy() {
		t.Errorf("100%%: head %v foot %v column %v board %v; 150%%: head %v foot %v column %v board %v",
			a.Head, a.Foot, a.Column, a.Board, b.Head, b.Foot, b.Column, b.Board)
	}
}

// The colors are the skin's: the five of the pack in force and what is made of them. Another skin gives
// other colors; at night every one is in the night's tone (nothing blue or green); and no color is written
// into the files of the frame.
func TestPageInksAreTheSkins(t *testing.T) {
	useCommand(t)
	jarvis := pageInks(false)
	if jarvis.Accent != amber || jarvis.Hot != cream || jarvis.Ground != walnut || jarvis.Faint != ember || jarvis.Dim != dim {
		t.Errorf("the inks are not the theme's five: %+v", jarvis)
	}
	if jarvis.Warm == jarvis.Accent {
		t.Errorf("the Jarvis pack has an on color, the warm ink is the accent: %+v", jarvis.Warm)
	}
	skinPreview = skinLCARS
	applyTheme(current())
	if lcars := pageInks(false); lcars.Accent == jarvis.Accent || lcars.Ground == jarvis.Ground {
		t.Errorf("another skin has the same inks: %+v", lcars)
	}
	skinPreview = skinJarvis
	applyTheme(current())
	n := pageInks(true)
	for name, c := range map[string]color.RGBA{"ground": n.Ground, "faint": n.Faint, "line": n.Line, "accent": n.Accent, "hot": n.Hot, "dim": n.Dim, "warm": n.Warm, "panel": n.Panel, "key": n.Key} {
		if c.B != 0 || c.G > c.R {
			t.Errorf("night %s is %v, not a night red", name, c)
		}
	}
	for _, f := range []string{"page_frame.go", "page_blocks.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`#[0-9a-fA-F]{6}|color\.(RGBA|NRGBA)\{\s*[0-9]|0x[0-9a-fA-F]{2}[,}]`).Find(src); m != nil {
			t.Errorf("%s has a color of its own: %s", f, m)
		}
	}
}

// pageSample is a page of the frame in either width, as the pages will be made: the title, the column of
// blocks, the board with its rows or its grid, the keys in the foot or in the head.
func pageSample(r *renderer, col pageCol, foot, night bool) (*pageBuilder, []string) {
	pg := newPageBuilder(r, col, foot, night)
	fillCanvas(r.dst, pg.In.Ground)
	pg.Head("Muster")
	pg.Frame()
	title := func(r *renderer) font.Face { return r.title }
	small := func(r *renderer) font.Face { return r.small }
	tiny := func(r *renderer) font.Face { return r.tiny }
	sun := func(pg *pageBuilder, at image.Rectangle) {
		cx, cy, rad := float64(at.Min.X+at.Dx()/2), float64(at.Min.Y+at.Dy()/2), float64(at.Dy())/3
		var disc []pagePt
		for a := 0.0; a < 2*math.Pi; a += math.Pi / 24 {
			disc = append(disc, pagePt{cx + rad*math.Cos(a), cy + rad*math.Sin(a)})
		}
		pg.r.pagePoly(disc, pg.In.Warm, 1)
	}
	var blocks []pageBlock
	if col == pageWide {
		blocks = []pageBlock{
			pageSlotBlock("now", "sample.sun", 9, 70, sun),
			pageTextBlock("temp", 9, inkHot, 1, title, "7°"),
			pageTextBlock("condition", 7, inkWarm, 2, small, "Teilweise bewölkt"),
			pageTextBlock("range", 5, inkDim, 1, small, "8° / 2°"),
			pageTextBlock("rain", 4, inkAccent, 1, small, "Kein Regen"),
			pageTextBlock("long", 2, inkDim, 2, tiny, "Donaudampfschifffahrtsgesellschaftskapitän ohne Ende"),
		}
	} else {
		blocks = []pageBlock{
			pageTextBlock("day", 9, inkHot, 1, title, "14"),
			pageTextBlock("name", 8, inkAccent, 1, tiny, "Montag"),
			pageTextBlock("count", 6, inkHot, 1, title, "3"),
			pageTextBlock("count-label", 5, inkDim, 1, tiny, "Termine"),
			pageTextBlock("next", 4, inkHot, 1, small, "17:30"),
			pageTextBlock("next-label", 3, inkDim, 1, tiny, "nächster"),
		}
	}
	shown := pg.Column("sample", blocks)

	in := pg.F.Inner
	if col == pageWide {
		rowH := in.Dy() / 5
		for i, d := range []string{"Di", "Mi", "Do", "Fr", "Sa"} {
			row := image.Rect(in.Min.X, in.Min.Y+i*rowH, in.Max.X, in.Min.Y+(i+1)*rowH)
			if i > 0 {
				r.pageFill(image.Rect(row.Min.X, row.Min.Y, row.Max.X, row.Min.Y+1), pg.In.Faint, 1)
			}
			r.pageRow(row.Inset(r.s(10)), r.small, r.small, d, fmt.Sprintf("%d° / %d°  %d%%", 7-i, 1-i, 60-10*i), pg.In)
			pg.Slot(fmt.Sprintf("sample.day.%d", i+1), image.Rect(row.Min.X+r.s(90), row.Min.Y, row.Min.X+r.s(150), row.Max.Y))
		}
	} else {
		cw, ch := in.Dx()/7, in.Dy()/5
		for i := 0; i <= 5; i++ {
			r.pageFill(image.Rect(in.Min.X, in.Min.Y+i*ch, in.Max.X-1, in.Min.Y+i*ch+1), pg.In.Faint, 1)
		}
		for i := 0; i < 35; i++ {
			r.text(r.tiny, fmt.Sprint(i%31+1), in.Min.X+(i%7)*cw+r.s(6), in.Min.Y+(i/7)*ch+r.s(24), pg.In.Hot)
		}
	}
	kh := min(r.s(42)*(100+max(r.textSize, 100))/200, pg.F.Head.Dy())
	area, kw := pg.F.Foot, r.s(150)
	if foot {
		kh = min(kh, area.Dy())
	} else {
		area = pg.F.Head
	}
	y := area.Min.Y + (area.Dy()-kh)/2
	for i, st := range []pageKeyState{pageKeyNormal, pageKeyDown, pageKeyChosen} {
		x := area.Max.X - (3-i)*kw - (2-i)*r.s(12)
		r.pageButton(image.Rect(x, y, x+kw, y+kh), []string{"Radar", "Gedrückt", "Gewählt"}[i], st, pg.In)
	}
	pg.Done()
	return pg, shown
}

// stray counts the pixels that are not the ground and are not in any of the areas given.
func stray(img *image.RGBA, ground color.RGBA, areas ...image.Rectangle) int {
	n := 0
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if img.RGBAAt(x, y) == ground {
				continue
			}
			in := false
			for _, a := range areas {
				in = in || (image.Point{x, y}).In(a)
			}
			if !in {
				n++
			}
		}
	}
	return n
}

// The sample page in both widths, at 100% and 150%, by day and by night, draws only in its areas: nothing in
// the ring's field, nothing between the areas, no word run out of its column or its row.
func TestPageSampleStaysInItsAreas(t *testing.T) {
	useCommand(t)
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		for _, col := range []pageCol{pageWide, pageNarrow} {
			for _, night := range []bool{false, true} {
				img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
				r := newRenderer(img)
				foot := col == pageWide
				pg, shown := pageSample(r, col, foot, night)
				f := pg.F
				name := fmt.Sprintf("%d%% col %d night %v", pct, col, night)
				if s := stray(img, pg.In.Ground, f.Head, f.Column, f.Scale, f.Board, f.Foot); s > 0 {
					t.Errorf("%s: %d pixels outside the areas", name, s)
				}
				if n, ok := onlyColor(img, f.Ring, pg.In.Ground); !ok {
					t.Errorf("%s: the ring's field has a pixel at %v", name, n)
				}
				if len(shown) == 0 {
					t.Errorf("%s: the column shows no block", name)
				}
				for _, s := range r.pageSlotsAt() {
					if s.At.Empty() || !s.At.In(f.Column) && !s.At.In(f.Board) {
						t.Errorf("%s: place %s at %v is in no area", name, s.Name, s.At)
					}
				}
			}
		}
	}
}

// The keys: the three states look unlike one another, and the key's edge stays in its rectangle (which
// is the tap area), and its two corners are cut.
func TestPageKeyStates(t *testing.T) {
	useCommand(t)
	b := image.Rect(100, 100, 300, 156)
	var shots [3][]byte
	for i, st := range []pageKeyState{pageKeyNormal, pageKeyDown, pageKeyChosen} {
		img := image.NewRGBA(image.Rect(0, 0, 400, 300))
		r := newRenderer(img)
		in := pageInks(false)
		fillCanvas(img, in.Ground)
		r.pageButton(b, "Radar", st, in)
		shots[i] = bytes.Clone(img.Pix)
		if s := stray(img, in.Ground, b); s > 0 {
			t.Errorf("state %d: %d pixels outside the key's rectangle", st, s)
		}
		// The cut corners keep the ground: the top left and the bottom right, not the other two.
		cut, solid := img.RGBAAt(b.Min.X+1, b.Min.Y+1), img.RGBAAt(b.Max.X-3, b.Min.Y+2)
		if cut != in.Ground || solid == in.Ground {
			t.Errorf("state %d: top left corner %v (want the ground), top right %v (want the key)", st, cut, solid)
		}
		if c := img.RGBAAt(b.Max.X-2, b.Max.Y-2); c != in.Ground {
			t.Errorf("state %d: bottom right corner is %v, want the ground", st, c)
		}
	}
	if bytes.Equal(shots[0], shots[1]) || bytes.Equal(shots[1], shots[2]) || bytes.Equal(shots[0], shots[2]) {
		t.Error("two of the key's states look the same")
	}
}

// A row keeps its value whole and cuts its name; a value wider than the row is cut and the name left out; a
// long text is cut with an ellipsis and fits.
func TestPageRowAndClip(t *testing.T) {
	useCommand(t)
	img := image.NewRGBA(image.Rect(0, 0, 600, 200))
	r := newRenderer(img)
	in := pageInks(false)
	fillCanvas(img, in.Ground)
	row := image.Rect(10, 10, 410, 60)
	// Past the smallest face (70%) the name is cut, and the value stays whole.
	least := r.pageScaled(r.small, 70)
	name, value := r.pageRow(row, r.small, r.small, strings.Repeat("Wochentag mit sehr langem Namen ", 4), "12° / 3°", in)
	if value != "12° / 3°" || name == "" || !strings.HasSuffix(name, "…") || r.width(least, name)+r.width(least, value) > row.Dx() {
		t.Errorf("name %q, value %q in a row %d wide", name, value, row.Dx())
	}
	name, value = r.pageRow(image.Rect(10, 70, 110, 120), r.small, r.small, "Name", "ein sehr langer Wert, der nicht passt", in)
	if name != "" || value == "" || r.width(least, value) > 100 {
		t.Errorf("a value wider than the row: name %q, value %q", name, value)
	}
	if got := r.pageFit(r.small, "kurz", 400); got != "kurz" {
		t.Errorf("a short text became %q", got)
	}
	if got := r.pageFit(r.small, strings.Repeat("Zeichen ", 30), 150); r.width(r.small, got) > 150 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long text became %q", got)
	}
	if s := stray(img, in.Ground, row, image.Rect(10, 70, 110, 120)); s > 0 {
		t.Errorf("%d pixels outside the rows", s)
	}
}

// The scale: a line at the right edge of its area, ticks to its left, a long one in every five, none past
// the area. The panel: its four corners lit in the accent, its middle a little lit and not the accent.
func TestPageScaleAndPanel(t *testing.T) {
	useCommand(t)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	in := pageInks(false)
	fillCanvas(img, in.Ground)
	a := pageFrame(show8Wide, show8High, pageWide, true, 100)
	r.pageScale(a.Scale, in)
	r.pagePanel(a.Board, in)
	if s := stray(img, in.Ground, a.Scale, a.Board); s > 0 {
		t.Errorf("%d pixels outside the scale and the board", s)
	}
	mid := a.Scale.Max.X - 4
	long, short := 0, 0
	for y := a.Scale.Min.Y; y < a.Scale.Max.Y; y++ {
		if img.RGBAAt(a.Scale.Max.X-1, y) != in.Line {
			t.Fatalf("the scale's line is broken at y %d", y)
		}
		if img.RGBAAt(mid, y) != in.Ground {
			short++
		}
		if img.RGBAAt(a.Scale.Min.X+2, y) != in.Ground {
			long++
		}
	}
	if long < 3 || short < 4*long {
		t.Errorf("ticks: %d reach the long mark, %d the short one", long, short)
	}
	for _, p := range []image.Point{{a.Board.Min.X + 1, a.Board.Min.Y + 1}, {a.Board.Max.X - 2, a.Board.Min.Y + 1}, {a.Board.Min.X + 1, a.Board.Max.Y - 2}, {a.Board.Max.X - 2, a.Board.Max.Y - 2}} {
		if c := img.RGBAAt(p.X, p.Y); c != in.Accent {
			t.Errorf("corner at %v is %v, want the accent %v", p, c, in.Accent)
		}
	}
	if c := img.RGBAAt(a.Board.Min.X+a.Board.Dx()/2, a.Board.Min.Y+a.Board.Dy()/2); c == in.Ground || c == in.Accent {
		t.Errorf("the board's middle is %v, want the ground a little lit", c)
	}
}

// With PAGES_FRAME_SHOTS set, the sample page is written there as PNGs, in the Jarvis skin on a Show 8, in
// German, with the ring at rest: to look at beside the draft.
func TestPageFrameShots(t *testing.T) {
	dir := os.Getenv("PAGES_FRAME_SHOTS")
	if dir == "" {
		t.Skip("PAGES_FRAME_SHOTS is not set")
	}
	useCommand(t)
	if err := config.Set().Screen().Language("de"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		for _, col := range []pageCol{pageWide, pageNarrow} {
			img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
			r := newRenderer(img)
			pg, _ := pageSample(r, col, col == pageWide, false)
			r.restRing(pg.F.Ring, time.Date(2026, 12, 14, 14, 7, 0, 0, time.Local), false)
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			name := map[pageCol]string{pageWide: "breit", pageNarrow: "schmal"}[col]
			if pct > 0 {
				name += fmt.Sprintf("-%d", pct)
			}
			if err := os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
