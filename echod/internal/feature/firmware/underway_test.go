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
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// installs stands in for the channel and the installer: version is offered, and every install runs
// through run. It returns the device's config file and how many installs were started.
func installs(t *testing.T, version *string, run func(ctx context.Context, phase func(string)) error) (path string, started *int) {
	t.Helper()
	quietDevice(t)
	path = filepath.Join(t.TempDir(), "state.json")
	t.Cleanup(config.UseWithRestore(path))
	set := config.Set().Update()
	if err := set.AutoInstall(true); err != nil {
		t.Fatal(err)
	}
	if err := set.AutoTime(config.InstallWhenIdle); err != nil {
		t.Fatal(err)
	}
	fetch, install, boot, pending := fetchManifest, installUpdate, bootID, pendingSwitch
	clock, settle := timeNow, resumeSettle
	t.Cleanup(func() {
		fetchManifest, installUpdate, bootID, pendingSwitch = fetch, install, boot, pending
		timeNow, resumeSettle = clock, settle
	})
	bootID = func() string { return "boot-1" }
	pendingSwitch = func() bool { return false }
	resumeSettle = time.Millisecond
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

// A daemon that starts with an update waiting for its restart takes it up, holding as the install did:
// only one switched to since this boot. After a power cut, or a switch that did not take, nothing.
func TestAWaitingRestartIsTakenUpAfterADaemonRestart(t *testing.T) {
	version := "v99.0.0"
	var held []bool
	_, started := installs(t, &version, func(ctx context.Context, _ func(string)) error {
		held = append(held, update.HoldIn(ctx) != nil)
		return nil
	})
	fetchManifest = func(context.Context, update.Channel) (update.Manifest, error) {
		t.Error("asked the channel with the update already in place")
		return update.Manifest{}, nil
	}
	pendingSwitch = func() bool { return true }
	u := newFirmware()

	u.resumeSwitch(context.Background()) // switched to by nobody this boot
	noteSwitched(version)
	bootID = func() string { return "boot-2" }
	u.resumeSwitch(context.Background()) // switched to before the reboot
	if *started != 0 {
		t.Fatalf("%d restarts of a switch from before this boot", *started)
	}
	u.Install(update.WithHold(context.Background(), autoHold()))
	if *started != 0 {
		t.Fatal("installing by itself restarted into it")
	}
	u.Install(context.Background())
	if *started != 1 || held[0] {
		t.Fatalf("pressing Install: %d, held %v", *started, held)
	}

	bootID = func() string { return "boot-1" }
	pendingSwitch = func() bool { return false }
	u.resumeSwitch(context.Background()) // nothing pending
	pendingSwitch = func() bool { return true }
	u.resumeSwitch(context.Background())
	if *started != 2 || !held[1] {
		t.Errorf("taken up: %d, held %v", *started, held)
	}
	if u.Failed() != "" {
		t.Errorf("failed %q", u.Failed())
	}

	// And it is the loop installing by itself that does it, first thing.
	taken := make(chan struct{})
	installUpdate = func(context.Context, update.Manifest, func(float32), func(string)) error {
		close(taken)
		return nil
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { defer close(ended); u.autoLoop(ctx) }()
	select {
	case <-taken:
	case <-time.After(10 * time.Second):
		t.Error("the loop did not take it up")
	}
	stop()
	<-ended
}

// The settings hold an install under way as use does: switched off, and Overnight once the hours are
// over, until the next night.
func TestTheSettingsHoldAWaitingRestart(t *testing.T) {
	version := "v99.0.0"
	installs(t, &version, func(context.Context, func(string)) error { return nil })
	set := config.Set().Update()
	at := func(day, hour, minute int) {
		timeNow = func() time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.Local) }
	}
	hold := autoHold()
	check := func(what string, want bool) {
		t.Helper()
		if got := hold.Busy(); got != want {
			t.Errorf("%s: held %v, want %v", what, got, want)
		}
	}

	at(10, 12, 0)
	check("when idle, at noon", false)
	set.AutoInstall(false)
	check("switched off", true)
	set.AutoInstall(true)
	check("switched on again", false)

	set.AutoTime(config.InstallOvernight)
	check("overnight, at noon", true)
	at(11, 4, 59)
	check("overnight, 4:59", false)
	at(11, 5, 0)
	check("overnight, 5:00", true)
	at(11, 23, 0)
	check("overnight, 23:00", true)
	at(12, 2, 0)
	check("the next night", false)
}

// A release that did come up is forgotten: an older one put on by hand later does not hold it back.
func TestAReleaseThatCameUpIsForgotten(t *testing.T) {
	version := "v99.0.0"
	installs(t, &version, func(context.Context, func(string)) error { return nil })
	running := layout.Version
	t.Cleanup(func() { layout.Version = running })

	noteSwitched(version)
	confirmTried() // still the old one: the restart has not come
	if config.Get().Update.Tried != version {
		t.Fatal("forgotten before it ran")
	}
	layout.Version, bootID = version, func() string { return "boot-2" }
	u := newFirmware()
	u.holdWhatDidNotStayUp()
	confirmTried()
	layout.Version, bootID = "v98.0.0", func() string { return "boot-3" }
	u.holdWhatDidNotStayUp()
	if c := config.Get().Update; c.HeldBack != "" || c.Tried != "" {
		t.Errorf("held back %q, tried %q", c.HeldBack, c.Tried)
	}
}
