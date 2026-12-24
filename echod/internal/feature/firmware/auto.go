package firmware

import (
	"context"
	"log/slog"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// Installing by itself (config.Update.AutoInstall), for a device nobody is going to press Install on:
// one with no Home Assistant, in another home. Overnight, when an update's restart and the minute
// without the device are least noticed, or, if chosen (config.Update.AutoTime), at any time once the
// device has gone unused for a while. Either way only while nobody is using it (use.go).
// A build that does not come up is rolled back by the slot trial as any update is.

const (
	// autoFrom and autoTo are the hours it may install in overnight, local time.
	autoFrom, autoTo = 2, 5

	// autoLook is how often it looks, inside those hours and out.
	autoLook = 15 * time.Minute

	// useLook is how often When idle looks at whether the device is in use: often, so that a short use
	// is not missed.
	useLook = 5 * time.Second

	// idleFor is how long the device has to have gone unused, without a break, before When idle installs.
	idleFor = touchedWithin

	// retryAfter is how long When idle waits after an attempt before it makes another.
	retryAfter = 6 * time.Hour
)

func (u *Firmware) buildAuto() {
	u.auto = &esphome.Switch{
		Base: esphome.Base{
			ObjectID: "update_automatically",
			Name:     "Install updates automatically",
			Icon:     "mdi:update",
			Category: esphome.CategoryConfig,
		},
	}
	u.auto.OnCommand = func(on bool) {
		u.auto.Set(on)
		if err := config.Set().Update().AutoInstall(on); err != nil {
			slog.Error("saving automatic updates failed", "err", err)
		}
		u.reschedule()
		slog.Info("updates install automatically", "on", on)
	}

	u.autoWhen = &esphome.Select{
		Base: esphome.Base{
			ObjectID: "update_automatically_when",
			Name:     "Automatic update time",
			Icon:     "mdi:clock-outline",
			Category: esphome.CategoryConfig,
		},
	}
	component.Bind(u.autoWhen, config.InstallTimes(),
		func(t config.InstallTime) config.InstallTime { return t },
		func(t config.InstallTime) error {
			err := config.Set().Update().AutoTime(t)
			u.reschedule()
			return err
		})
}

// Restore shows the saved settings.
func (u *Firmware) Restore(c config.Config) {
	u.auto.Set(c.Update.AutoInstall)
	u.autoWhen.Set(c.Update.AutoTime.Label())
}

// SetAutoInstall is the setting, from the screen or the setup page.
func (u *Firmware) SetAutoInstall(on bool) { u.auto.OnCommand(on) }

// AutoInstall is whether updates install by themselves.
func (u *Firmware) AutoInstall() bool { return config.Get().Update.AutoInstall }

// SetAutoInstallTime is when updates install by themselves, as chosen on the setup page.
func (u *Firmware) SetAutoInstallTime(t config.InstallTime) { u.autoWhen.OnCommand(t.Label()) }

// AutoInstallTime is when updates install by themselves.
func (u *Firmware) AutoInstallTime() config.InstallTime { return config.Get().Update.AutoTime }

// reschedule has Run work out again how long to wait for the next look, after a setting that says so.
func (u *Firmware) reschedule() {
	select {
	case u.rescheduled <- struct{}{}:
	default:
	}
}

// autoLoop installs by itself. Overnight it has one try a night: a download that fails is tried again
// the next. When idle it installs what the last look found once the device has gone unused for long
// enough (idleWait). A switch left waiting for its restart comes first.
func (u *Firmware) autoLoop(ctx context.Context) {
	defer watchTouch()()
	u.resumeSwitch(ctx)
	night := time.NewTicker(autoLook)
	defer night.Stop()
	use := time.NewTicker(useLook)
	defer use.Stop()
	var tried string // the night last tried, as a date
	idle := newIdleWait(time.Now(), u.rolledBack)
	for {
		select {
		case <-ctx.Done():
			return
		case <-night.C:
			now, c := time.Now(), config.Get().Update
			if c.AutoTime == config.InstallWhenIdle || !autoDue(c.AutoInstall, now, tried, inUse(now)) {
				continue
			}
			tried = now.Format("2006-01-02")
			if !u.autoInstall(ctx) {
				tried = "" // put off, not tried
			}
		case <-use.C:
			if c := config.Get().Update; !c.AutoInstall || c.AutoTime != config.InstallWhenIdle {
				idle.quietSince = time.Time{}
				continue
			}
			triedBefore := idle.triedAt
			if !idle.due(time.Now(), u.Offered()) {
				continue
			}
			if !u.autoInstall(ctx) {
				idle.triedAt, idle.quietSince = triedBefore, time.Time{} // put off, not tried
			}
		}
	}
}

// idleWait is what When idle keeps between its looks at the device.
type idleWait struct {
	quietSince time.Time // since when the device has gone unused, zero while it is in use
	triedAt    time.Time // the last attempt, zero for none
}

// newIdleWait starts the wait. A boot that took an update back out (rolledBack) counts as an attempt
// that failed, so that the same update is not put straight back.
func newIdleWait(now time.Time, rolledBack string) idleWait {
	if rolledBack != "" {
		return idleWait{triedAt: now}
	}
	return idleWait{}
}

// due takes one look at the device and reports whether to install what is offered now, which it then
// counts as an attempt.
func (w *idleWait) due(now time.Time, offered string) bool {
	if active(now) {
		w.quietSince = time.Time{}
		return false
	}
	if w.quietSince.IsZero() {
		w.quietSince = now
	}
	// A touch is use at that moment: the wait starts over from it.
	if t := lastTouch(now); t.After(w.quietSince) {
		w.quietSince = t
	}
	if offered == "" || heldBack(offered) || now.Sub(w.quietSince) < idleFor ||
		!w.triedAt.IsZero() && now.Sub(w.triedAt) < retryAfter {
		return false
	}
	w.triedAt = now
	return true
}

// installByItself is Install as installing by itself asks for it (a stand-in in tests).
var installByItself = (*Firmware).Install

// timeNow is the clock the settings are read against while an install runs; a stand-in in tests.
var timeNow = time.Now

// autoHold is what an install started by itself asks as it goes: whether the device is in use, and
// whether the settings still have it act by itself. Switched off, or Overnight once the hours are over,
// it waits as it does for use; somebody pressing Install releases both.
func autoHold() *update.Hold {
	busy := busyUnderWay()
	return &update.Hold{Busy: func() bool {
		// use is asked first every time, so that it keeps count of the last one.
		return busy() || !autoAllowed(config.Get().Update, timeNow())
	}}
}

// autoAllowed is whether the settings have the device install or restart by itself now.
func autoAllowed(c config.Update, now time.Time) bool {
	return c.AutoInstall && (c.AutoTime == config.InstallWhenIdle || inNight(now))
}

func inNight(now time.Time) bool { return now.Hour() >= autoFrom && now.Hour() < autoTo }

// resumeSettle is how long after starting a switch left waiting is taken up: the device has to be up
// before what it is doing can be told. A variable for the tests.
var resumeSettle = checkSettle

// resumeSwitch takes up a switch made since this boot that an earlier run of the daemon did not restart
// into: it was restarted from Home Assistant, for a new name or time zone, or by a crash. It waits as
// the install that made it did. After a reboot a switch still pending is one that does not take, and
// restarting by itself would go round.
func (u *Firmware) resumeSwitch(ctx context.Context) {
	if !pendingSwitch() || !switchedThisBoot() {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(resumeSettle):
	}
	slog.Info("an update is in place from before the daemon started; restarting into it once the device is free")
	installByItself(u, update.WithHold(ctx, autoHold()))
}

// autoInstall looks for an update and installs it. It reports false when the install was put off
// because the device came into use while it looked or while it downloaded.
func (u *Firmware) autoInstall(ctx context.Context) bool {
	if !update.Published() {
		// A panel's app looks and installs in one go (askApp), and installs nothing that is not newer.
		slog.Info("asking the app to install an update by itself")
		installByItself(u, ctx)
		return true
	}
	u.Check(ctx)
	v := u.Offered()
	switch {
	case v == "":
	case heldBack(v):
		slog.Info("not installing the release rolled back from by itself; waiting for a newer one", "version", v)
	case inUse(time.Now()):
		slog.Info("the device came into use; the update waits", "version", v)
		return false
	default:
		slog.Info("installing an update by itself", "version", v)
		hold := autoHold()
		installByItself(u, update.WithHold(ctx, hold))
		return !hold.PutOff()
	}
	return true
}

// autoDue is whether to look for an update and install it now: switched on, inside the night's hours,
// not tried already tonight, and the device not in use.
func autoDue(on bool, now time.Time, tried string, busy bool) bool {
	return on && !busy && inNight(now) && tried != now.Format("2006-01-02")
}
