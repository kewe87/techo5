//go:build !dot && !spot

package display

import (
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addonhost"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

func TestCompleteLook(t *testing.T) {
	h := useTurnHost(t, addonapi.TurnAbove)
	h.styles = []addonhost.TurnStyle{{ID: "orbit", Name: "Orbit"}, {ID: "turnonly", Name: "Turn only"}}
	was, mic := addonSkinsNow.Load(), hasMicrophone
	t.Cleanup(func() { addonSkinsNow.Store(was); hasMicrophone = mic })
	hasMicrophone = func() bool { return true }
	table := func(more ...skinChoice) {
		addonSkinsNow.Store(&addonSkinTable{all: append(slices.Clone(skins), more...)})
	}
	row := func() string {
		for _, r := range completeLookRows() {
			return r.value
		}
		return ""
	}
	table(skinChoice{label: "Skin only", value: addonSkinPrefix + "skinonly"})
	if _, ok := completeLookPicker(); ok || row() != "" {
		t.Error("offered without an add-on that has both")
	}
	orbit := skinChoice{label: "Orbit", value: addonSkinPrefix + "orbit"}
	table(skinChoice{label: "Skin only", value: addonSkinPrefix + "skinonly"}, orbit)
	own := tr("own_choice")
	if p, ok := completeLookPicker(); !ok || !slices.Equal(p.opts, []string{own, "Orbit"}) || p.cur != 0 || row() != own {
		t.Fatalf("the list is %+v, the row %q", p, row())
	}
	set := func(skin, turn string) {
		t.Helper()
		if err := config.Set().Screen().Skin(skin); err != nil {
			t.Fatal(err)
		}
		if err := config.Set().Screen().TurnStyle(turn); err != nil {
			t.Fatal(err)
		}
	}
	is := func(when, skin, turn, shown string) {
		t.Helper()
		if c := config.Get().Screen; c.Skin != skin || c.TurnStyle != turn || row() != shown {
			t.Errorf("%s: skin %q, turn screen %q, shown as %q", when, c.Skin, c.TurnStyle, row())
		}
	}
	set(skinHAL, "wave")
	setCompleteLook(nil, nil, false, "Gone")
	is("a look that has gone", skinHAL, "wave", own)
	setCompleteLook(nil, nil, false, "Orbit")
	is("put on", orbit.value, addonStylePrefix+"orbit", "Orbit")
	setCompleteLook(nil, nil, true, "")
	is("the own choice back", skinHAL, "wave", own)
	setCompleteLook(nil, nil, true, "")
	is("the own choice again", skinHAL, "wave", own)
	setCompleteLook(nil, nil, false, "Orbit")
	set(orbit.value, "orb")
	is("one part changed", orbit.value, "orb", own)
	hasMicrophone = func() bool { return false }
	if row() != "" {
		t.Error("offered on a screen that has no turn")
	}
}
