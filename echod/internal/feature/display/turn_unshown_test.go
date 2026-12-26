//go:build !dot

package display

import (
	"path/filepath"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// A turn whose wake word is still being checked leaves the screen as it was (voice.State.Unshown).
func TestAnUnshownTurnLeavesTheScreen(t *testing.T) {
	useConfig(t, filepath.Join(t.TempDir(), "config.json"))
	d := &Display{poke: make(chan struct{}, 1), view: voice.State{Phase: "idle", Reply: "earlier"}}

	d.changed(voice.State{Phase: "listening", Unshown: true})
	d.changed(voice.State{Phase: "idle", Unshown: true})
	if d.view.Phase != "idle" || d.view.Reply != "earlier" || !d.viewAt.IsZero() || len(d.poke) != 0 {
		t.Fatalf("view=%+v at=%v woken=%d, want untouched", d.view, d.viewAt, len(d.poke))
	}

	d.changed(voice.State{Phase: "listening"})
	if d.view.Phase != "listening" || d.viewAt.IsZero() {
		t.Fatalf("view=%+v, want the shown turn", d.view)
	}
}
