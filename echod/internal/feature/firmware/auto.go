package firmware

import (
	"context"
	"log/slog"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// Installing by itself (config.Update.AutoInstall), for a device nobody is going to press Install on:
// one with no Home Assistant, in another home. Overnight, when an update's restart and the minute
// without the device are least noticed, and only while nobody is using it (use.go).
// A build that does not come up is rolled back by the slot trial as any update is.

const (
	// autoFrom and autoTo are the hours it may install in, local time.
	autoFrom, autoTo = 2, 5

	// autoLook is how often it looks, inside those hours and out.
	autoLook = 15 * time.Minute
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
		slog.Info("updates install automatically", "on", on)
	}
}

// Restore shows the saved setting.
func (u *Firmware) Restore(c config.Config) { u.auto.Set(c.Update.AutoInstall) }

// SetAutoInstall is the setting, from the screen or the setup page.
func (u *Firmware) SetAutoInstall(on bool) { u.auto.OnCommand(on) }

// AutoInstall is whether updates install by themselves.
func (u *Firmware) AutoInstall() bool { return config.Get().Update.AutoInstall }

// autoLoop installs overnight. One try a night: a download that fails is tried again the next.
func (u *Firmware) autoLoop(ctx context.Context) {
	defer watchTouch()()
	t := time.NewTicker(autoLook)
	defer t.Stop()
	var tried string // the night last tried, as a date
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		if !autoDue(config.Get().Update.AutoInstall, now, tried, inUse(now)) {
			continue
		}
		tried = now.Format("2006-01-02")
		if !u.autoInstall(ctx) {
			tried = "" // put off, not tried
		}
	}
}

// installByItself is Install as installing by itself asks for it (a stand-in in tests).
var installByItself = (*Firmware).Install

// autoInstall looks for an update and installs it. It reports false when the install was put off
// because the device came into use while it looked.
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
		installByItself(u, ctx)
	}
	return true
}

// autoDue is whether to look for an update and install it now: switched on, inside the night's hours,
// not tried already tonight, and the device not in use.
func autoDue(on bool, now time.Time, tried string, busy bool) bool {
	return on && !busy && now.Hour() >= autoFrom && now.Hour() < autoTo && tried != now.Format("2006-01-02")
}
