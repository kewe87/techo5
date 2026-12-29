package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"
)

// noKeyFiles is a device with no key and no marker, on a network, with windows counted in the lengths
// given.
func noKeyFiles(t *testing.T, window, tick time.Duration) {
	t.Helper()
	adoptFiles(t)
	oldMarker, oldOnline, oldFor, oldTick := adoptMarker, adoptOnline, firstWindowFor, windowTick
	adoptMarker = filepath.Join(filepath.Dir(keyFile), "adopt-on-first-start")
	adoptOnline, firstWindowFor, windowTick = func() bool { return true }, window, tick
	t.Cleanup(func() {
		adoptMarker, adoptOnline, firstWindowFor, windowTick = oldMarker, oldOnline, oldFor, oldTick
	})
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
}

// windowAPI is an API whose window's timer ends with the test.
func windowAPI(t *testing.T) *API {
	t.Helper()
	a := newTestAPI()
	t.Cleanup(a.endWindow)
	return a
}

// randomKey is the key on flash when there is one that is not the zero key.
func randomKey(t *testing.T) *esphome.PSK {
	t.Helper()
	if _, err := os.Stat(keyFile); err != nil {
		return nil
	}
	k, err := loadPSK(keyFile)
	if err != nil || k.IsZero() {
		t.Fatalf("the key on flash is %v (%v), want none or a random one", k, err)
	}
	return k
}

// A device with no key and nothing else to say so takes a Home Assistant only for a window, which
// shuts with a random key the server is then given.
func TestADeviceWithNoKeyGetsAWindowThatShuts(t *testing.T) {
	noKeyFiles(t, 200*time.Millisecond, 20*time.Millisecond)
	a := windowAPI(t)
	startFirst(t, context.Background(), a, esphome.Unprovisioned())
	select {
	case <-a.firstWindow:
	case <-time.After(5 * time.Second):
		t.Fatal("no window started")
	}
	if a.AdoptionOpenUntil().IsZero() && randomKey(t) == nil {
		t.Fatal("no window is open")
	}
	select {
	case <-a.reconnect:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never shut")
	}
	kept := randomKey(t)
	if kept == nil {
		t.Fatal("the window shut with no key kept")
	}
	if got := a.takeNextPSK(); got == nil || *got != *kept {
		t.Errorf("the server was given %v, want the key kept", got)
	}
	if !a.AdoptionOpenUntil().IsZero() {
		t.Error("the window still says it is open")
	}
	if _, err := os.Stat(adoptPath); !os.IsNotExist(err) {
		t.Error("the window was left written down")
	}
}

// A restart in the window goes on with what was left of it, less the tick a restart costs.
func TestARestartInTheWindowGoesOnFromWhatWasLeft(t *testing.T) {
	noKeyFiles(t, 10*time.Minute, time.Minute)
	first := windowAPI(t)
	if _, err := first.openFirstWindow(); err != nil {
		t.Fatal(err)
	}
	first.endWindow() // the power goes

	a := windowAPI(t)
	if got := a.resumeAdoption(esphome.Unprovisioned()); !got.IsZero() {
		t.Fatal("a restart in the window shut it")
	}
	startFirst(t, context.Background(), a, esphome.Unprovisioned())
	if a.firstWindow != nil {
		t.Error("a window kept across a restart was started afresh")
	}
	left := time.Until(a.AdoptionOpenUntil())
	if left > 9*time.Minute || left < 8*time.Minute {
		t.Errorf("%v left after the restart, want about 9m", left)
	}
}

// Pulling the power over and over uses the window up: it does not begin again each time.
func TestPowerCutsDoNotDrawTheWindowOut(t *testing.T) {
	noKeyFiles(t, 5*time.Minute, time.Minute)
	first := windowAPI(t)
	if _, err := first.openFirstWindow(); err != nil {
		t.Fatal(err)
	}
	first.endWindow()

	for boot := 1; ; boot++ {
		a := windowAPI(t)
		got := a.resumeAdoption(esphome.Unprovisioned())
		a.endWindow()
		if !got.IsZero() {
			if kept := randomKey(t); kept == nil || *kept != *got {
				t.Errorf("the key served is not the one kept: %v", kept)
			}
			return
		}
		if boot >= 5 {
			t.Fatalf("still open after %d restarts of a 5 minute window", boot)
		}
	}
}

