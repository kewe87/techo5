//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The tests of visus-nachbesserung-1.md, Auftrag A, one or more to a point; each is red without its change.

// Point 2: at night, in every skin, the words that wait are at least half as bright as the text, and the notes and the
// warnings are in the brightest, the text's; by day the notes are in the warm, as they were.
func TestFixNightInksReadable(t *testing.T) {
	useCommand(t)
	for _, skin := range []string{skinNone, skinLCARS, skinEInk, skinSynthwave, skinHAL, skinC64, skinBASIC, skinControl, skinPrairie, skinPlain, skinEarthrise, skinFieldNotes, skinJarvis} {
		skinPreview = skin
		applyTheme(current())
		night, day := visuInks(true), visuInks(false)
		if 2*visuLum(night.Dim) < visuLum(night.Hot) {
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
	plan := r.radarFootPlan(newVisuPage(r, visuWide, true, true), radarScene(nil, true, home.AlertView{}).radar, 4, r.weatherButton())
	if plan.Note == "" {
		t.Fatal("no note in the foot")
	}
	hot := visuInks(true).Hot
	line := image.Rect(plan.Area.Min.X, plan.Top, plan.Area.Max.X, plan.Top+plan.Step)
	if n := countNear(img, line, hot, 24); n < 20 {
		t.Errorf("the note is not in the brightest: %d pixels near %v", n, hot)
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

// Point 6: a key is as wide as its label and its padding need, at least visuFootKeyMin units in the foot, and grows
// to the left (its right end stays the foot's); the tap area is the drawn key. Long labels ("Vorhersage" at 150%)
// are shown whole.
func TestFixKeysAreAsWideAsTheirLabel(t *testing.T) {
	useCommand(t)
	if visuHeadKeyMin != 100 || visuFootKeyMin != 150 || visuWindowKeyMin != 100 {
		t.Fatalf("the least widths are %d, %d, %d", visuHeadKeyMin, visuFootKeyMin, visuWindowKeyMin)
	}
	grew := false
	for _, lang := range []string{"", "de", "fr", "pl", "ja", "tr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		for _, pct := range []int{0, 150} {
			_ = config.Set().Screen().TextSize(pct)
			img, r := visuDraw(visuWeather())
			b, a := r.weatherButton(), visuFrame(r.w, r.h, visuWide, true, pct)
			if b.Dx() < r.s(visuFootKeyMin) || b.Max.X != a.Foot.Max.X || b.Dx() > a.Foot.Dx()/2 {
				t.Errorf("%q %d%%: the key %v in the foot %v", lang, pct, b, a.Foot)
			}
			if b.Dx() > r.s(visuFootKeyMin) {
				grew = true
			}
			for _, label := range []string{tr("ui_radar"), tr("ui_forecast"), tr("close")} {
				if need := r.width(r.faces().button, label) + b.Dy()/2; need > b.Dx() {
					t.Errorf("%q %d%%: %q needs %d, the key is %d wide", lang, pct, label, need, b.Dx())
				}
			}
			if shown := r.visuKey(b, tr("ui_forecast"), visuKeyNormal, visuInks(false)); shown != tr("ui_forecast") {
				t.Errorf("%q %d%%: the key says %q for %q", lang, pct, shown, tr("ui_forecast"))
			}
			if got := drawnBox(img, b.Inset(-r.s(8)), visuInks(false).Ground); got.Empty() || !boxNear(got, b, 1) {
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
