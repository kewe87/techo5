//go:build linux

package shaderguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

const gpuName = "Test GPU"

// clock is the guard's time in the tests: nothing waits, it is moved.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// rig is a daemon's run: a guard over a directory, with the check counted. Open again is a restart.
type rig struct {
	t      *testing.T
	dir    string
	clk    *clock
	checks atomic.Int32
	result func(src string) error // what the check says; nil passes
	g      *Guard
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, dir: t.TempDir(), clk: newClock()}
	r.restart("v1")
	return r
}

// restart is the daemon starting again, as version.
func (r *rig) restart(version string) *Guard {
	r.g = Open(Options{Dir: r.dir, Version: version, Now: r.clk.Now, Check: func(_ context.Context, src string) (gpu.CheckResult, error) {
		r.checks.Add(1)
		if r.result != nil {
			if err := r.result(src); err != nil {
				return gpu.CheckResult{}, err
			}
		}
		return gpu.CheckResult{Renderer: gpuName, Draws: 285}, nil
	}})
	return r.g
}

func src(n int) string { return fmt.Sprintf("vec4 shade(vec2 p) { return vec4(%d.0); }", n) }

func (r *rig) key(addon string, n int) (Key, string) {
	return r.g.KeyFor(addon, src(n), gpuName), src(n)
}

// ready registers the shader, and says it may be tried.
func (r *rig) ready(addon string, n int) Key {
	r.t.Helper()
	k, s := r.key(addon, n)
	if at, ok := r.g.lastCheck[addon]; ok && r.clk.Now().Before(at.Add(CheckEvery)) {
		r.clk.Add(CheckEvery) // one check of an add-on a minute: this is not what is tested here
	}
	if d := r.g.Register(context.Background(), k, s); !d.Draw {
		r.t.Fatalf("register %v: %v", k, d)
	}
	return k
}

// run draws the shader for d, asking each 100 ms, and answers each draw well.
func (r *rig) run(k Key, d time.Duration) Decision {
	r.t.Helper()
	var dec Decision
	for el := time.Duration(0); el <= d; el += 100 * time.Millisecond {
		dec = r.g.May(k, Input{})
		if !dec.Draw {
			return dec
		}
		r.g.Drew(k, gpu.AddonDrawn{Last: 3 * time.Millisecond}, nil)
		r.clk.Add(100 * time.Millisecond)
	}
	return dec
}

func (r *rig) state(k Key) (State, Reason, int) {
	r.t.Helper()
	for _, e := range r.g.Snapshot().Entries {
		if e.Key == k {
			return e.State, e.Reason, e.Fails
		}
	}
	return "", "", 0
}

func (r *rig) file() string { return filepath.Join(r.dir, FileName) }

func wantDraw(t *testing.T, d Decision) {
	t.Helper()
	if !d.Draw || d.Reason != "" || d.Banned {
		t.Fatalf("decision %+v, want draw", d)
	}
}

func wantNo(t *testing.T, d Decision, reason Reason, banned bool) {
	t.Helper()
	if d.Draw || d.Reason != reason || d.Banned != banned {
		t.Fatalf("decision %+v, want %v (banned %v)", d, reason, banned)
	}
}

// A shader that takes the device down is tried the number of times that was set, and not again, however often
// the daemon starts: the loop ends. Each try here is a start that ends at once, as a reboot does.
func TestCrashLoopEndsAfterTwoTries(t *testing.T) {
	r := newRig(t)
	tries := 0
	for start := 0; start < 10; start++ {
		r.restart("v1")
		k, s := r.key("jarvis", 1)
		if d := r.g.Register(context.Background(), k, s); !d.Draw {
			wantNo(t, d, Unfinished, true)
			continue
		}
		r.clk.Add(2 * time.Minute) // the check's rate is not what this is about
		if d := r.g.May(k, Input{}); d.Draw {
			tries++ // the shader is given to the helper, and the device goes down
		} else {
			wantNo(t, d, Unfinished, true)
		}
	}
	if tries != StrikesToBan {
		t.Fatalf("the shader was tried %d times, want %d", tries, StrikesToBan)
	}
	r.restart("v1")
	k, _ := r.key("jarvis", 1)
	wantNo(t, r.g.May(k, Input{}), Unfinished, true)
}

