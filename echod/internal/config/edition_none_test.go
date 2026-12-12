//go:build dot || spot || panel

package config

import (
	"os"
	"testing"
)

// The Dot's, the Spot's and the Panel's builds keep upstream's defaults: nothing is set, nothing is
// marked, nothing is written, whichever way the device starts.
func TestOtherBuildsPresetNothing(t *testing.T) {
	if _, ok := EditionPreset(); ok {
		t.Fatal("this build has a preset")
	}
	for _, fresh := range []bool{true, false} {
		st, path := editionStore(t, `{"security":{"ssh":true}}`)
		before, _ := os.ReadFile(path)
		done, err := st.Set().Edition().Apply(fresh)
		if err != nil || done {
			t.Fatalf("fresh %v: Apply: %v, %v", fresh, done, err)
		}
		c := st.Get()
		if c.Screen.Skin != "" || c.Screen.TurnStyle != "" || c.Screen.ClockStyle != "" || c.Screen.Font != "" ||
			c.Screen.Theme != DefaultTheme || c.Wake.Slot(0).ID != DefaultWakeID || c.Edition.Applied != "" {
			t.Errorf("fresh %v: the build set something: %+v", fresh, c.Screen)
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Errorf("fresh %v: the file was written: %s", fresh, after)
		}
	}
}
