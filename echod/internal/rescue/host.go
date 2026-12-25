//go:build linux

package rescue

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Host is what this package asks of the device beside files: commands, programs that keep running, a
// restart. The tests bring a device of their own.
type Host interface {
	// Run runs a command to its end and gives what it printed.
	Run(ctx context.Context, name string, args ...string) (string, error)

	// Start starts a program that runs until it is stopped; line, when not nil, gets each line it prints.
	Start(name string, args []string, line func(string)) (Proc, error)

	// Restart restarts the device.
	Restart() error
}

// Proc is a program Host started.
type Proc interface {
	Stop()
	Exited() <-chan struct{}
}

// Device is the Host of a real one.
type Device struct{}

// busybox is the init's own shell, in every image: what has no program of its own is one of its applets.
const busybox = "/bin/busybox.static"

func command(name string, args []string) []string {
	if _, err := exec.LookPath(name); err != nil && exists(busybox) {
		return append([]string{busybox, name}, args...)
	}
	return append([]string{name}, args...)
}

// Run gives a command ten seconds unless ctx says otherwise. An error names the command and not its
// arguments, which may say more than the log should.
func (Device) Run(ctx context.Context, name string, args ...string) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	argv := command(name, args)
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

// Start starts name in a process group of its own. A program an earlier run of this one left behind is
// ended by whoever starts its successor (Network.clear): the init starts this program again after a crash.
func (Device) Start(name string, args []string, line func(string)) (Proc, error) {
	argv := command(name, args)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out *os.File
	if line != nil {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		cmd.Stdout, cmd.Stderr, out = w, w, r
		defer w.Close()
	}
	if err := cmd.Start(); err != nil {
		if out != nil {
			out.Close()
		}
		return nil, fmt.Errorf("starting %s: %w", name, err)
	}
	p := &proc{cmd: cmd, done: make(chan struct{})}
	if out != nil {
		go func() {
			defer out.Close()
			for s := bufio.NewScanner(out); s.Scan(); {
				line(s.Text())
			}
			_, _ = io.Copy(io.Discard, out) // past a line too long to scan: a full pipe would stop the program
		}()
	}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *proc) Exited() <-chan struct{} { return p.done }

func (p *proc) Stop() {
	select {
	case <-p.done:
		return // its number may be another program's by now
	default:
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		_ = syscall.Kill(-p.cmd.Process.Pid, sig)
		select {
		case <-p.done:
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// Restart restarts at once, with everything written on the flash: there is nothing here to shut down.
func (Device) Restart() error {
	unix.Sync()
	return unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART)
}

// Nowhere is the Host of a run on files (serve --root): it does nothing and says so.
type Nowhere struct{}

func (Nowhere) Run(_ context.Context, name string, args ...string) (string, error) {
	return "", fmt.Errorf("%s: not run away from the device", name)
}

func (Nowhere) Start(name string, _ []string, _ func(string)) (Proc, error) {
	return nil, fmt.Errorf("%s: not started away from the device", name)
}

func (Nowhere) Restart() error {
	slog.Warn("a restart, away from the device: nothing happens")
	return nil
}

// --- The light ring.

// Light is a state the ring shows.
type Light int

const (
	LightSearch Light = iota // looking for a network it knows
	LightAP                  // its own network is open
	LightReady               // on a network, waiting for somebody
	LightWork                // installing: do not pull the plug
	LightFault               // the last thing failed, or there is no way to reach it
	LightKey                 // a key waits for the action button
)

// The colors, each a red, green and blue. The violet is the one TECHO5's own hotspot pulses in.
var lights = map[Light][3]byte{
	LightSearch: {0x00, 0x40, 0xFF},
	LightAP:     {0x7A, 0x3C, 0xE6},
	LightReady:  {0x00, 0x60, 0x20},
	LightWork:   {0xFF, 0x80, 0x00},
	LightFault:  {0xFF, 0x00, 0x00},
	LightKey:    {0x50, 0x50, 0x50}, // white, dimmed
}

// ringSegments is how many lights the ring has.
const ringSegments = 12

// Ring shows one state at a time. The driver keeps what it was given, so nothing has to run for it. It is the
// one driver of this board, in a few lines: hardware/led knows them all and brings the daemon with it.
type Ring struct {
	g *Guard

	mu    sync.Mutex
	taken bool
}

// Show lights the whole ring in the state's color. A device whose ring is not there is not told on: the page
// says the same.
func (r *Ring) Show(l Light) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.taken {
		// The kernel animates the ring until it is told not to. led_current is Amazon's 3.18 driver's: the one
		// of Linux 6.1 has none and writes at full current already.
		_ = r.g.PutRing("boot_animation", "0")
		_ = r.g.PutRing("led_current", "0")
		r.taken = true
	}
	c := lights[l]
	_ = r.g.PutRing("frame", strings.Repeat(fmt.Sprintf("%02x%02x%02x", c[0], c[1], c[2]), ringSegments)+"\n")
}