// The ban of a shader whose helper died is in the file: after a restart it is not checked or sent.
func TestBanSurvivesRestart(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{}))
	r.g.HelperLost()
	wantNo(t, r.g.May(k, Input{}), HelperDied, true)

	r.restart("v1")
	r.checks.Store(0)
	k, s := r.key("jarvis", 1)
	wantNo(t, r.g.May(k, Input{}), HelperDied, true)
	wantNo(t, r.g.Register(context.Background(), k, s), HelperDied, true)
	if n := r.checks.Load(); n != 0 {
		t.Errorf("a banned shader was checked %d times", n)
	}
	if st, _, _ := r.state(k); st != Banned {
		t.Errorf("state %q, want banned", st)
	}
}

// A device that loses power in the middle of a round must not lose a good add-on: one marker found at the start
// is one failed attempt, the second in a row is the ban, and 3 s of running clears the count.
func TestPowerCutDoesNotBanAtOnce(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{})) // marker written; power goes

	r.restart("v1") // one unfinished
	k = r.ready("jarvis", 1)
	if st, _, fails := r.state(k); st != Trying || fails != 1 {
		t.Fatalf("after one cut: %q, %d fails; want trying, 1", st, fails)
	}
	wantDraw(t, r.g.May(k, Input{}))
	wantDraw(t, r.run(k, OKAfter+time.Second)) // runs long enough: ok
	if st, _, fails := r.state(k); st != OK || fails != 0 {
		t.Fatalf("after running: %q, %d fails; want ok, 0", st, fails)
	}

	for i := 0; i < 3; i++ { // power goes while it is ok, again and again, each time after a good run
		r.restart("v1")
		k = r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{}))
		r.restart("v1") // power cut right after the marker
		k = r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{}))
		wantDraw(t, r.run(k, OKAfter+time.Second))
	}
	if st, _, _ := r.state(k); st != OK {
		t.Fatalf("state %q after power cuts that were never two in a row, want ok", st)
	}
}

// Busy, unavailable and an old helper are no fault of the add-on: nothing is banned, nothing is written, and
// the shader is accepted once the check says yes. Nor do the night, the heat, a limit or the rate write anything.
func TestPassingReasonsNeverBan(t *testing.T) {
	r := newRig(t)
	k, s := r.key("jarvis", 1)
	for _, c := range []struct {
		err  error
		want Reason
	}{
		{&gpu.CheckError{Err: gpu.ErrCheckBusy}, Busy},
		{&gpu.CheckError{Err: gpu.ErrCheckUnavailable}, Unavailable},
		{&gpu.CheckError{Err: gpu.ErrCheckHelperOld}, HelperOld},
		{context.Canceled, Unavailable},
		{errors.New("something no one knows"), Unavailable},
		{fmt.Errorf("wrapped: %w", &gpu.CheckError{Err: gpu.ErrCheckBusy}), Busy},
	} {
		r.clk.Add(CheckEvery)
		r.result = func(string) error { return c.err }
		d := r.g.Register(context.Background(), k, s)
		wantNo(t, d, c.want, false)
		if d.Retry.IsZero() {
			t.Errorf("%v: no time to ask again", c.want)
		}
		// What the check said is in the decision, for a log, and is the error's own text.
		if d.Detail != c.err.Error() {
			t.Errorf("%v: the detail is %q, want %q", c.want, d.Detail, c.err.Error())
		}
		wantNo(t, r.g.May(k, Input{}), NotChecked, false)
	}
	// The check ran on another GPU: its numbers say nothing of this one.
	r.clk.Add(CheckEvery)
	r.result = nil
	r.g.check = func(context.Context, string) (gpu.CheckResult, error) {
		return gpu.CheckResult{Renderer: "Another"}, nil
	}
	wantNo(t, r.g.Register(context.Background(), k, s), OtherGPU, false)

	if _, err := os.Stat(r.file()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file after only passing reasons: %v, want none", err)
	}
	r.restart("v1")
	r.clk.Add(CheckEvery)
	wantDraw(t, r.g.Register(context.Background(), k, s))
	wantDraw(t, r.g.May(k, Input{}))
}

// What the check says of the shader itself is lasting.
func TestCheckVerdictsBan(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want Reason
	}{
		{"refused", &gpu.CheckError{Err: gpu.ErrShaderRefused, Stage: "rules"}, Refused},
		{"input", &gpu.CheckError{Err: gpu.ErrCheckInput}, Refused},
		{"slow", &gpu.CheckError{Err: gpu.ErrShaderTooSlow, Result: gpu.CheckResult{Limit: "median"}}, Slow},
		{"crashed", &gpu.CheckError{Err: gpu.ErrCheckCrashed, Signal: syscall.SIGSEGV}, Crashed},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.result = func(string) error { return c.err }
			k, s := r.key("jarvis", 1)
			wantNo(t, r.g.Register(context.Background(), k, s), c.want, true)
			wantNo(t, r.g.May(k, Input{}), c.want, true)
			r.restart("v1")
			wantNo(t, r.g.May(k, Input{}), c.want, true)
		})
	}
}

