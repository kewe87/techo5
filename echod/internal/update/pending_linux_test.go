package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pendingRig is a slot device whose stand-in slotctl leaves the store switched, as the real one does.
type pendingRig struct {
	m       Manifest
	root    string
	booted  string
	file    string // which file names the active slot
	calls   func() string
	reboots *atomic.Int32
}

// switches has the rig's slotctl write slot active in the store after a command containing cmd.
func switches(t *testing.T, root, file, cmd, slot string) {
	t.Helper()
	tool := filepath.Join(t.TempDir(), "slotctl")
	script := fmt.Sprintf("#!/bin/sh\n\"%s\" \"$@\" || exit\ncase \"$*\" in *\"%s\"*) echo %s > \"%s/%s\"; echo trial 3 > \"%s/slots/%s.state\" ;; esac\nexit 0\n",
		slotctl, cmd, slot, root, file, root, slot)
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	set(t, &slotctl, tool)
}

func countReboots(t *testing.T) *atomic.Int32 {
	reboots := new(atomic.Int32)
	set(t, &installReboot, func() error { reboots.Add(1); return nil })
	return reboots
}

var pendingRigs = map[string]func(*testing.T) pendingRig{
	"rootfs slot": func(t *testing.T) pendingRig {
		quickCountdown(t)
		rig := newDeltaRig(t, "v1.9.0")
		rig.m.Binaries = release(t, map[string][]byte{arch: []byte("unused")}).Binaries
		switches(t, rig.root, "active", "switch b", "b")
		return pendingRig{m: rig.m, root: rig.root, booted: "a", file: "active", calls: rig.calls, reboots: countReboots(t)}
	},
	"image": func(t *testing.T) pendingRig {
		quickCountdown(t)
		r := newImgRig(t, "b", map[string]string{"b": "good", "a": "bad"}, 2*testLEB)
		m := r.manifest()
		m.URL, m.SHA256, m.Size = r.bin.URL, r.bin.SHA256, r.bin.Size
		switches(t, r.store, "active", "resume", "a")
		return pendingRig{m: m, root: r.store, booted: "b", file: "active",
			calls: func() string { return strings.Join(r.calls(), "\n") }, reboots: countReboots(t)}
	},
}

// waitingInstall starts an install by itself that the device comes into use during the countdown of, and
// returns once it waits to restart.
func waitingInstall(t *testing.T, ctx context.Context, m Manifest, used *atomic.Bool) <-chan error {
	t.Helper()
	waiting := make(chan struct{})
	done := make(chan error, 1)
	var once atomic.Bool
	go func() {
		done <- Install(WithHold(ctx, &Hold{Busy: used.Load}), m, nil, func(p string) {
			if strings.HasSuffix(p, "-in-1") && !once.Load() {
				used.Store(true)
			}
			if p == WaitingStep && once.CompareAndSwap(false, true) {
				close(waiting)
			}
		})
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("ended without waiting: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("never waited")
	}
	return done
}

func result(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting")
		return nil
	}
}

// The daemon restarting while a restart waits: the next one installs nothing again, waits for the device
// to be free and restarts into what is in place. So does an install somebody asks for, at once.
func TestADaemonStartingWithASwitchPendingOnlyRestarts(t *testing.T) {
	for name, build := range pendingRigs {
		for _, who := range []string{"by itself", "asked for"} {
			t.Run(name+"/"+who, func(t *testing.T) {
				rig := build(t)
				var used atomic.Bool
				ctx, stop := context.WithCancel(t.Context())
				done := waitingInstall(t, ctx, rig.m, &used)
				stop()
				if err := result(t, done); !errors.Is(err, ErrPutOff) || rig.reboots.Load() != 0 {
					t.Fatalf("stopping: err %v, reboots %d", err, rig.reboots.Load())
				}
				if !PendingSwitch() {
					t.Fatalf("no switch pending after the install; slotctl ran %q", rig.calls())
				}

				before := rig.calls()
				if who == "asked for" {
					if err := Install(t.Context(), Manifest{}, nil, nil); err != nil {
						t.Fatal(err)
					}
				} else {
					done = waitingInstall2(t, rig.m, &used)
					time.Sleep(20 * time.Millisecond)
					if rig.reboots.Load() != 0 {
						t.Fatal("restarted while in use")
					}
					used.Store(false)
					if err := result(t, done); err != nil {
						t.Fatal(err)
					}
				}
				if n := rig.reboots.Load(); n != 1 {
					t.Errorf("reboots %d", n)
				}
				if after := rig.calls(); after != before {
					t.Errorf("installed again: %q", strings.TrimPrefix(after, before))
				}
			})
		}
	}
}

