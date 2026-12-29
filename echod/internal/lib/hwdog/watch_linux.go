//go:build linux

package hwdog

import (
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/HuskerMinion/techo5/echod/internal/lib/bootreason"
	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// WatchName is the watch's process name, which boot.sh leaves out when it looks for the daemon: the
// watch is the same program.
const WatchName = "hang-watch"

// beatsFD is the pipe's read end in the watch: the first of its extra files.
const beatsFD = 3

// The tries: per boot in /run, and across boots on userdata.
var (
	restartsFile = "/run/techo5/hang-restarts"
	rebootsFile  = "/data/techo5-linux/hang-reboots"
)

// Watched starts the hang watch for this process, running this program with args, and beats to it
// for as long as the process lives. installing says whether an update is being installed.
func Watched(installing func() bool, args ...string) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd := exec.Command("/proc/self/exe", args...)
	cmd.Args[0] = os.Args[0]
	cmd.ExtraFiles = []*os.File{r} // beatsFD
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
	if err := cmd.Start(); err != nil {
		w.Close()
		return err
	}
	safe.Go("hang watch process", func() {
		err := cmd.Wait()
		slog.Warn("hang watch: ended", "err", err)
	})
	safe.Go("hang watch beats", func() {
		defer w.Close()
		beats(w, DefaultLimits().Every, installing, nil)
	})
	return nil
}

// Watch is the watch process: it listens on the pipe Watched handed it and acts on the process that
// started it, returning once that one has gone.
func Watch() {
	signal.Ignore(syscall.SIGHUP)
	_ = os.WriteFile("/proc/self/comm", []byte(WatchName), 0o644)
	daemon := os.Getppid()
	w := newWatch(DefaultLimits(), daemon)
	w.restarts, w.reboots = Count{restartsFile}, Count{rebootsFile}
	w.reboot = rebootBoard
	w.run(os.NewFile(beatsFD, "beats"), time.Second)
}

// newWatch is a watch over the daemon with pid, which has to be this process's parent.
func newWatch(limits Limits, daemon int) *watch {
	signalDaemon := func(s syscall.Signal) func() {
		return func() {
			// A daemon that has ended leaves its pid to whatever starts next; this process then has
			// another parent.
			if os.Getppid() != daemon {
				return
			}
			if err := syscall.Kill(daemon, s); err != nil {
				slog.Error("hang watch: signaling the daemon failed", "signal", s, "err", err)
			}
		}
	}
	return &watch{
		limits: limits,
		now:    time.Now,
		uptime: uptime,
		// SIGQUIT first: a Go program then writes every goroutine's stack to its log, which is what
		// there is to find the hang by.
		quit: signalDaemon(syscall.SIGQUIT),
		kill: signalDaemon(syscall.SIGKILL),
	}
}

// uptime is how long the kernel has run, zero where it cannot be told (nothing is then restarted).
func uptime() time.Duration {
	var info unix.Sysinfo_t
	if unix.Sysinfo(&info) != nil {
		return 0
	}
	return time.Duration(info.Uptime) * time.Second
}

// rebootBoard restarts the device as one recovering from a fault (Last boot reason). Without init's
// shutdown, which would wait for the daemon that is stuck; and where even the sync before it does not
// return, without that too.
func rebootBoard() {
	if k, err := os.OpenFile("/dev/kmsg", os.O_WRONLY, 0); err == nil {
		_, _ = k.WriteString("<3>techo5: the daemon hangs and restarting it has not helped; restarting the device\n")
		_ = k.Close()
	}
	safe.Go("hang watch reboot", func() {
		if err := bootreason.Reboot(bootreason.Recovery); err != nil {
			slog.Error("hang watch: the restart failed", "err", err)
		}
	})
	safe.Go("hang watch reboot without sync", func() {
		time.Sleep(time.Minute)
		bootreason.Mark(bootreason.Recovery)
		if err := syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART); err != nil {
			slog.Error("hang watch: the restart failed", "err", err)
		}
	})
}