// A check that ran out of time once may be the device's load; twice is the shader's.
func TestCheckTimeoutBansTheSecondTime(t *testing.T) {
	r := newRig(t)
	r.result = func(string) error { return &gpu.CheckError{Err: gpu.ErrCheckTimeout} }
	k, s := r.key("jarvis", 1)
	wantNo(t, r.g.Register(context.Background(), k, s), Hung, false)
	r.clk.Add(CheckEvery)
	wantNo(t, r.g.Register(context.Background(), k, s), TimedOut, true)

	// One that passes in between starts the count again.
	r2 := newRig(t)
	k, s = r2.key("jarvis", 1)
	r2.result = func(string) error { return &gpu.CheckError{Err: gpu.ErrCheckTimeout} }
	wantNo(t, r2.g.Register(context.Background(), k, s), Hung, false)
	r2.clk.Add(CheckEvery)
	r2.result = nil
	wantDraw(t, r2.g.Register(context.Background(), k, s))
}

// At most one check of an add-on for each minute; another add-on is not held back by it.
func TestCheckRate(t *testing.T) {
	r := newRig(t)
	r.result = func(string) error { return &gpu.CheckError{Err: gpu.ErrCheckBusy} }
	k1, s1 := r.key("jarvis", 1)
	k2, s2 := r.key("jarvis", 2)
	other, so := r.key("other", 1)
	wantNo(t, r.g.Register(context.Background(), k1, s1), Busy, false)
	r.clk.Add(59 * time.Second)
	d := r.g.Register(context.Background(), k2, s2)
	wantNo(t, d, Rate, false)
	if want := r.clk.Now().Add(time.Second); !d.Retry.Equal(want) {
		t.Errorf("retry %v, want %v", d.Retry, want)
	}
	wantNo(t, r.g.Register(context.Background(), other, so), Busy, false)
	if n := r.checks.Load(); n != 2 {
		t.Fatalf("%d checks, want 2 (the second of the add-on was held back)", n)
	}
	r.clk.Add(time.Second)
	r.result = nil
	wantDraw(t, r.g.Register(context.Background(), k2, s2))
	if n := r.checks.Load(); n != 3 {
		t.Fatalf("%d checks, want 3", n)
	}
}

// Only one check of an add-on at a time, whoever asks.
func TestCheckRunsOnceAtATime(t *testing.T) {
	r := newRig(t)
	k1, s1 := r.key("jarvis", 1)
	k2, s2 := r.key("jarvis", 2)
	in, release := make(chan struct{}), make(chan struct{})
	r.g.check = func(context.Context, string) (gpu.CheckResult, error) {
		close(in)
		<-release
		return gpu.CheckResult{Renderer: gpuName}, nil
	}
	done := make(chan Decision)
	go func() { done <- r.g.Register(context.Background(), k1, s1) }()
	<-in
	wantNo(t, r.g.Register(context.Background(), k2, s2), Checking, false)
	close(release)
	wantDraw(t, <-done)
}

// The helper's meter's verdicts, as the draw says them.
func TestDrawVerdicts(t *testing.T) {
	letGo := func(f gpu.AddonFlags) error {
		return &gpu.AddonLetGoError{Slot: 12, Flags: f, Status: &gpu.StatusError{Errno: syscall.ECANCELED}}
	}
	for _, c := range []struct {
		name  string
		drawn gpu.AddonDrawn
		err   error
		want  Reason
	}{
		{"soft", gpu.AddonDrawn{Flags: gpu.AddonFlagSlow}, nil, Slow},
		{"hard", gpu.AddonDrawn{Flags: gpu.AddonFlagHard}, nil, Hard},
		{"both", gpu.AddonDrawn{Flags: gpu.AddonFlagHard | gpu.AddonFlagSlow}, nil, Hard},
		{"let go, soft", gpu.AddonDrawn{}, letGo(gpu.AddonFlagSlow), Slow},
		{"let go, hard", gpu.AddonDrawn{}, letGo(gpu.AddonFlagHard), Hard},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			k := r.ready("jarvis", 1)
			wantDraw(t, r.g.May(k, Input{}))
			r.g.Drew(k, c.drawn, c.err)
			wantNo(t, r.g.May(k, Input{}), c.want, true)
			r.restart("v1")
			wantNo(t, r.g.May(k, Input{}), c.want, true)
		})
	}
}