// waitingInstall2 is a daemon that starts with the device in use and a switch pending.
func waitingInstall2(t *testing.T, m Manifest, used *atomic.Bool) <-chan error {
	t.Helper()
	used.Store(true)
	waiting := make(chan struct{})
	done := make(chan error, 1)
	var once atomic.Bool
	go func() {
		done <- Install(WithHold(t.Context(), &Hold{Busy: used.Load}), m, nil, func(p string) {
			if p == WaitingStep && once.CompareAndSwap(false, true) {
				close(waiting)
			}
		})
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("ended without waiting: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("never waited")
	}
	return done
}

// A restart that waits holds no lock: a rollback is told about it rather than "already running", and
// nothing is switched back by it.
func TestARollBackDuringAWaitingRestartNamesIt(t *testing.T) {
	for name, build := range pendingRigs {
		t.Run(name, func(t *testing.T) {
			rig := build(t)
			set(t, &rollbackReboot, func() error { t.Error("the rollback restarted"); return nil })
			var used atomic.Bool
			done := waitingInstall(t, t.Context(), rig.m, &used)
			before := rig.calls()
			err := RollBack(nil)
			if !errors.Is(err, ErrSwitchPending) || !strings.Contains(err.Error(), "waiting for its restart") {
				t.Errorf("rollback: %v", err)
			}
			if rig.calls() != before {
				t.Errorf("slotctl ran %q", strings.TrimPrefix(rig.calls(), before))
			}
			release, err := lockStoreWait(time.Millisecond)
			if err != nil {
				t.Errorf("the update lock is held while waiting: %v", err)
			} else {
				release()
			}
			used.Store(false)
			if err := result(t, done); err != nil || rig.reboots.Load() != 1 {
				t.Errorf("once free: %v, reboots %d", err, rig.reboots.Load())
			}
		})
	}
}

// A switch taken back while its restart waits (a cancel, slotctl by hand) restarts nothing.
func TestASwitchTakenBackWhileWaitingRestartsNothing(t *testing.T) {
	rig := pendingRigs["rootfs slot"](t)
	var used atomic.Bool
	ctx, stop := context.WithCancel(t.Context())
	done := waitingInstall(t, ctx, rig.m, &used)
	stop()
	result(t, done)

	done = waitingInstall2(t, rig.m, &used)
	if err := os.WriteFile(filepath.Join(rig.root, rig.file), []byte(rig.booted+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	used.Store(false)
	if err := result(t, done); err != nil || rig.reboots.Load() != 0 {
		t.Errorf("err %v, reboots %d", err, rig.reboots.Load())
	}
}

// What counts as a switch waiting for its restart. After a power cut the device runs what was active, so
// nothing is pending.
func TestPendingSwitch(t *testing.T) {
	cases := []struct {
		name, booted, active, state string
		want                        bool
	}{
		{"nothing switched", "a", "a", "good", false},
		{"the other slot is active, on trial", "a", "b", "trial 3", true},
		{"the other slot is active, good", "b", "a", "good", true},
		{"with a transaction", "a", "b", "trial 3 txn=1-2", true},
		{"the other slot is bad", "a", "b", "bad", false},
		{"no tries left", "a", "b", "trial 0", false},
		{"booted into it after a power cut", "b", "b", "trial 2", false},
		{"618 pair", "618", "618b", "trial 3", true},
		{"618 pair, nothing switched", "618b", "618b", "good", false},
		{"not a slot", "rescue", "a", "good", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			other := map[string]string{"a": "b", "b": "a", "618": "618b", "618b": "618"}[c.booted]
			st := store(t, map[string][2]string{other: {c.state, ""}})
			file := "active"
			if pairSlot(c.booted) {
				file = "active618"
			}
			if err := os.WriteFile(filepath.Join(st, file), []byte(c.active+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			sf := filepath.Join(dir, "slot")
			os.WriteFile(sf, []byte(c.booted+"\n"), 0o644)
			set(t, &slotFile, sf)
			set(t, &storeDir, st)
			set(t, &inPlaceFlag, filepath.Join(dir, "no-inplace"))
			if got := PendingSwitch(); got != c.want {
				t.Errorf("pending %v, want %v", got, c.want)
			}
		})
	}
	t.Run("staged in place", func(t *testing.T) {
		dir := t.TempDir()
		st := store(t, map[string][2]string{"b": {"none", ""}})
		os.WriteFile(filepath.Join(st, "active"), []byte("a\n"), 0o644)
		os.WriteFile(filepath.Join(st, "inplace.pending"), []byte("slot=a\n"), 0o644)
		sf, flag := filepath.Join(dir, "slot"), filepath.Join(dir, "inplace")
		os.WriteFile(sf, []byte("a\n"), 0o644)
		set(t, &slotFile, sf)
		set(t, &storeDir, st)
		set(t, &inPlaceFlag, flag)
		if PendingSwitch() {
			t.Error("pending on a ramdisk that never applies it")
		}
		os.WriteFile(flag, []byte("1\n"), 0o644)
		if !PendingSwitch() {
			t.Error("not pending")
		}
	})
}

// On an image store, use that begins during the download puts the update off before anything is
// switched, and the next try carries on from the image already there.
func TestAnImageUpdateByItselfIsPutOffByUseDuringTheDownload(t *testing.T) {
	for _, booted := range []string{"b", "a"} { // into slot a (a file) and into slot b (the volume)
		t.Run("booted "+booted, func(t *testing.T) {
			var r *imgRig
			size := 4*testLEB + 1000
			target := "a"
			if booted == "b" {
				r = newImgRig(t, "b", map[string]string{"b": "good", "a": "bad"}, size)
			} else {
				r, _ = bRig(t, size, 8)
				target = "b"
			}
			var used atomic.Bool
			hold := &Hold{Busy: used.Load}
			err := installImage(WithHold(t.Context(), hold), r.manifest(), func(float32) { used.Store(true) }, nil)
			if !errors.Is(err, ErrPutOff) || !hold.PutOff() {
				t.Fatalf("err %v, put off %v", err, hold.PutOff())
			}
			for _, step := range []string{"meta-write", "txn-stage", "trial-set", "resume"} {
				if r.ran(step) {
					t.Errorf("slotctl %s ran", step)
				}
			}

			// The store as slotctl leaves it: a transaction with no stage.
			os.WriteFile(filepath.Join(r.store, "update-618", "txn"),
				fmt.Appendf(nil, "slot=%s\ndigest=%s\nsize=%d\n", target, r.bin.SHA256, r.bin.Size), 0o644)
			r.setOut("reconcile", "row 1 resume-or-cancel")
			r.setOut("txn-begin", "resuming")
			used.Store(false)
			asked := len(r.ranges)
			if err := installImage(WithHold(t.Context(), &Hold{Busy: used.Load}), r.manifest(), nil, nil); err != nil {
				t.Fatal(err)
			}
			if !r.ran("resume") {
				t.Errorf("not switched: %v", r.calls())
			}
			if len(r.ranges) != asked {
				t.Errorf("downloaded again: %v", r.ranges[asked:])
			}
		})
	}
}

// The same when the earlier try stopped after the trial was set: the switch waits for the device.
func TestAnImageUpdateStoppedBeforeTheSwitchIsNotSwitchedInUse(t *testing.T) {
	r := newImgRig(t, "b", map[string]string{"b": "good", "a": "trial 3"}, 2*testLEB)
	os.MkdirAll(filepath.Join(r.store, "update-618"), 0o755)
	os.WriteFile(filepath.Join(r.store, "update-618", "txn"),
		fmt.Appendf(nil, "slot=a\ndigest=%s\nsize=%d\n", r.bin.SHA256, r.bin.Size), 0o644)
	r.setOut("reconcile", "row 2 choice-resume-or-cancel")
	set(t, &updateStartedThisBoot, true)
	err := installImage(WithHold(t.Context(), &Hold{Busy: func() bool { return true }}), r.manifest(), nil, nil)
	if !errors.Is(err, ErrPutOff) || r.ran("resume") {
		t.Errorf("err %v, calls %v", err, r.calls())
	}
}
