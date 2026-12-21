//go:build !dot && !spot && !panel

package display

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/fonts"
	"github.com/HuskerMinion/techo5/echod/internal/lib/palette"
)

// The edition's preset (config.EditionPreset) names things by their saved values, which config can not
// check: each has to be something this build offers, or a device would be set to a skin, a turn screen,
// a clock, a theme or a font that reads as none.
func TestTheEditionsPresetNamesRealChoices(t *testing.T) {
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	look, ok := config.EditionPreset()
	if !ok {
		t.Fatal("this build has no preset")
	}
	if !slices.ContainsFunc(skinList(), func(c skinChoice) bool { return c.value == look.Skin }) {
		t.Errorf("the skin %q is not offered", look.Skin)
	}
	if !slices.ContainsFunc(turnStyles, func(s turnStyle) bool { return s.value == look.TurnStyle }) {
		t.Errorf("the turn screen %q is not offered", look.TurnStyle)
	}
	if !slices.ContainsFunc(clockStyles, func(c clockStyleChoice) bool { return c.value == look.ClockStyle }) {
		t.Errorf("the clock style %q is not offered", look.ClockStyle)
	}
	if !slices.ContainsFunc(palette.Presets, func(p palette.Preset) bool { return p.Name == look.Theme }) {
		t.Errorf("the theme %q is not offered", look.Theme)
	}
	if !fonts.Known(look.Font) {
		t.Errorf("the font %q is not offered", look.Font)
	}
	if look.Skin == "" || look.TurnStyle == "" || look.ClockStyle == "" || look.Font == "" {
		t.Errorf("the preset leaves a look setting empty: %+v", look)
	}

	// With the preset on, the screen is in the skin, the turn screen and the clock the preset names.
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	if _, err := config.Set().Edition().Apply(true); err != nil {
		t.Fatal(err)
	}
	if skin() != look.Skin || currentTurnStyle().value != look.TurnStyle || clockStyle() != look.ClockStyle {
		t.Errorf("the screen wears %q, %q, %q", skin(), currentTurnStyle().value, clockStyle())
	}
}