// The helper refusing a look is counted; one refusal is not a ban, and one good draw clears the count.
func TestHelperRefusalsInARow(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	refuse := &gpu.StatusError{Errno: syscall.EINVAL}
	for i := 0; i < RefusalsToBan-1; i++ {
		wantDraw(t, r.g.May(k, Input{}))
		r.g.Drew(k, gpu.AddonDrawn{}, refuse)
	}
	wantDraw(t, r.g.May(k, Input{}))
	r.g.Drew(k, gpu.AddonDrawn{}, nil) // good: the count starts again
	for i := 0; i < RefusalsToBan-1; i++ {
		wantDraw(t, r.g.May(k, Input{}))
		r.g.Drew(k, gpu.AddonDrawn{}, refuse)
	}
	wantDraw(t, r.g.May(k, Input{}))
	r.g.Drew(k, gpu.AddonDrawn{}, refuse)
	wantNo(t, r.g.May(k, Input{}), Refused, true)
	// A transport error is the helper's loss, which the hook tells: not the draw's business.
	k2 := r.ready("jarvis", 2)
	wantDraw(t, r.g.May(k2, Input{}))
	r.g.Drew(k2, gpu.AddonDrawn{}, errors.New("gpu: no reply in time"))
	wantDraw(t, r.g.May(k2, Input{}))
}

// Several shaders at once: the state hangs on the key. A helper lost takes every one that was loaded or in flight
// and no other; the second loss within 10 minutes stops them all; one longer apart does not.
func TestSeveralKeysAndLostHelpers(t *testing.T) {
	r := newRig(t)
	a1 := r.ready("a", 1)
	a2 := r.ready("a", 2)
	b1 := r.ready("b", 1)
	idle := r.ready("c", 1) // registered, never asked for
	gone := r.ready("d", 1) // asked for, then unloaded
	other := r.ready("e", 1)
	for _, k := range []Key{a1, a2, b1, gone} {
		wantDraw(t, r.g.May(k, Input{}))
	}
	r.g.Unload(gone)
	r.g.HelperLost()
	for _, k := range []Key{a1, a2, b1} {
		wantNo(t, r.g.May(k, Input{}), HelperDied, true)
	}
	wantDraw(t, r.g.May(idle, Input{}))
	wantDraw(t, r.g.May(gone, Input{}))
	if s := r.g.Snapshot(); s.Stopped {
		t.Fatal("stopped after one loss")
	}

	// A loss with no shader in it is not one that counts.
	r.g.Unload(idle)
	r.g.Unload(gone)
	r.clk.Add(time.Minute)
	r.g.HelperLost()
	if s := r.g.Snapshot(); s.Stopped {
		t.Fatal("stopped by a loss with no shader in the helper")
	}

	// A second, 9 minutes after the first, with another shader in it.
	r.clk.Add(8 * time.Minute)
	wantDraw(t, r.g.May(idle, Input{}))
	r.g.HelperLost()
	wantNo(t, r.g.May(idle, Input{}), HelperDied, true)
	if s := r.g.Snapshot(); !s.Stopped {
		t.Fatal("not stopped after two losses within 10 minutes")
	}
	wantNo(t, r.g.May(other, Input{}), Stopped, false) // still checked, but no longer drawn
	wantNo(t, r.g.Register(context.Background(), r.g.KeyFor("f", src(9), gpuName), src(9)), Stopped, false)

	// Until the daemon starts again; the bans stay, the stop does not.
	r.restart("v1")
	wantNo(t, r.g.May(a1, Input{}), HelperDied, true)
	wantNo(t, r.g.May(idle, Input{}), HelperDied, true)
	k := r.ready("e", 1)
	wantDraw(t, r.g.May(k, Input{}))
}

func TestLostHelpersFarApartDoNotStopAll(t *testing.T) {
	r := newRig(t)
	k1 := r.ready("a", 1)
	k2 := r.ready("b", 1)
	wantDraw(t, r.g.May(k1, Input{}))
	r.g.HelperLost()
	r.clk.Add(DeathWindow)
	wantDraw(t, r.g.May(k2, Input{}))
	r.g.HelperLost()
	if s := r.g.Snapshot(); s.Stopped {
		t.Fatal("stopped by two losses 10 minutes apart")
	}
	wantNo(t, r.g.May(k2, Input{}), HelperDied, true)
	k3 := r.ready("c", 1)
	wantDraw(t, r.g.May(k3, Input{}))
}

