package hwdog

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// bench is a watch with a clock the test moves, and what the watch did.
type bench struct {
	w    *watch
	now  time.Time
	up   time.Duration
	did  []string
	daem bool // whether the daemon is beating
	say  byte
}

// newBench is a watch on a board booted an hour ago unless the test says otherwise, whose tries are kept
// in run and data. Each call is a new watch, as each start of the daemon has one.
func newBench(t *testing.T, run, data string) *bench {
	t.Helper()
	b := &bench{now: time.Unix(100000, 0), up: time.Hour, daem: true, say: beatOK}
	b.w = &watch{
		limits:   DefaultLimits(),
		now:      func() time.Time { return b.now },
		uptime:   func() time.Duration { return b.up },
		restarts: Count{filepath.Join(run, "hang-restarts")},
		reboots:  Count{filepath.Join(data, "hang-reboots")},
		quit:     func() { b.did = append(b.did, "quit") },
		kill:     func() { b.did = append(b.did, "kill") },
		reboot:   func() { b.did = append(b.did, "reboot") },
	}
	b.w.start()
	return b
}

// pass moves the clock on by d, a second at a time, the daemon beating every Every while it does.
func (b *bench) pass(d time.Duration) {
	every := int(b.w.limits.Every / time.Second)
	for i := range int(d / time.Second) {
		b.now = b.now.Add(time.Second)
		b.up += time.Second
		if b.daem && i%every == 0 {
			b.w.beat(b.say)
		}
		b.w.check()
	}
}

func (b *bench) want(t *testing.T, did ...string) {
	t.Helper()
	if !slices.Equal(b.did, did) {
		t.Fatalf("the watch did %v, want %v", b.did, did)
	}
}

func tries(t *testing.T, c Count) int {
	t.Helper()
	n, err := c.Load()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A healthy daemon, with no network and no Home Assistant as far as the watch can tell or care, is left
// alone for hours.
func TestAHealthyDaemonIsLeftAlone(t *testing.T) {
	b := newBench(t, t.TempDir(), t.TempDir())
	b.pass(5 * time.Hour)
	b.want(t)
}

func TestAHungDaemonIsAskedToQuitThenKilled(t *testing.T) {
	b := newBench(t, t.TempDir(), t.TempDir())
	b.pass(10 * time.Minute)
	b.daem = false
	b.pass(80 * time.Second)
	b.want(t)
	b.pass(15 * time.Second)
	b.want(t, "quit")
	b.pass(10 * time.Second)
	b.want(t, "quit", "kill")
	if n := tries(t, b.w.restarts); n != 1 {
		t.Errorf("%d restarts counted, want 1", n)
	}
}

// A start may take long: the daemon is given StartLimit in its first minutes.
func TestASlowStartIsWaitedFor(t *testing.T) {
	b := newBench(t, t.TempDir(), t.TempDir())
	b.daem = false
	b.pass(4*time.Minute + 50*time.Second)
	b.want(t)
	b.daem = true
	b.pass(time.Minute)
	b.want(t)

	b = newBench(t, t.TempDir(), t.TempDir())
	b.daem = false
	b.pass(5*time.Minute + 2*time.Second)
	b.want(t, "quit")
}

// While an update is installing the daemon gets half an hour, and the board is never restarted.
func TestAnUpdateIsNotInterrupted(t *testing.T) {
	run, data := t.TempDir(), t.TempDir()
	b := newBench(t, run, data)
	b.pass(10 * time.Minute)
	b.say = beatInstalling
	b.pass(time.Minute)
	b.daem = false
	b.pass(29 * time.Minute)
	b.want(t)
	b.pass(2 * time.Minute)
	b.want(t, "quit", "kill")
}

// The board is not restarted during an install even once restarting the daemon is used up.
func TestNoBoardRestartDuringAnUpdate(t *testing.T) {
	run, data := t.TempDir(), t.TempDir()
	if err := (Count{filepath.Join(run, "hang-restarts")}).Store(2); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, run, data)
	b.say = beatInstalling
	b.pass(time.Minute)
	b.daem = false
	b.pass(3 * time.Hour)
	b.want(t)
}

// The daemon first, twice, then the board, twice, and then nothing more.
func TestItGivesUpAfterAFewTries(t *testing.T) {
	data := t.TempDir()
	for boot := range 3 {
		run := t.TempDir() // /run is empty after every boot
		// Every start of the daemon hangs after six minutes; a killed one takes its watch with it.
		hang := func() *bench {
			b := newBench(t, run, data)
			b.pass(6 * time.Minute)
			b.daem = false
			b.pass(105 * time.Second)
			return b
		}
		hang().want(t, "quit", "kill")
		hang().want(t, "quit", "kill")
		last := hang()
		if boot < 2 {
			last.want(t, "reboot")
			continue
		}
		last.pass(time.Hour)
		last.want(t)
		if last.w.stage != gaveUp {
			t.Fatalf("stage %v, want to have given up", last.w.stage)
		}
	}
	if n := tries(t, Count{filepath.Join(data, "hang-reboots")}); n != 2 {
		t.Errorf("%d board restarts counted, want 2", n)
	}
}

