//go:build linux

package gpu_test

import (
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

// The helper's meter times each draw of an add-on's program and says so in every reply; this reads it.
func TestFxAddonPresentSaysHowLongTheDrawTook(t *testing.T) {
	_, d := openAddonDisplay(t, gputest.Config{})
	got, err := d.FxAddonPresent(nil, look(0))
	if err != nil {
		t.Fatal(err)
	}
	if want := gputest.AddonLastUS * time.Microsecond; got.Last != want || got.Flags != 0 || got.Flags.Unloaded() {
		t.Errorf("drawn with %+v, want a last draw of %v and no flags", got, want)
	}
}

// A program the meter lets go of in the draw of this very look is drawn, and the reply says it is gone: the
// source is sent again when the program is next wanted.
func TestFxAddonPresentReadsAProgramLetGo(t *testing.T) {
	for _, flag := range []gpu.AddonFlags{gpu.AddonFlagSlow, gpu.AddonFlagHard} {
		t.Run(flag.String(), func(t *testing.T) {
			log, d := openAddonDisplay(t, gputest.Config{LetGoAt: 3, LetGoFlags: uint32(flag)})
			for i := 1; i <= 2; i++ {
				got, err := d.FxAddonPresent(nil, look(float64(i)/10))
				if err != nil || got.Flags != 0 {
					t.Fatalf("look %d: %+v %v", i, got, err)
				}
			}
			got, err := d.FxAddonPresent(nil, look(0.3))
			if err != nil {
				t.Fatalf("the look it was let go at is drawn: %v", err)
			}
			if got.Flags != flag || !got.Flags.Unloaded() || got.Last != gputest.AddonLastUS*time.Microsecond {
				t.Errorf("drawn with %+v, want the flag %v and the last draw", got, flag)
			}
			if n := len(log.Ops("fxprogram")); n != 1 {
				t.Fatalf("%d programs sent before, want 1", n)
			}
			// Wanted again: given again, and what the meter saw begins again with it.
			got, err = d.FxAddonPresent(nil, look(0.4))
			if err != nil || got.Flags != 0 {
				t.Fatalf("the look after: %+v %v", got, err)
			}
			if n := len(log.Ops("fxprogram")); n != 2 {
				t.Errorf("%d programs sent, want it given again after it was let go", n)
			}
		})
	}
}

// A program the meter let go of in one of its own redraws, between two requests, is refused at the next, with
// ECANCELED and what the meter saw. The helper is fine; the look after it gives the program again.
func TestFxAddonPresentRefusedForAProgramLetGoBetweenLooks(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{LetGoAt: 2, LetGoFlags: uint32(gpu.AddonFlagSlow), LetGoQuiet: true})
	if got, err := d.FxAddonPresent(nil, look(0.1)); err != nil || got.Flags != 0 {
		t.Fatalf("look 1: %+v %v", got, err)
	}
	if got, err := d.FxAddonPresent(nil, look(0.2)); err != nil || got.Flags != 0 {
		t.Fatalf("look 2, which it was let go at without saying: %+v %v", got, err)
	}
	_, err := d.FxAddonPresent(nil, look(0.3))
	var lg *gpu.AddonLetGoError
	var st *gpu.StatusError
	if !errors.As(err, &lg) || !errors.As(err, &st) || !errors.Is(err, syscall.ECANCELED) {
		t.Fatalf("look 3: %v, want the helper's ECANCELED as an AddonLetGoError", err)
	}
	if lg.Flags != gpu.AddonFlagSlow || lg.Last != gputest.AddonLastUS*time.Microsecond || lg.Slot != gpu.AddonSlot0 {
		t.Errorf("%+v", lg)
	}
	// Refused, not broken: the helper stays, and a plain present goes to it.
	if err := d.Present(nil); err != nil {
		t.Fatalf("a plain present after: %v", err)
	}
	if n := len(log.Ops("hello")); n != 1 {
		t.Errorf("%d helpers started, want 1", n)
	}
	got, err := d.FxAddonPresent(nil, look(0.4))
	if err != nil || got.Flags != 0 {
		t.Fatalf("look 4, after the program was given again: %+v %v", got, err)
	}
	if n := len(log.Ops("fxprogram")); n != 2 {
		t.Errorf("%d programs sent, want it given again after the refusal", n)
	}
}

func TestAddonFlagsRead(t *testing.T) {
	for f, want := range map[gpu.AddonFlags]string{0: "none", gpu.AddonFlagSlow: "slow", gpu.AddonFlagHard: "hard", gpu.AddonFlagSlow | gpu.AddonFlagHard: "slow+hard"} {
		if f.String() != want || f.Unloaded() != (f != 0) {
			t.Errorf("%d: %q unloaded %v", f, f.String(), f.Unloaded())
		}
	}
}
