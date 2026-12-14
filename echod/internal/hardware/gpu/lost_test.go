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

// lostEvents gives the test the hook's calls, and takes the hook off at the end.
func lostEvents(t *testing.T) chan error {
	t.Helper()
	ch := make(chan error, 8)
	gpu.OnHelperLost(func(err error) { ch <- err })
	t.Cleanup(func() { gpu.OnHelperLost(nil) })
	return ch
}

func wantLost(t *testing.T, ch chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the hook was not told that the helper was lost")
	}
	return nil
}

func wantQuiet(t *testing.T, ch chan error, what string) {
	t.Helper()
	select {
	case err := <-ch:
		t.Fatalf("%s: the hook was told of a lost helper: %v", what, err)
	default:
	}
}

// A helper that dies in the middle of a request is lost, once, however many places notice it: the call that
// found it broken, and the process's own exit.
func TestHelperDiedIsTold(t *testing.T) {
	noRetryWait(t)
	ch := lostEvents(t)
	gputest.Use(t, gputest.Config{Panel: "4x8", DieAt: 2})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Present(nil); err != nil {
		t.Fatal(err)
	}
	wantQuiet(t, ch, "a helper that answers")
	if err := d.Present(nil); err == nil {
		t.Fatal("the second present of a helper that dies at it went well")
	}
	if err := wantLost(t, ch); err == nil {
		t.Error("told of the loss without a reason")
	}
	// The calls after it find no helper; that is not a second loss.
	_ = d.Present(nil)
	d.Release(errors.New("test"))
	wantQuiet(t, ch, "after the loss")
}

// A helper that is killed between two calls is lost too, though no call has found it yet; the call that does
// is not a second loss.
func TestHelperKilledBetweenCallsIsTold(t *testing.T) {
	noRetryWait(t)
	ch := lostEvents(t)
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Present(nil); err != nil {
		t.Fatal(err)
	}
	p := pid(t, log.Ops("hello")[0])
	if err := syscall.Kill(p, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	wantLost(t, ch)
	if err := d.Present(nil); err == nil {
		t.Fatal("present on a killed helper went well")
	}
	d.Release(errors.New("test"))
	wantQuiet(t, ch, "after the loss")
}

// A helper this side ends (Release, Stop) is not lost, nor is the one that is told to leave to the add-on.
func TestHelperEndedOnPurposeIsNotLost(t *testing.T) {
	noRetryWait(t)
	ch := lostEvents(t)
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	first := pid(t, log.Ops("hello")[0])
	d.Release(errors.New("test"))
	if !gputest.Gone(first) {
		t.Fatalf("helper %d still running after Release", first)
	}
	if err := d.Open(); err != nil {
		t.Fatal(err)
	}
	second := pid(t, log.Ops("hello")[1])
	gpu.Stop(errors.New("test"))
	if !gputest.Gone(second) {
		t.Fatalf("helper %d still running after Stop", second)
	}
	if err := d.Open(); err != nil {
		t.Fatal(err)
	}
	third := pid(t, log.Ops("hello")[2])
	gpu.SetYielded(true)
	defer gpu.SetYielded(false)
	if !gputest.Gone(third) {
		t.Fatalf("helper %d still running after SetYielded", third)
	}
	wantQuiet(t, ch, "helpers ended on purpose")
}
