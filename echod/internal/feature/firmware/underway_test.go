//go:build !panel

package firmware

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// installs stands in for the channel and the installer: version is offered, and every install runs
// through run. It returns the device's config file and how many installs were started.
func installs(t *testing.T, version *string, run func(ctx context.Context, phase func(string)) error) (path string, started *int) {
	t.Helper()
	quietDevice(t)
	path = filepath.Join(t.TempDir(), "state.json")
	t.Cleanup(config.UseWithRestore(path))
	fetch, install, boot := fetchManifest, installUpdate, bootID
	t.Cleanup(func() { fetchManifest, installUpdate, bootID = fetch, install, boot })
	bootID = func() string { return "boot-1" }
	fetchManifest = func(context.Context, update.Channel) (update.Manifest, error) {
		// A build for this PC under every name a device build asks by.
		m := update.Manifest{Version: *version, Binaries: map[string]update.Binary{}}
		for _, of := range []string{"", "-dot", "-spot", "-cannoli", "-brownie", "-churro", "-donut", "-laser"} {
			m.Binaries[runtime.GOARCH+of] = update.Binary{}
		}
		return m, nil
	}
	started = new(int)
	installUpdate = func(ctx context.Context, _ update.Manifest, _ func(float32), phase func(string)) error {
		*started++
		return run(ctx, phase)
	}
	return path, started
}

func newFirmware() *Firmware {
	return &Firmware{entity: &esphome.Update{}, status: &esphome.TextSensor{}, events: &esphome.Event{}}
}

// An automatic install is asked again while it runs, one somebody pressed Install for is not; and one
// put off counts as not tried, so it is tried again, and is not reported as a failure.
func TestAnInstallByItselfIsPutOffAndTriedAgain(t *testing.T) {
	version := "v99.0.0"
	_, started := installs(t, &version, func(ctx context.Context, _ func(string)) error {
		hold := update.HoldIn(ctx)
		if hold == nil {
			return nil
		}
		// Use begins while it downloads.
		trackPlaying = func() bool { return true }
		return update.PutOffIfHeld(ctx)
	})
	u := newFirmware()
	if u.autoInstall(context.Background()) {
		t.Error("an install put off counts as tried")
	}
	if *started != 1 || u.Failed() != "" {
		t.Errorf("%d installs, failed %q", *started, u.Failed())
	}
	if on, _ := u.Installing(); on {
		t.Error("still shown as installing")
	}
	trackPlaying = func() bool { return false }
	installUpdate = func(context.Context, update.Manifest, func(float32), func(string)) error { *started++; return nil }
	if !u.autoInstall(context.Background()) || *started != 2 {
		t.Errorf("not tried again: %d installs", *started)
	}
	installUpdate = func(ctx context.Context, _ update.Manifest, _ func(float32), _ func(string)) error {
		if update.HoldIn(ctx) != nil {
			t.Error("an install somebody asked for carries a hold")
		}
		return nil
	}
	u.Install(context.Background())
}

// While an automatic install holds its restart back, nothing shows it as under way, and pressing
// Install releases it.
func TestPressingInstallReleasesAWaitingRestart(t *testing.T) {
	version := "v99.0.0"
	waiting, restarted := make(chan struct{}), make(chan struct{})
	_, _ = installs(t, &version, func(ctx context.Context, phase func(string)) error {
		hold := update.HoldIn(ctx)
		if hold == nil {
			return update.ErrInstalling
		}
		trackPlaying = func() bool { return true }
		phase("rebooting-in-3")
		phase(update.WaitingStep)
		close(waiting)
		for deadline := time.Now().Add(10 * time.Second); update.PutOffIfHeld(ctx) != nil; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Error("never released")
				break
			}
		}
		close(restarted)
		return nil
	})
	u := newFirmware()
	var shown []bool
	u.SetProgressListener(func(active bool, _ float32, _, _, _ string) { shown = append(shown, active) })
	done := make(chan struct{})
	go func() { defer close(done); u.autoInstall(context.Background()) }()
	<-waiting
	if on, _ := u.Installing(); on {
		t.Error("a waiting restart is shown as installing")
	}
	if len(shown) == 0 || shown[len(shown)-1] {
		t.Errorf("the dialog was not taken down: %v", shown)
	}
	select {
	case <-restarted:
		t.Fatal("went on while in use, with nobody asking")
	case <-time.After(20 * time.Millisecond):
	}
	u.Install(context.Background())
	<-done
}

// A rootfs slot that does not come up goes back without a word. The next boot sees it runs something
// older than what was switched to, and that release is not installed by itself again, however often the
// device restarts; a newer one is.
func TestAReleaseThatDidNotStayUpIsNotInstalledAgain(t *testing.T) {
	version := "v99.0.0"
	path, started := installs(t, &version, func(_ context.Context, phase func(string)) error {
		phase("rebooting-in-3")
		return nil
	})
	u := newFirmware()
	u.autoInstall(context.Background())
	if c := config.Get().Update; c.Tried != version || c.TriedBoot != "boot-1" {
		t.Fatalf("switched to %q in %q", c.Tried, c.TriedBoot)
	}
	// The daemon restarting in the same boot says nothing: the new slot is still to come.
	u.holdWhatDidNotStayUp()
	if heldBack(version) {
		t.Fatal("held back before any reboot")
	}
	for _, boot := range []string{"boot-2", "boot-3"} {
		bootID = func() string { return boot }
		t.Cleanup(config.UseWithRestore(path)) // the config as it is read after a restart
		u = newFirmware()
		u.holdWhatDidNotStayUp()
		u.autoInstall(context.Background())
		if !heldBack(version) || *started != 1 {
			t.Fatalf("%s: held back %v, %d installs", boot, heldBack(version), *started)
		}
	}
	version = "v99.0.1"
	u.autoInstall(context.Background())
	if *started != 2 {
		t.Error("a newer release is not installed")
	}
}

// A swapped binary rolled back by the boot hook says so itself.
func TestABootThatRolledBackHoldsTheReleaseBack(t *testing.T) {
	t.Cleanup(config.UseWithRestore(filepath.Join(t.TempDir(), "state.json")))
	for _, c := range []struct {
		rolledBack string
		held       string
	}{
		{rolledBack: "v99.0.0", held: "v99.0.0"},
		{rolledBack: "v98.0.0", held: "v99.0.0"}, // an older one does not lower the hold
		{rolledBack: "1", held: "v99.0.0"},       // the hook knew no version
	} {
		u := newFirmware()
		u.rolledBack = c.rolledBack
		u.holdWhatDidNotStayUp()
		if got := config.Get().Update.HeldBack; got != c.held {
			t.Errorf("after %q: held back %q, want %q", c.rolledBack, got, c.held)
		}
	}
}

// What an install under way asks: use, and a little after it.
func TestAWaitingRestartGivesUseAMomentAfterItEnds(t *testing.T) {
	quietDevice(t)
	installRunning = func() bool { return true } // its own
	busy := busyUnderWay()
	if busy() {
		t.Fatal("its own install counts as use")
	}
	trackPlaying = func() bool { return true }
	if !busy() {
		t.Fatal("a track playing does not")
	}
	trackPlaying = func() bool { return false }
	if !busy() {
		t.Error("free the moment the track stopped")
	}
	was := settleAfter
	t.Cleanup(func() { settleAfter = was })
	settleAfter = 0
	if busy() {
		t.Error("never free again")
	}
}
