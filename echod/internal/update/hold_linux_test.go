package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// holdRig is a slot device or one that swaps its binary, with an install that goes all the way to the
// restart. switched is whether the new version was put in place, restarted whether the device or the
// daemon was restarted into it.
type holdRig struct {
	m         Manifest
	switched  func() bool
	restarted func() bool
}

// quickCountdown keeps the tests off the real seconds.
func quickCountdown(t *testing.T) {
	set(t, &countdownTick, time.Millisecond)
	set(t, &holdPoll, time.Millisecond)
	swapped.Store(false) // a test's swap ends with its "daemon"
	t.Cleanup(func() { swapped.Store(false) })
	running := layout.Version
	layout.Version = "v1.0.0"
	t.Cleanup(func() { layout.Version = running })
}

func slotRig(t *testing.T) holdRig {
	t.Helper()
	quickCountdown(t)
	rig := newDeltaRig(t, "v1.9.0")
	// A manifest is only believed with a binary in it, which a slot device never fetches.
	rig.m.Binaries = release(t, map[string][]byte{arch: []byte("unused")}).Binaries
	var reboots atomic.Int32
	set(t, &installReboot, func() error { reboots.Add(1); return nil })
	return holdRig{
		m:         rig.m,
		switched:  func() bool { return strings.Contains(rig.calls(), "switch b") },
		restarted: func() bool { return reboots.Load() > 0 },
	}
}

func binaryRig(t *testing.T) holdRig {
	t.Helper()
	quickCountdown(t)
	dir := somewhere(t)
	set(t, &slotFile, filepath.Join(dir, "no-slot"))
	set(t, &stagingDir, dir)
	set(t, &layout.Binary, filepath.Join(dir, "echod"))
	set(t, &layout.UpdatingPath, filepath.Join(dir, "updating"))
	if err := os.WriteFile(layout.Binary, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	select {
	case <-Wanted():
	default:
	}
	m := release(t, map[string][]byte{arch: []byte("new")})
	m.Version = "v1.9.0"
	restarted := false
	return holdRig{
		m: m,
		switched: func() bool {
			b, _ := os.ReadFile(layout.Binary)
			return string(b) == "new"
		},
		restarted: func() bool {
			select {
			case <-Wanted():
				restarted = true
			default:
			}
			return restarted
		},
	}
}

var holdRigs = map[string]func(*testing.T) holdRig{"rootfs slot": slotRig, "binary swap": binaryRig}

// Use that begins while the release downloads: nothing is switched and nothing restarts, and the next
// try, with the device free again, installs it.
func TestAnInstallByItselfIsPutOffByUseDuringTheDownload(t *testing.T) {
	for name, build := range holdRigs {
		t.Run(name, func(t *testing.T) {
			rig := build(t)
			var used atomic.Bool
			hold := &Hold{Busy: used.Load}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second) // ends a restart that waits
			defer cancel()
			err := Install(WithHold(ctx, hold), rig.m, func(float32) { used.Store(true) }, nil)
			if !errors.Is(err, ErrPutOff) || !hold.PutOff() {
				t.Fatalf("err %v, put off %v", err, hold.PutOff())
			}
			if rig.switched() || rig.restarted() {
				t.Errorf("switched %v, restarted %v", rig.switched(), rig.restarted())
			}
			used.Store(false)
			if err := Install(WithHold(t.Context(), &Hold{Busy: used.Load}), rig.m, nil, nil); err != nil {
				t.Fatal(err)
			}
			if !rig.switched() || !rig.restarted() {
				t.Errorf("the next try: switched %v, restarted %v", rig.switched(), rig.restarted())
			}
		})
	}
}

// Use that begins during the countdown: the new version is in place by then, and the restart waits
// until the device is free.
func TestAnInstallByItselfHoldsItsRestartForUseDuringTheCountdown(t *testing.T) {
	for name, build := range holdRigs {
		t.Run(name, func(t *testing.T) {
			rig := build(t)
			var used atomic.Bool
			waiting := make(chan struct{})
			var phases []string
			done := make(chan error, 1)
			go func() {
				done <- Install(WithHold(t.Context(), &Hold{Busy: used.Load}), rig.m, nil, func(p string) {
					phases = append(phases, p)
					if strings.HasSuffix(p, "-in-1") && !slices.Contains(phases, WaitingStep) {
						used.Store(true)
					}
					if p == WaitingStep {
						close(waiting)
					}
				})
			}()
			select {
			case <-waiting:
			case err := <-done:
				t.Fatalf("ended without waiting: %v, restarted %v", err, rig.restarted())
			case <-time.After(10 * time.Second):
				t.Fatal("never waited")
			}
			time.Sleep(20 * time.Millisecond)
			if rig.restarted() {
				t.Fatal("restarted while in use")
			}
			used.Store(false)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("did not go on once free")
			}
			if !rig.restarted() {
				t.Error("not restarted once free")
			}
		})
	}
}

// Somebody pressing Install has it go on whatever the device is doing, and an install somebody asked for
// never waits at all.
func TestAnInstallSomebodyAskedForDoesNotWait(t *testing.T) {
	for name, build := range holdRigs {
		t.Run(name, func(t *testing.T) {
			for _, how := range []string{"asked for", "released"} {
				t.Run(how, func(t *testing.T) {
					rig := build(t)
					ctx := t.Context()
					if how == "released" {
						hold := &Hold{Busy: func() bool { return true }}
						hold.Release()
						ctx = WithHold(ctx, hold)
					}
					var phases []string
					if err := Install(ctx, rig.m, nil, func(p string) { phases = append(phases, p) }); err != nil {
						t.Fatal(err)
					}
					if !rig.switched() || !rig.restarted() || slices.Contains(phases, WaitingStep) {
						t.Errorf("switched %v, restarted %v, phases %v", rig.switched(), rig.restarted(), phases)
					}
				})
			}
		})
	}
}

// The daemon stopping while a restart waits ends the wait without restarting anything itself.
func TestStoppingEndsAWaitingRestart(t *testing.T) {
	rig := binaryRig(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var used atomic.Bool
	err := Install(WithHold(ctx, &Hold{Busy: used.Load}), rig.m, nil, func(p string) {
		if strings.HasSuffix(p, "-in-1") {
			used.Store(true)
		}
		if p == WaitingStep {
			cancel()
		}
	})
	if !errors.Is(err, ErrPutOff) || rig.restarted() {
		t.Errorf("err %v, restarted %v", err, rig.restarted())
	}
}
