package config

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// Devices in one house may go by different product names; a settings file of one restores on the other.
func TestSettingsMoveBetweenProductNames(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	for _, way := range [][2]string{{"TECHO5", "Reverbox"}, {"Reverbox", "TECHO5"}} {
		layout.Product = way[0]
		c := Defaults()
		c.Speaker.Volume++
		file, err := Export(c, "Echo 2 (radar)", "v1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		layout.Product = way[1]
		r, err := Restored(Defaults(), file, "Echo 2 (radar)")
		if err != nil {
			t.Fatalf("%s to %s: %v", way[0], way[1], err)
		}
		if len(r.Changed) == 0 {
			t.Errorf("%s to %s: nothing restored", way[0], way[1])
		}
	}
}
