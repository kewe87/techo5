// The hang watch is for a board whose hardware watchdog the daemon does not feed: a second, small
// process of the daemon's own listens to it over a pipe, and restarts it when it has said nothing
// for too long.
//
// A process of its own rather than the hardware watchdog, because a watchdog can do only one thing,
// reset the board, at once and as often as the fault comes back. This one tries the daemon first,
// resets the board only when that did not help, and gives up after a few tries. It needs nothing of
// the kernel's watchdog driver, which differs between boards, and nothing of the boot scripts.
//
// What it hears says only that the daemon's process still runs. A network or Home Assistant that is
// away changes nothing, and, as with the watchdog, one part of the daemon stuck while the rest runs
// is not seen.

package hwdog

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// What the daemon writes to the watch, one byte at a time.
const (
	beatOK         = byte('.')
	beatInstalling = byte('i') // an update is being installed
)

// Limits are the hang watch's times and counts.
type Limits struct {
	Every time.Duration // how often the daemon beats

	Silence     time.Duration // how long without a beat is a hang
	Start       time.Duration // how long after the watch starts StartLimit holds instead
	StartLimit  time.Duration
	Installing  time.Duration // and this long where the last beat said an update is being installed
	QuitGrace   time.Duration // from asking the daemon to quit to killing it
	Gone        time.Duration // from killing it to giving up on it dying
	RebootAfter time.Duration // uptime before the board is restarted: the boot's own trials run first
	Healthy     time.Duration // beating this long forgets the tries made
	Stall       time.Duration // a watch held up this long judges nothing by that time

	Restarts int // daemon restarts before the board is restarted, per boot
	Reboots  int // board restarts before it gives up, until the daemon has been healthy again
}

// DefaultLimits are the ones the daemon runs with.
func DefaultLimits() Limits {
	return Limits{
		Every:   5 * time.Second,
		Silence: 90 * time.Second,
		Start:   5 * time.Minute, StartLimit: 5 * time.Minute,
		Installing: 30 * time.Minute,
		QuitGrace:  10 * time.Second,
		Gone:       30 * time.Second,
		// Past every slot's and kernel's time on trial (boot.sh: 900 s), which restarts the board itself
		// and must be the one to say what became of the trial.
		RebootAfter: 20 * time.Minute,
		Healthy:     time.Hour,
		Stall:       10 * time.Second,
		Restarts:    2,
		Reboots:     2,
	}
}

// Count is a small number kept in a file of its own.
type Count struct{ Path string }

// Load is the number, zero where there is no file yet or it holds no number.
func (c Count) Load() (int, error) {
	b, err := os.ReadFile(c.Path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0, nil
	}
	return n, nil
}

