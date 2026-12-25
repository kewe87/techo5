//go:build dot && !cannoli

package portal

import (
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// The hotspot is named for the product, and a screenless device says that name.
func TestTheHotspotIsNamedForTheProduct(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })

	layout.Product = "TECHO5"
	plain, _ := clipSamples(clipName)
	if got := ssidFor("aa:bb:cc:dd:ab:12"); got != "TECHO5-AB12" {
		t.Errorf("hotspot %q", got)
	}

	layout.Product = "Reverbox"
	if got := ssidFor("aa:bb:cc:dd:ab:12"); got != "Reverbox-AB12" {
		t.Errorf("hotspot %q", got)
	}
	own, ok := clipSamples(clipName)
	if !ok || slices.Equal(own, plain) {
		t.Error("the spoken name is still TECHO5's")
	}

	layout.Product = "NoRecording"
	if got, ok := clipSamples(clipName); !ok || !slices.Equal(got, plain) {
		t.Error("a product without a clip of its own says nothing")
	}
}
