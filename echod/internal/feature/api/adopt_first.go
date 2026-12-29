package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// A device with no key for Home Assistant, however it came to have none: installed without one (the
// installers' --let-home-assistant-add and --for-someone-else, echoctl's --zero-psk, a Panel's new
// app), or reset for someone else. It takes a Home Assistant only for a while: once the device can be
// reached, a window of firstWindowFor starts, the same kind the setup page opens (adopt.go). If nobody
// adds the device in time, the window shuts with a random key, and the setup page opens another.
//
// The window waits for a network (adoptOnline) since nobody can add the device before it has one, and
// the first start often takes a while to get there. Until the window starts, the device already serves
// with the zero key: that stretch lasts as long as the device takes to get a network, and is unbounded
// only on a device that never gets one, where nobody can reach it either. The window then bounds the
// rest.
//
// The installer's --let-home-assistant-add leaves adoptMarker; it says nothing the missing key does
// not, and is removed. A device that already has a key ignores it: the marker never takes a key away.
// The idea of a fresh device handing itself to the first Home Assistant that asks comes from
// Dashboard Assistant (https://github.com/ajfriesen/DashboardAssistant/blob/feffd7de8b6880ceb7521a7b373425c38c845ed0/daemon/pairing.go);
// none of its code is used here.

// firstInstallWindow is an Echo's first window, longer than the setup page's, since a first install
// often takes a while to get to Home Assistant. It is the longest window there is.
const firstInstallWindow = 30 * time.Minute

// FirstWindow is how long this build's device with no key takes a Home Assistant by itself, for the
// setup page to say.
func FirstWindow() time.Duration { return firstWindowFor }

// adoptMarker is the installer's marker (a variable for the tests).
var adoptMarker = filepath.Join(filepath.Dir(layout.KeyPath), "adopt-on-first-start")

// adoptPoll is how often the device asks whether it can be reached while it cannot (a variable for
// the tests). adoptOnline and firstWindowFor differ per build (keys_echo.go, keys_panel.go).
var adoptPoll = 5 * time.Second

// adoptOnFirstStart is Start's look at a device with no key, after resumeAdoption.
func (a *API) adoptOnFirstStart(ctx context.Context, psk *esphome.PSK) {
	if !psk.IsZero() {
		if _, err := os.Stat(adoptMarker); err == nil {
			slog.Info("api: this device has a key; the installer's marker to let a Home Assistant add it is ignored")
			dropAdoptMarker()
		}
		return
	}
	if !a.AdoptionOpenUntil().IsZero() {
		dropAdoptMarker()
		return // a window kept across a restart (resumeAdoption)
	}
	slog.Warn("api: this device has no key for Home Assistant: once it has a network, one may add it for a limited time only", "for", firstWindowFor)
	done := make(chan struct{})
	a.firstWindow = done
	safe.Go("api first window", func() {
		defer close(done)
		for !adoptOnline() {
			select {
			case <-ctx.Done():
				return // the next start looks again
			case <-time.After(adoptPoll):
			}
		}
		if _, err := a.openFirstWindow(); err != nil {
			slog.Error("api: writing down the window a Home Assistant could add this device in", "err", err)
		}
	})
}

// openFirstWindow starts the window, and says when it shuts; zero when a key or a window is there by
// now. Under a.mu, as keySet writes the key: a key a Home Assistant set while the device waited for
// its network is never left with a window open behind it.
func (a *API) openFirstWindow() (time.Time, error) {
	a.mu.Lock()
	if _, err := os.Stat(keyFile); !errors.Is(err, fs.ErrNotExist) {
		a.mu.Unlock()
		dropAdoptMarker()
		return time.Time{}, nil // a key, set since
	}
	if !a.windowEnds.IsZero() {
		a.mu.Unlock()
		dropAdoptMarker()
		return time.Time{}, nil // a window open already (the setup page's)
	}
	until, err := writeAdoptUntil(firstWindowFor)
	a.runWindow(firstWindowFor) // even when it could not be written down: it must still shut
	a.mu.Unlock()
	dropAdoptMarker()
	slog.Warn("api: a Home Assistant may add this device now; after that it makes a key of its own, and the setup page's \"Let a Home Assistant add this device\" opens another window", "until", until)
	return until, err
}

func dropAdoptMarker() {
	if err := os.Remove(adoptMarker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("api: removing the installer's marker", "err", err)
	}
}
