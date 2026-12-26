package addons

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/lib/peeruid"
)

// The device's add-ons come with this edition's own source and with the maps the switches are kept in;
// without either nothing else fails until a device runs it.
func TestGetIsComplete(t *testing.T) {
	trusted := peeruid.Trusted
	t.Cleanup(func() { peeruid.Trusted = trusted })

	f := Get()
	if f.edition == nil || f.edition.ID != editionSource.ID {
		t.Error("this edition's own add-on source is not set")
	}
	if f.entities == nil || f.summarized == nil || f.switches == nil || f.wanted == nil {
		t.Error("a map of the add-ons' entities is not made")
	}
}