// A new TECHO5 version gets one more try of a banned shader, and the old ban stays for the old version.
func TestNewVersionIsOneMoreTry(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{}))
	r.g.HelperLost()
	wantNo(t, r.g.May(k, Input{}), HelperDied, true)

	r.restart("v2")
	r.clk.Add(CheckEvery)
	k2 := r.ready("jarvis", 1)
	if k2 == k {
		t.Fatal("the key does not hold the version")
	}
	wantDraw(t, r.g.May(k2, Input{}))
	r.g.HelperLost() // and it dies again
	wantNo(t, r.g.May(k2, Input{}), HelperDied, true)

	r.restart("v2")
	wantNo(t, r.g.May(k2, Input{}), HelperDied, true)
	r.restart("v1")
	wantNo(t, r.g.May(k, Input{}), HelperDied, true)
	r.restart("v3")
	r.clk.Add(CheckEvery)
	k3 := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k3, Input{}))
}

// A changed source or another GPU is another shader too.
func TestKeyHoldsSourceAndGPU(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{}))
	r.g.HelperLost()
	k2, s2 := r.key("jarvis", 2)
	wantNo(t, r.g.May(k2, Input{}), NotChecked, false)
	r.clk.Add(CheckEvery)
	wantDraw(t, r.g.Register(context.Background(), k2, s2))
	k3 := r.g.KeyFor("jarvis", src(1), "Other GPU")
	if k3 == k {
		t.Fatal("the key does not hold the GPU")
	}
	// A source that is not the key's.
	wantNo(t, r.g.Register(context.Background(), k2, src(1)), BadKey, false)
	wantNo(t, r.g.Register(context.Background(), Key{Addon: "x"}, ""), BadKey, false)
	wantNo(t, r.g.May(Key{}, Input{}), BadKey, false)
}

// The marker is in the file, flushed by the time the shader is given out, and not before it is needed.
func TestMarkerIsWrittenBeforeTheFirstDraw(t *testing.T) {
	r := newRig(t)
	var writes [][]byte
	real := r.g.write
	r.g.write = func(path string, data []byte) error {
		writes = append(writes, append([]byte(nil), data...))
		return real(path, data)
	}
	k := r.ready("jarvis", 1)
	if len(writes) != 0 {
		t.Fatalf("%d writes before the shader was asked for", len(writes))
	}
	wantDraw(t, r.g.May(k, Input{}))
	if len(writes) != 1 {
		t.Fatalf("%d writes at the first draw, want 1", len(writes))
	}
	b, err := os.ReadFile(r.file())
	if err != nil || !strings.Contains(string(b), `"state":"trying"`) || !strings.Contains(string(b), k.Source) {
		t.Fatalf("file %q (%v): no marker for the shader", b, err)
	}
	wantDraw(t, r.g.May(k, Input{}))
	wantDraw(t, r.g.May(k, Input{}))
	if len(writes) != 1 {
		t.Fatalf("%d writes for three draws of one shader, want 1", len(writes))
	}
	wantDraw(t, r.run(k, OKAfter+time.Second))
	if len(writes) != 2 {
		t.Fatalf("%d writes after the shader ran, want 2 (the marker, then ok)", len(writes))
	}
}

// The file is for the daemon alone, and no temporary file is left.
func TestFileIsPrivate(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{}))
	st, err := os.Stat(r.file())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0o077 != 0 {
		t.Errorf("mode %v, want no access for group and others", st.Mode().Perm())
	}
	// One left by an older build with open rights is closed again at the next write.
	if err := os.Chmod(r.file(), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.file()+".tmp", []byte("old"), 0o666); err != nil {
		t.Fatal(err)
	}
	r.g.HelperLost()
	if st, _ := os.Stat(r.file()); st.Mode().Perm()&0o077 != 0 {
		t.Errorf("mode %v after a rewrite, want no access for group and others", st.Mode().Perm())
	}
	if _, err := os.Stat(r.file() + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the temporary file is left: %v", err)
	}
	// A directory that is made is the daemon's alone.
	sub := filepath.Join(t.TempDir(), "state")
	if err := writeAtomic(filepath.Join(sub, FileName), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(sub); st.Mode().Perm()&0o077 != 0 {
		t.Errorf("directory mode %v, want no access for group and others", st.Mode().Perm())
	}
}