// An hour of beats forgets the tries.
func TestAHealthyHourForgetsTheTries(t *testing.T) {
	run, data := t.TempDir(), t.TempDir()
	for _, c := range []Count{{filepath.Join(run, "hang-restarts")}, {filepath.Join(data, "hang-reboots")}} {
		if err := c.Store(2); err != nil {
			t.Fatal(err)
		}
	}
	b := newBench(t, run, data)
	b.pass(59 * time.Minute)
	if tries(t, b.w.reboots) != 2 {
		t.Fatal("forgotten before the hour")
	}
	b.pass(2 * time.Minute)
	if tries(t, b.w.restarts) != 0 || tries(t, b.w.reboots) != 0 {
		t.Error("the tries are still counted after a healthy hour")
	}
}

// In the boot's first minutes the slot and kernel trials restart the board themselves.
func TestTheBoardIsNotRestartedWhileTheBootIsYoung(t *testing.T) {
	run, data := t.TempDir(), t.TempDir()
	if err := (Count{filepath.Join(run, "hang-restarts")}).Store(2); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, run, data)
	b.up = 2 * time.Minute
	b.daem = false
	b.pass(17 * time.Minute)
	b.want(t)
	b.pass(2 * time.Minute)
	b.want(t, "reboot")
}

// A daemon that comes back before the board may be restarted keeps the board up.
func TestADaemonThatComesBackKeepsTheBoardUp(t *testing.T) {
	run := t.TempDir()
	if err := (Count{filepath.Join(run, "hang-restarts")}).Store(2); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, run, t.TempDir())
	b.up = time.Minute
	b.daem = false
	b.pass(8 * time.Minute)
	b.daem = true
	b.pass(30 * time.Minute)
	b.want(t)
}

// A board restart that could not be counted would be made for ever, so it is not made.
func TestNoBoardRestartThatCannotBeCounted(t *testing.T) {
	run := t.TempDir()
	if err := (Count{filepath.Join(run, "hang-restarts")}).Store(2); err != nil {
		t.Fatal(err)
	}
	b := newBench(t, run, filepath.Join(t.TempDir(), "not-there"))
	b.daem = false
	b.pass(10 * time.Minute)
	b.want(t)
	if b.w.stage != gaveUp {
		t.Errorf("stage %v, want to have given up", b.w.stage)
	}
}

// A daemon the kernel cannot kill leaves only the board's restart.
func TestAnUnkillableDaemonRestartsTheBoard(t *testing.T) {
	b := newBench(t, t.TempDir(), t.TempDir())
	b.pass(10 * time.Minute)
	b.daem = false
	b.pass(3 * time.Minute)
	b.want(t, "quit", "kill", "reboot")
}

// A watch that was itself held up, the whole machine standing still, judges nothing by that time.
func TestAStalledMachineIsNotAHang(t *testing.T) {
	b := newBench(t, t.TempDir(), t.TempDir())
	b.pass(10 * time.Minute)
	b.now = b.now.Add(10 * time.Minute)
	b.w.check()
	b.pass(time.Minute)
	b.want(t)
}

func TestBeatsSayWhetherAnUpdateIsInstalling(t *testing.T) {
	r, w := io.Pipe()
	stop := make(chan struct{})
	installing := make(chan bool, 2)
	installing <- false
	installing <- true
	go beats(w, time.Millisecond, func() bool { return <-installing }, stop)
	var got [2]byte
	if _, err := io.ReadFull(r, got[:]); err != nil {
		t.Fatal(err)
	}
	if got != [2]byte{beatOK, beatInstalling} {
		t.Errorf("beats %q, want %q", got[:], []byte{beatOK, beatInstalling})
	}
	close(stop)
	r.Close()
}

func TestCountsHoldNumbers(t *testing.T) {
	c := Count{filepath.Join(t.TempDir(), "n")}
	if n := tries(t, c); n != 0 {
		t.Fatalf("no file: %d, want 0", n)
	}
	if err := c.Store(2); err != nil {
		t.Fatal(err)
	}
	if n := tries(t, c); n != 2 {
		t.Fatalf("%d, want 2", n)
	}
	if err := os.WriteFile(c.Path, []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := tries(t, c); n != 0 {
		t.Errorf("junk: %d, want 0", n)
	}
	c.Clear()
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Error("not cleared")
	}
}