// Store writes n so that it is there after a reset: a try that could not be counted is not made.
func (c Count) Store(n int) error {
	tmp := c.Path + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strconv.Itoa(n) + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, c.Path); err != nil {
		return err
	}
	// The name is kept by the folder, which is synced for itself; not every system can (the error says
	// nothing about the file).
	if d, err := os.Open(filepath.Dir(c.Path)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// Clear forgets the number.
func (c Count) Clear() { _ = os.Remove(c.Path) }

type stage int

const (
	watching  stage = iota
	quitting        // asked to quit
	killing         // killed
	due             // the board's restart is next, once it may be
	rebooting       // asked for
	gaveUp
)

// watch decides what to do about the daemon from the beats heard. One goroutine calls it.
type watch struct {
	limits Limits
	now    func() time.Time
	uptime func() time.Duration

	restarts Count // cleared by every boot
	reboots  Count // kept across boots

	quit, kill, reboot func()

	stage      stage
	started    time.Time // when the watch began
	last       time.Time // the newest beat
	since      time.Time // when the stage was entered
	checked    time.Time // the newest check
	healthy    time.Time // beats have been coming since
	installing bool
	cleared    bool // the tries are forgotten
	waitSaid   bool
}

func (w *watch) start() {
	now := w.now()
	w.started, w.last, w.healthy, w.checked = now, now, now, now
}

// beat is one byte from the daemon.
func (w *watch) beat(b byte) {
	now := w.now()
	w.last, w.installing = now, b == beatInstalling
	switch w.stage {
	case due, gaveUp:
		slog.Warn("hang watch: the daemon answers again")
		w.stage, w.healthy, w.cleared, w.waitSaid = watching, now, false, false
	}
}

// limit is how long a silence may last now.
func (w *watch) limit(now time.Time) time.Duration {
	switch {
	case w.installing:
		return w.limits.Installing
	case now.Sub(w.started) < w.limits.Start:
		return w.limits.StartLimit
	}
	return w.limits.Silence
}

// check is the watch's own tick.
func (w *watch) check() {
	now := w.now()
	// The whole machine stood still, the watch with it: the daemon had no more chance to beat than
	// the watch had to listen.
	if now.Sub(w.checked) > w.limits.Stall {
		w.last, w.since = now, now
	}
	w.checked = now

	switch w.stage {
	case watching:
		if now.Sub(w.last) >= w.limit(now) {
			w.hung(now)
			return
		}
		if !w.cleared && now.Sub(w.healthy) >= w.limits.Healthy && now.Sub(w.last) < 3*w.limits.Every {
			w.restarts.Clear()
			w.reboots.Clear()
			w.cleared = true
		}
	case quitting:
		if now.Sub(w.since) >= w.limits.QuitGrace {
			slog.Error("hang watch: the daemon did not quit; killing it")
			w.kill()
			w.stage, w.since = killing, now
		}
	case killing:
		if now.Sub(w.since) >= w.limits.Gone {
			slog.Error("hang watch: the daemon cannot be killed")
			w.stage = due
		}
	case due:
		w.restartBoard()
	}
}

// hung restarts the daemon, or has the board restarted once that has been tried often enough.
func (w *watch) hung(now time.Time) {
	silent := now.Sub(w.last).Round(time.Second)
	n, err := w.restarts.Load()
	if err == nil && n < w.limits.Restarts {
		if err = w.restarts.Store(n + 1); err == nil {
			slog.Error("hang watch: nothing from the daemon; restarting it", "silent", silent, "try", n+1)
			w.stage, w.since, w.cleared = quitting, now, false
			w.quit()
			return
		}
	}
	slog.Error("hang watch: nothing from the daemon, and restarting it has not helped",
		"silent", silent, "restarts", n, "err", err)
	w.stage, w.cleared = due, false
	w.restartBoard()
}

// restartBoard restarts the board, waiting where it may not yet and giving up after enough tries.
func (w *watch) restartBoard() {
	if w.installing || w.uptime() < w.limits.RebootAfter {
		if !w.waitSaid {
			slog.Warn("hang watch: waiting to restart the device", "installing", w.installing, "uptime", w.uptime().Round(time.Second))
			w.waitSaid = true
		}
		return
	}
	n, err := w.reboots.Load()
	if err == nil && n < w.limits.Reboots {
		if err = w.reboots.Store(n + 1); err == nil {
			slog.Error("hang watch: restarting the device", "try", n+1)
			w.stage = rebooting
			w.reboot()
			return
		}
	}
	slog.Error("hang watch: giving up; the daemon stays as it is until the device is power cycled",
		"reboots", n, "err", err)
	w.stage = gaveUp
}

// run listens to beats and checks every tick, until the daemon's end of the pipe closes.
func (w *watch) run(beats io.Reader, tick time.Duration) {
	got := make(chan byte)
	go func() {
		defer close(got)
		var b [1]byte
		for {
			if _, err := io.ReadFull(beats, b[:]); err != nil {
				return
			}
			got <- b[0]
		}
	}()
	t := time.NewTicker(tick)
	defer t.Stop()
	w.start()
	for {
		select {
		case b, ok := <-got:
			if !ok {
				return
			}
			w.beat(b)
		case <-t.C:
			w.check()
		}
	}
}

// beats writes a beat at once and then every every, saying each time whether installing, until the
// watch is gone.
func beats(to io.Writer, every time.Duration, installing func() bool, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		b := [1]byte{beatOK}
		if installing() {
			b[0] = beatInstalling
		}
		if _, err := to.Write(b[:]); err != nil {
			slog.Warn("hang watch: gone", "err", err)
			return
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}