// A file that is not right starts the guard over: no panic, a note in Snapshot, and the file is made well at
// the next write.
func TestDamagedFileStartsOver(t *testing.T) {
	good := func() []byte {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{}))
		r.g.HelperLost()
		b, err := os.ReadFile(r.file())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}()
	big := make([]byte, MaxFileBytes+10)
	for i := range big {
		big[i] = ' '
	}
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("\x00\xff\xfe not json at all")},
		{"truncated", good[:len(good)/2]},
		{"foreign json", []byte(`{"hello":"world"}`)},
		{"foreign list", []byte(`[1,2,3]`)},
		{"other format", []byte(`{"format":"something-else","v":1,"entries":[]}`)},
		{"newer version", []byte(`{"format":"techo5-shaderguard","v":2,"entries":[]}`)},
		{"too big", big},
		{"null", []byte(`null`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			if err := os.WriteFile(r.file(), c.data, 0o600); err != nil {
				t.Fatal(err)
			}
			r.restart("v1")
			if r.g.Snapshot().Load == "" {
				t.Error("no note of the file that was not used")
			}
			if n := len(r.g.Snapshot().Entries); n != 0 {
				t.Errorf("%d entries from a file that is not ours", n)
			}
			k := r.ready("jarvis", 1)
			wantDraw(t, r.g.May(k, Input{}))
			r.g.HelperLost()
			r.restart("v1")
			if r.g.Snapshot().Load != "" {
				t.Errorf("note %q after the file was written again", r.g.Snapshot().Load)
			}
			wantNo(t, r.g.May(k, Input{}), HelperDied, true)
		})
	}
	t.Run("entries that are not right", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{}))
		r.g.HelperLost()
		// Good entry for the first key, bad ones around it.
		var doc = fmt.Sprintf(`{"format":"techo5-shaderguard","v":1,"entries":[
			{"addon":"","source":%q,"gpu":"g","version":"v1","state":"banned","reason":"slow"},
			{"addon":"x","source":"nothex","gpu":"g","version":"v1","state":"banned","reason":"slow"},
			{"addon":"x","source":%q,"gpu":"g","version":"v1","state":"banned","reason":"made up"},
			{"addon":"x","source":%q,"gpu":"g","version":"v1","state":"maybe"},
			{"addon":"x","source":%q,"gpu":"g","version":"v1","state":"trying","fails":-4},
			{"addon":"jarvis","source":%q,"gpu":%q,"version":"v1","state":"banned","reason":"slow"}]}`,
			k.Source, k.Source, k.Source, k.Source, k.Source, gpuName)
		if err := os.WriteFile(r.file(), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		r.restart("v1")
		if n := len(r.g.Snapshot().Entries); n != 1 {
			t.Fatalf("%d entries taken, want the one good one", n)
		}
		wantNo(t, r.g.May(k, Input{}), Slow, true)
		if r.g.Snapshot().Load == "" {
			t.Error("no note of the entries that were dropped")
		}
	})
	t.Run("a directory", func(t *testing.T) {
		r := newRig(t)
		if err := os.Mkdir(r.file(), 0o700); err != nil {
			t.Fatal(err)
		}
		r.restart("v1")
		k := r.ready("jarvis", 1)
		wantNo(t, r.g.May(k, Input{}), NoStore, false) // cannot be written: the frames
	})
}

// A file that cannot be written: every shader that is not marked stays on the frames, nothing is banned for
// it, and it is tried again after StoreRetry.
func TestWriteFailureMeansFrames(t *testing.T) {
	for _, errno := range []error{syscall.ENOSPC, syscall.EROFS, syscall.EIO} {
		t.Run(errno.Error(), func(t *testing.T) {
			r := newRig(t)
			fail := true
			real := r.g.write
			writes := 0
			r.g.write = func(path string, data []byte) error {
				writes++
				if fail {
					return &os.PathError{Op: "write", Path: path, Err: errno}
				}
				return real(path, data)
			}
			k := r.ready("jarvis", 1)
			d := r.g.May(k, Input{})
			wantNo(t, d, NoStore, false)
			if d.Retry.IsZero() {
				t.Error("no time to ask again")
			}
			if r.g.Snapshot().Store == "" {
				t.Error("no note of the write that failed")
			}
			// Asked every frame, it is not written every frame.
			for i := 0; i < 10; i++ {
				r.clk.Add(33 * time.Millisecond)
				wantNo(t, r.g.May(k, Input{}), NoStore, false)
			}
			if writes != 1 {
				t.Errorf("%d writes in half a second, want 1", writes)
			}
			if st, _, _ := r.state(k); st != "" {
				t.Errorf("state %q of a shader whose marker was not written, want none", st)
			}
			// The disk is there again.
			fail = false
			r.clk.Add(StoreRetry)
			wantDraw(t, r.g.May(k, Input{}))
			if r.g.Snapshot().Store != "" {
				t.Errorf("store note %q after a good write", r.g.Snapshot().Store)
			}
		})
	}
}

