package firmware

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// idleRun looks at the device every useLook from from to to, as autoLoop does, and returns when an
// install was first due, zero for never.
func idleRun(w *idleWait, from, to time.Time, offered string) time.Time {
	for now := from; !now.After(to); now = now.Add(useLook) {
		if w.due(now, offered) {
			return now
		}
	}
	return time.Time{}
}

func idleTest(t *testing.T) (at func(h, m int) time.Time) {
	t.Helper()
	quietDevice(t)
	t.Cleanup(config.UseWithRestore(filepath.Join(t.TempDir(), "state.json")))
	return func(h, m int) time.Time { return time.Date(2026, 9, 30, h, m, 0, 0, time.Local) }
}

// By day, after half an hour of quiet.
func TestWhenIdleInstallsAfterHalfAnHourOfQuiet(t *testing.T) {
	at := idleTest(t)
	var w idleWait
	if got := idleRun(&w, at(14, 0), at(15, 0), "v99.0.0"); !got.Equal(at(14, 30)) {
		t.Errorf("due at %v, want 14:30", got)
	}
}

func TestWhenIdleInstallsNothingThatIsNotOffered(t *testing.T) {
	at := idleTest(t)
	var w idleWait
	if got := idleRun(&w, at(14, 0), at(16, 0), ""); !got.IsZero() {
		t.Errorf("due at %v with nothing offered", got)
	}
}

// Any use breaks the quiet, and the half hour starts over once it is over.
func TestWhenIdleStartsOverAfterAnyUse(t *testing.T) {
	at := idleTest(t)
	for name := range uses(at(14, 20)) {
		if name == "the screen touched lately" {
			continue // a touch is a moment, not a use that goes on: the test below
		}
		t.Run(name, func(t *testing.T) {
			quietDevice(t)
			var w idleWait
			if got := idleRun(&w, at(14, 0), at(14, 19), "v99.0.0"); !got.IsZero() {
				t.Fatalf("due already at %v", got)
			}
			// In use from 14:20 to 14:40, well past the half hour the first quiet would have made.
			for now := at(14, 20); !now.After(at(14, 40)); now = now.Add(useLook) {
				uses(now)[name]()
				if w.due(now, "v99.0.0") {
					t.Fatalf("due at %v, while in use", now)
				}
			}
			quietDevice(t)
			got := idleRun(&w, at(14, 40).Add(useLook), at(16, 0), "v99.0.0")
			if late := got.Sub(at(15, 10)); late < 0 || late > useLook {
				t.Errorf("due at %v after the use ended at 14:40, want 15:10", got)
			}
		})
	}
}

// A tap between two looks counts from when it was, not from when it was looked at.
func TestWhenIdleWaitsHalfAnHourFromATouch(t *testing.T) {
	at := idleTest(t)
	lastTouch = func(now time.Time) time.Time {
		if tap := at(14, 20); !now.Before(tap) {
			return tap
		}
		return time.Time{}
	}
	var w idleWait
	if got := idleRun(&w, at(14, 0), at(16, 0), "v99.0.0"); !got.Equal(at(14, 50)) {
		t.Errorf("due at %v, want 14:50", got)
	}
}

func TestWhenIdleTriesAgainAfterSixHours(t *testing.T) {
	at := idleTest(t)
	var w idleWait
	first := idleRun(&w, at(8, 0), at(9, 0), "v99.0.0")
	if !first.Equal(at(8, 30)) {
		t.Fatalf("first due at %v, want 8:30", first)
	}
	if got := idleRun(&w, first.Add(useLook), at(20, 0), "v99.0.0"); !got.Equal(at(14, 30)) {
		t.Errorf("tried again at %v, want 14:30", got)
	}
}

// A boot that rolled an update back does not put it straight back in.
func TestWhenIdleWaitsAfterABootThatRolledBack(t *testing.T) {
	at := idleTest(t)
	w := newIdleWait(at(8, 0), "v99.0.0")
	if got := idleRun(&w, at(8, 0), at(20, 0), "v99.0.0"); !got.Equal(at(14, 0)) {
		t.Errorf("due at %v, want 14:00", got)
	}
	if w := newIdleWait(at(8, 0), ""); !w.triedAt.IsZero() {
		t.Errorf("an ordinary boot counts as an attempt at %v", w.triedAt)
	}
}

func TestWhenIdleLeavesAReleaseRolledBackFrom(t *testing.T) {
	at := idleTest(t)
	if err := config.Set().Update().HeldBack("v99.0.0"); err != nil {
		t.Fatal(err)
	}
	var w idleWait
	if got := idleRun(&w, at(14, 0), at(20, 0), "v99.0.0"); !got.IsZero() {
		t.Errorf("due at %v for the release rolled back from", got)
	}
	if got := idleRun(&w, at(20, 0), at(21, 0), "v99.0.1"); got.IsZero() {
		t.Error("a newer release is not installed")
	}
}

// Hourly, and a little later by chance, only for updates that install when idle; daily otherwise.
func TestHowOftenItLooks(t *testing.T) {
	for _, c := range []config.Update{
		{},
		{AutoInstall: true},
		{AutoTime: config.InstallWhenIdle},
	} {
		if got := checkWait(c); got != checkEvery {
			t.Errorf("%+v: %v, want %v", c, got, checkEvery)
		}
	}
	for range 100 {
		got := checkWait(config.Update{AutoInstall: true, AutoTime: config.InstallWhenIdle})
		if got < idleCheckEvery || got >= idleCheckEvery+idleCheckSpread {
			t.Fatalf("when idle: %v", got)
		}
	}
}

// The setting is kept, shown, and wakes the schedule.
func TestChoosingWhenUpdatesInstall(t *testing.T) {
	t.Cleanup(config.UseWithRestore(filepath.Join(t.TempDir(), "state.json")))
	u := &Firmware{rescheduled: make(chan struct{}, 1)}
	u.buildAuto()
	u.Restore(config.Get())
	if got := u.autoWhen.Get(); got != "Overnight" {
		t.Errorf("shown as %q before anything was chosen", got)
	}
	u.SetAutoInstallTime(config.InstallWhenIdle)
	if u.AutoInstallTime() != config.InstallWhenIdle || u.autoWhen.Get() != "When idle" {
		t.Errorf("chose When idle: saved %q, shown %q", u.AutoInstallTime(), u.autoWhen.Get())
	}
	select {
	case <-u.rescheduled:
	default:
		t.Error("the schedule was not woken")
	}
}