// A clock that has not been set (1970), or has just jumped, neither ends a window nor keeps it open.
func TestAWindowIsNotMeasuredByAnUnsetClock(t *testing.T) {
	unset := time.Date(1970, 1, 1, 0, 1, 0, 0, time.UTC)
	now := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		until time.Time
		left  time.Duration
		now   time.Time
		want  time.Duration
	}{
		"written before the clock was set": {unset.Add(30 * time.Minute), 20 * time.Minute, now, 20 * time.Minute},
		"read before the clock is set":     {now, 20 * time.Minute, unset, 20 * time.Minute},
		"never longer than a window":       {now.Add(time.Hour), 900 * time.Hour, unset, firstInstallWindow},
		"both set, the end nearer":         {now.Add(5 * time.Minute), 20 * time.Minute, now, 5 * time.Minute},
		"both set, the end passed":         {now.Add(-time.Minute), 20 * time.Minute, now, -time.Minute},
	} {
		if got := windowLeft(c.until, c.left, c.now); got != c.want {
			t.Errorf("%s: %v left, want %v", name, got, c.want)
		}
	}
}

// The window written down by the clock of 1970 is still open after the clock is set, and one an earlier
// release wrote for a time far ahead is no longer than the longest window.
func TestAWindowAcrossAClockThatJumped(t *testing.T) {
	for name, written := range map[string]struct {
		file     string
		min, max time.Duration
	}{
		"written in 1970":                 {"1970-01-01T00:31:00Z 20m0s\n", 18 * time.Minute, 19 * time.Minute},
		"an earlier release's, far ahead": {"2126-01-01T00:00:00Z\n", 28 * time.Minute, 29 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			noKeyFiles(t, 30*time.Minute, time.Minute)
			if err := os.WriteFile(adoptPath, []byte(written.file), 0o600); err != nil {
				t.Fatal(err)
			}
			a := windowAPI(t)
			if got := a.resumeAdoption(esphome.Unprovisioned()); !got.IsZero() {
				t.Fatal("the window was shut at once")
			}
			if left := time.Until(a.AdoptionOpenUntil()); left < written.min-time.Second || left > written.max {
				t.Errorf("%v left, want %v to %v", left, written.min, written.max)
			}
		})
	}
}

// While the window runs, the end written down does not shut it: the count is the device's own.
func TestARunningWindowIsNotShutByTheWrittenEnd(t *testing.T) {
	noKeyFiles(t, 10*time.Minute, 10*time.Millisecond)
	a := windowAPI(t)
	if _, err := a.openFirstWindow(); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock() // no tick between the write and the look
	err := os.WriteFile(adoptPath, []byte("2026-01-01T00:00:00Z 1ms\n"), 0o600)
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Error("the window was shut by what was written down")
	}
	if a.AdoptionOpenUntil().IsZero() {
		t.Error("the window no longer says it is open")
	}
}

// A device with a key is as it was: no window, no new key, nothing written.
func TestADeviceWithAKeyIsLeftAlone(t *testing.T) {
	mine := adoptFiles(t)
	a := windowAPI(t)
	if got := a.resumeAdoption(&mine); *got != mine {
		t.Error("the key was replaced")
	}
	startFirst(t, context.Background(), a, &mine)
	if a.firstWindow != nil || !a.AdoptionOpenUntil().IsZero() {
		t.Error("a device with a key got a window")
	}
	if _, err := os.Stat(adoptPath); !os.IsNotExist(err) {
		t.Error("a window was written down")
	}
	if k, err := loadPSK(keyFile); err != nil || *k != mine {
		t.Errorf("the key is now %v (%v)", k, err)
	}
	if a.takeNextPSK() != nil || len(a.reconnect) != 0 {
		t.Error("the server was given another key")
	}
}

// A key that is there and cannot be read ends Start with an error, never with the zero key, and no
// window opens over it.
func TestAnUnreadableKeyNeverOpensAWindow(t *testing.T) {
	noKeyFiles(t, 10*time.Minute, time.Minute)
	if err := os.Mkdir(keyFile, 0o700); err != nil {
		t.Fatal(err)
	}
	oldRetry := keyRetry
	keyRetry = 0
	t.Cleanup(func() { keyRetry = oldRetry })
	if k, err := waitForPSK(context.Background(), keyFile); err == nil {
		t.Fatalf("an unreadable key read as %v", k)
	}
	a := windowAPI(t)
	if until, err := a.openFirstWindow(); err != nil || !until.IsZero() {
		t.Errorf("a window opened over an unreadable key: %v (%v)", until, err)
	}
	if _, err := os.Stat(adoptPath); !os.IsNotExist(err) {
		t.Error("a window was written down")
	}
	if fi, err := os.Stat(keyFile); err != nil || !fi.IsDir() {
		t.Errorf("what was in the key's place was written over (%v)", err)
	}
}