// A ban that cannot be written is in force in this run, and its marker, which is on the disk, is counted at the
// next start.
func TestBanThatCannotBeWrittenHolds(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.g.May(k, Input{}))
	r.g.write = func(string, []byte) error { return syscall.ENOSPC }
	r.g.HelperLost()
	wantNo(t, r.g.May(k, Input{}), HelperDied, true)
	r.restart("v1")
	k = r.ready("jarvis", 1)
	if st, _, fails := r.state(k); st != Trying || fails != 1 {
		t.Fatalf("after the start: %q, %d fails; want the marker counted once", st, fails)
	}
}

// The real thing: a directory that is a file, and one that is read-only.
func TestUnwritableDirectories(t *testing.T) {
	t.Run("a file instead of the directory", func(t *testing.T) {
		parent := t.TempDir()
		path := filepath.Join(parent, "state")
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		clk := newClock()
		g := Open(Options{Dir: path, Version: "v1", Now: clk.Now, Check: passes})
		k := g.KeyFor("jarvis", src(1), gpuName)
		wantDraw(t, g.Register(context.Background(), k, src(1)))
		wantNo(t, g.May(k, Input{}), NoStore, false)
	})
	t.Run("read-only", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes to a read-only directory")
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		clk := newClock()
		g := Open(Options{Dir: dir, Version: "v1", Now: clk.Now, Check: passes})
		k := g.KeyFor("jarvis", src(1), gpuName)
		wantDraw(t, g.Register(context.Background(), k, src(1)))
		wantNo(t, g.May(k, Input{}), NoStore, false)
		entries, _ := os.ReadDir(dir)
		if len(entries) != 0 {
			t.Errorf("%d files in a read-only directory", len(entries))
		}
	})
}

func passes(context.Context, string) (gpu.CheckResult, error) {
	return gpu.CheckResult{Renderer: gpuName}, nil
}

// The most in one run, the night and the heat, as the guard is given them.
func TestLimitsOfTime(t *testing.T) {
	t.Run("120 seconds in a row", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		for s := 0; s < 120; s++ {
			wantDraw(t, r.g.May(k, Input{}))
			r.clk.Add(time.Second)
		}
		d := r.g.May(k, Input{})
		wantNo(t, d, Limit, false)
		// Asked for on, it stays on the frames; a gap ends the run.
		r.clk.Add(time.Second)
		wantNo(t, r.g.May(k, Input{}), Limit, false)
		r.clk.Add(StreakGap + time.Second)
		wantDraw(t, r.g.May(k, Input{}))
		if _, err := os.Stat(r.file()); err != nil {
			t.Fatal(err)
		}
		r.restart("v1")
		k = r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{})) // a new run starts fresh, and nothing of the limit is stored
	})
	t.Run("night", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{}))
		d := r.g.May(k, Input{Night: true})
		wantNo(t, d, Night, false)
		if !d.Retry.Equal(r.clk.Now().Add(PauseFor)) {
			t.Errorf("retry %v, want %v", d.Retry, r.clk.Now().Add(PauseFor))
		}
		r.clk.Add(PauseFor - time.Second)
		wantNo(t, r.g.May(k, Input{}), Night, false)
		if s := r.g.Snapshot(); s.PausedBy != Night || s.PausedUntil.IsZero() {
			t.Errorf("snapshot %+v: no pause", s)
		}
		r.clk.Add(time.Second)
		wantDraw(t, r.g.May(k, Input{}))
	})
	t.Run("heat", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{TempC: HeatLimitC - 1}))
		wantNo(t, r.g.May(k, Input{TempC: HeatLimitC}), Hot, false)
		// It is over for everyone, not for that shader alone.
		k2 := r.ready("other", 1)
		wantNo(t, r.g.May(k2, Input{TempC: 30}), Hot, false)
		r.clk.Add(PauseFor)
		wantDraw(t, r.g.May(k, Input{TempC: 40}))
		wantDraw(t, r.g.May(k2, Input{TempC: 40}))
	})
	t.Run("heat rising in a run", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantDraw(t, r.g.May(k, Input{TempC: 40}))
		wantDraw(t, r.g.May(k, Input{TempC: 40 + HeatRiseK}))
		wantNo(t, r.g.May(k, Input{TempC: 40 + HeatRiseK + 0.5}), Hot, false)
	})
	t.Run("temperature not known", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		for i := 0; i < 20; i++ {
			wantDraw(t, r.g.May(k, Input{}))
			r.clk.Add(time.Second)
		}
	})
	t.Run("none of it writes anything", func(t *testing.T) {
		r := newRig(t)
		k := r.ready("jarvis", 1)
		wantNo(t, r.g.May(k, Input{Night: true}), Night, false)
		wantNo(t, r.g.May(k, Input{TempC: 99}), Hot, false)
		if _, err := os.Stat(r.file()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the file after a night and a heat: %v, want none", err)
		}
	})
}

