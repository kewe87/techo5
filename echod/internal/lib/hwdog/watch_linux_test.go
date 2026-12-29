//go:build linux

package hwdog

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The helper process of TestARealProcessThatStopsIsKilled: a daemon that beats to fd 3.
func TestMain(m *testing.M) {
	if os.Getenv("HWDOG_TEST_DAEMON") == "1" {
		beats(os.NewFile(beatsFD, "beats"), 20*time.Millisecond, func() bool { return false }, nil)
		os.Exit(0)
	}
	// The helper process of TestWatchedStartsAWatchThatHearsBeats: a watch that hears one beat.
	if out := os.Getenv("HWDOG_TEST_WATCH"); out != "" {
		var b [1]byte
		if _, err := io.ReadFull(os.NewFile(beatsFD, "beats"), b[:]); err != nil {
			os.Exit(1)
		}
		_ = os.WriteFile(out+".new", b[:], 0o644)
		_ = os.Rename(out+".new", out)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Watched runs this program again, with the pipe where the watch looks for it, and beats at once.
func TestWatchedStartsAWatchThatHearsBeats(t *testing.T) {
	out := filepath.Join(t.TempDir(), "heard")
	t.Setenv("HWDOG_TEST_WATCH", out)
	if err := Watched(func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(out); err == nil {
			if string(b) != string(beatInstalling) {
				t.Errorf("heard %q, want %q", b, beatInstalling)
			}
			return
		}
	}
	t.Fatal("the watch heard nothing")
}

// A real process stopped dead is ended by real signals, and the watch returns once it has gone.
func TestARealProcessThatStopsIsKilled(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HWDOG_TEST_DAEMON=1")
	cmd.ExtraFiles = []*os.File{w}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	defer cmd.Process.Kill()
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()

	limits := DefaultLimits()
	limits.Every, limits.Start, limits.StartLimit = 20*time.Millisecond, 0, 0
	limits.Silence, limits.QuitGrace = 300*time.Millisecond, 100*time.Millisecond
	watcher := newWatch(limits, cmd.Process.Pid)
	// newWatch signals only its parent, which here is the helper's: the test signals the child itself.
	signals := make(chan syscall.Signal, 4)
	send := func(s syscall.Signal) func() {
		return func() { signals <- s; _ = cmd.Process.Signal(s) }
	}
	watcher.quit, watcher.kill = send(syscall.SIGQUIT), send(syscall.SIGKILL)
	watcher.restarts = Count{filepath.Join(t.TempDir(), "restarts")}
	done := make(chan struct{})
	go func() {
		defer close(done)
		watcher.run(r, 10*time.Millisecond)
	}()

	time.Sleep(time.Second)
	select {
	case s := <-signals:
		t.Fatalf("a beating process was sent %v", s)
	default:
	}
	if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped process was not ended")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the watch did not end with its daemon")
	}
}
