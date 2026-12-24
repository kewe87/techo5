//go:build !panel

package firmware

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// What autoInstall does with what its look finds: installs it, leaves a release rolled back from
// alone, and waits when the device came into use while it looked.
func TestAutoInstallLooksAgainBeforeItInstalls(t *testing.T) {
	// A build for this PC under every name a device build asks by.
	newer := update.Manifest{Version: "v99.0.0", Binaries: map[string]update.Binary{}}
	for _, of := range []string{"", "-dot", "-spot", "-cannoli", "-brownie", "-churro", "-donut", "-laser"} {
		newer.Binaries[runtime.GOARCH+of] = update.Binary{}
	}
	for _, c := range []struct {
		name            string
		heldBack        string
		usedWhileLooked bool
		installs        int
		done            bool
	}{
		{name: "quiet", installs: 1, done: true},
		{name: "rolled back from", heldBack: "v99.0.0", done: true},
		{name: "came into use", usedWhileLooked: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			quietDevice(t)
			t.Cleanup(config.UseWithRestore(filepath.Join(t.TempDir(), "state.json")))
			if err := config.Set().Update().HeldBack(c.heldBack); err != nil {
				t.Fatal(err)
			}
			fetch, install := fetchManifest, installByItself
			t.Cleanup(func() { fetchManifest, installByItself = fetch, install })
			installs := 0
			installByItself = func(*Firmware, context.Context) { installs++ }
			fetchManifest = func(context.Context, update.Channel) (update.Manifest, error) {
				if c.usedWhileLooked {
					trackPlaying = func() bool { return true }
				}
				return newer, nil
			}
			u := &Firmware{entity: &esphome.Update{}}
			done := u.autoInstall(context.Background())
			if u.Offered() != "v99.0.0" {
				t.Fatalf("the look offers %q: the test's manifest does not serve this build", u.Offered())
			}
			if done != c.done || installs != c.installs {
				t.Errorf("done %v with %d installs, want %v with %d", done, installs, c.done, c.installs)
			}
		})
	}
}