// A shader that runs OKAfter without being let go is ok; not before.
func TestOKAfterRunningThreeSeconds(t *testing.T) {
	r := newRig(t)
	k := r.ready("jarvis", 1)
	wantDraw(t, r.run(k, OKAfter-200*time.Millisecond))
	if st, _, _ := r.state(k); st != Trying {
		t.Fatalf("state %q after less than %v, want trying", st, OKAfter)
	}
	// A gap starts the count again: ten short runs are no 3 s.
	r2 := newRig(t)
	k = r2.ready("jarvis", 1)
	for i := 0; i < 10; i++ {
		wantDraw(t, r2.run(k, time.Second))
		r2.clk.Add(time.Minute)
	}
	if st, _, _ := r2.state(k); st != Trying {
		t.Fatalf("state %q after short runs, want trying", st)
	}
}

// Many goroutines at the same shaders; run with -race.
func TestConcurrent(t *testing.T) {
	r := newRig(t)
	var keys []Key
	for i := 0; i < 4; i++ {
		keys = append(keys, r.ready(fmt.Sprintf("addon%d", i), i))
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				k := keys[(w+i)%len(keys)]
				if r.g.May(k, Input{}).Draw {
					r.g.Drew(k, gpu.AddonDrawn{Last: time.Millisecond}, nil)
				}
				switch i % 50 {
				case 7:
					r.g.Unload(k)
				case 31:
					if w == 0 {
						r.g.HelperLost()
					}
				case 41:
					r.g.Register(context.Background(), r.g.KeyFor("new", src(w), gpuName), src(w))
				}
				_ = r.g.Snapshot()
				r.clk.Add(time.Millisecond)
			}
		}(w)
	}
	wg.Wait()
}

func TestMain(m *testing.M) {
	gputest.Main()
	os.Exit(m.Run())
}

// Attach hands the gpu package's lost helper to the guard, here a stand-in helper that dies at its second
// present: the shader that was loaded is banned, and one that was let go before is not.
func TestAttachBansWhatWasInTheLostHelper(t *testing.T) {
	r := newRig(t)
	defer r.g.Attach()()
	gputest.Use(t, gputest.Config{Panel: "4x8", DieAt: 2})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	loaded := r.ready("jarvis", 1)
	letGo := r.ready("other", 1)
	wantDraw(t, r.g.May(loaded, Input{}))
	wantDraw(t, r.g.May(letGo, Input{}))
	r.g.Unload(letGo)
	if err := d.Present(nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Present(nil); err == nil {
		t.Fatal("the helper that dies at its second present answered it")
	}
	deadline := time.Now().Add(10 * time.Second)
	for !r.g.May(loaded, Input{}).Banned {
		if time.Now().After(deadline) {
			t.Fatal("the shader that was in the lost helper is not banned")
		}
		time.Sleep(5 * time.Millisecond)
	}
	wantDraw(t, r.g.May(letGo, Input{}))
}

// Without a Check of its own the guard runs the gpu package's: a shader the stand-in check says is too slow
// is banned, one it passes is taken in.
func TestDefaultCheckIsTheGPUs(t *testing.T) {
	for _, c := range []struct {
		check string
		want  Reason
	}{{"slow-median", Slow}, {"rules", Refused}, {"crash", Crashed}, {"ok", ""}} {
		t.Run(c.check, func(t *testing.T) {
			gputest.Use(t, gputest.Config{Panel: "4x8", Check: c.check})
			clk := newClock()
			g := Open(Options{Dir: t.TempDir(), Version: "v1", Now: clk.Now})
			k := g.KeyFor("jarvis", src(1), "Fake GPU")
			d := g.Register(context.Background(), k, src(1))
			if c.want == "" {
				wantDraw(t, d)
				return
			}
			wantNo(t, d, c.want, true)
		})
	}
}
