//go:build !dot && !spot

package display

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// The tests of visus-nachbesserung-1.md, Auftrag A, one or more to a point; each is red without its change.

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
