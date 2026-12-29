package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// Letting a Home Assistant add the device, for a household whose own Home Assistant has no key for
// it: a device that left the Home Assistant it had (leave.go), or one handed on without its key. For
// adoptWindow the device serves with the all-zeros key, the library's "not provisioned": the first Home
// Assistant to add it sets a key of its own, and the device serves with that key from then on. If none
// does, the window shuts itself with a new random key. The key is never shown anywhere.
//
// Opened from the setup page or the device's own screen, after the press on the device that lets a
// browser in: somebody is standing at the device. Whatever Home Assistant has the device now loses it.
// A device with no key opens a window by itself (adopt_first.go).
//
// The window is counted down on the monotonic clock, not the time of day: a device's clock starts in
// 1970 and jumps when the network sets it. What is left of it is written down as it goes, so a restart
// goes on from there.

const adoptWindow = 15 * time.Minute

// keyFile is the device's key (a variable for the tests), and adoptPath holds an open window: when it
// shuts by the clock and how much of it was left, so a restart inside the window keeps it and one after
// it shuts it rather than leaving the device open.
var (
	keyFile   = layout.KeyPath
	adoptPath = filepath.Join(filepath.Dir(layout.KeyPath), "adopt-until")
)

// windowTick is how often what is left of an open window is written down, and what each restart costs
// it: so pulling the power over and over uses the window up rather than starting it again (a variable
// for the tests).
var windowTick = time.Minute

// keySetAfter is how long the answer to a Home Assistant that set the key has to reach it before every
// connection is closed. A variable, for tests.
var keySetAfter = 2 * time.Second

// OpenAdoption opens the window, and says when it shuts.
func (a *API) OpenAdoption() (time.Time, error) {
	a.mu.Lock()
	until, err := writeAdoptUntil(adoptWindow)
	if err != nil {
		a.mu.Unlock()
		return time.Time{}, err
	}
	// Removed rather than written as zeros: a missing key is what loadPSK already reads as not
	// provisioned, and it is how every device started before the installer wrote one.
	if err := os.Remove(keyFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.mu.Unlock()
		return time.Time{}, err
	}
	a.runWindow(adoptWindow)
	a.mu.Unlock()
	slog.Warn("api: a Home Assistant may add this device now", "until", until)
	a.serveWith(esphome.Unprovisioned())
	return until, nil
}

// AdoptionOpenUntil is when the open window shuts, by the clock as it is now; zero when none is open.
func (a *API) AdoptionOpenUntil() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.windowEnds.IsZero() {
		return time.Time{}
	}
	left := time.Until(a.windowEnds)
	if left <= 0 {
		return time.Time{}
	}
	return time.Now().Add(left).Truncate(time.Second)
}

// resumeAdoption is Start's look at a window left open across a restart: with time left, it goes on
// and is shut when that runs out; past its time, it is shut now and the key to serve with is the new one.
func (a *API) resumeAdoption(psk *esphome.PSK) *esphome.PSK {
	until, left, ok := readAdopt()
	if !ok {
		return psk
	}
	if !psk.IsZero() {
		_ = os.Remove(adoptPath) // a key was set before the restart: nothing left to shut
		return psk
	}
	if left = windowLeft(until, left, time.Now()) - windowTick; left <= 0 {
		k, err := shutAdoption()
		if err != nil {
			slog.Error("api: shutting the window a Home Assistant could add this device in", "err", err)
		}
		if k == nil {
			return psk
		}
		return k
	}
	if _, err := writeAdoptUntil(left); err != nil {
		slog.Error("api: writing down what is left of the window", "err", err)
	}
	a.mu.Lock()
	a.runWindow(left)
	a.mu.Unlock()
	slog.Warn("api: a Home Assistant may still add this device", "for", left.Round(time.Second))
	return psk
}

// clockSet is whether a time was read from a clock that has been set: one that has not starts in 1970.
func clockSet(t time.Time) bool { return t.Year() >= 2025 }

// windowLeft is how much of a window is left after a restart: what was last written down, never more
// than the longest window there is, and no longer than until the written end when both that end and
// the clock now have been set.
func windowLeft(until time.Time, left time.Duration, now time.Time) time.Duration {
	left = min(left, firstInstallWindow)
	if clockSet(until) && clockSet(now) {
		left = min(left, until.Sub(now))
	}
	return left
}

// runWindow counts an open window down from left. With mu held.
func (a *API) runWindow(left time.Duration) {
	a.stopWindow()
	a.windowEnds = time.Now().Add(left)
	a.armWindow()
}

// armWindow sets the next look at the open window. With mu held.
func (a *API) armWindow() {
	gen := a.windowGen
	a.windowTimer = time.AfterFunc(min(windowTick, time.Until(a.windowEnds)), func() { a.windowDue(gen) })
}

// stopWindow ends the count, and leaves a timer already on its way with nothing to do. With mu held.
func (a *API) stopWindow() {
	a.windowGen++
	if a.windowTimer != nil {
		a.windowTimer.Stop()
		a.windowTimer = nil
	}
	a.windowEnds = time.Time{}
}

// windowDue writes down what is left of the window, or shuts it when nothing is.
func (a *API) windowDue(gen int) {
	// Under a.mu, as keySet writes the key: a key set by a Home Assistant in the same instant must
	// not be written over by the window's own, or the device would serve one and keep the other.
	a.mu.Lock()
	if gen != a.windowGen {
		a.mu.Unlock()
		return // a window opened again since, or a key was set: not this timer's to shut
	}
	if _, err := os.Stat(keyFile); !errors.Is(err, fs.ErrNotExist) {
		a.stopWindow()
		a.mu.Unlock()
		return // a Home Assistant set its key in the window
	}
	if left := time.Until(a.windowEnds); left > 0 {
		if _, err := writeAdoptUntil(left); err != nil {
			slog.Debug("api: writing down what is left of the window", "err", err)
		}
		a.armWindow()
		a.mu.Unlock()
		return
	}
	a.stopWindow()
	k, err := shutAdoption()
	// Queued under the same lock, so a key a Home Assistant sets on its last moment's connection
	// (keySet, which clears the queue) wins over the window's: the device then serves the key it keeps.
	a.nextPSK = k
	a.mu.Unlock()
	if err != nil {
		slog.Error("api: shutting the window a Home Assistant could add this device in", "err", err)
	}
	a.Reconnect()
}

// shutAdoption ends a window nobody used: a new random key, which nobody holds. A key that could not
// be saved is returned with the error, to be served all the same: the device does not stay open.
func shutAdoption() (*esphome.PSK, error) {
	var k esphome.PSK
	if _, err := rand.Read(k[:]); err != nil {
		return nil, err
	}
	if k.IsZero() {
		return nil, errors.New("api: the new key came out as zeros")
	}
	if err := writePSK(keyFile, k); err != nil {
		return &k, err
	}
	_ = os.Remove(adoptPath)
	slog.Warn("api: no Home Assistant added this device in time, so it has a new key now; to add it, open the window again with the setup page's \"Let a Home Assistant add this device\"")
	return &k, nil
}

// keySet is a Home Assistant setting the device's key. It is kept, and is the key in force from now
// on: the server that took it serves with it, and so does every server after (Run makes a new one each
// time it listens). Everybody connected is let go for it: with no key before, the zero key would go on
// letting anybody in until the next restart; with another key before, whoever came with that one would
// stay, and its address stay Home Assistant's to the features that go by it (lib/hapeers, which
// nextServer empties). The same key again changes nothing.
func (a *API) keySet(k esphome.PSK) error {
	a.mu.Lock()
	if err := writePSK(keyFile, k); err != nil {
		a.mu.Unlock()
		return err
	}
	a.stopWindow()
	_ = os.Remove(adoptPath)
	// A key queued by the window's timer a moment ago is not the one kept now: this one is.
	a.nextPSK = nil
	unkeyed, another := a.unkeyed, a.key == nil || *a.key != k
	a.useKey(&k)
	a.mu.Unlock()
	if unkeyed {
		slog.Info("api: a Home Assistant added this device and set its key")
	} else if another {
		slog.Info("api: a Home Assistant gave this device another key")
	}
	if another {
		// After the answer has gone back: the reconnect closes the connection it is going out on. It
		// serves the key in force when it runs, not this one: a second key set in the time
		// between is the one saved, and serving this one would leave the device serving one key and
		// keeping another.
		time.AfterFunc(keySetAfter, func() {
			a.mu.Lock()
			now := a.key
			a.mu.Unlock()
			a.serveWith(now)
		})
	}
	return nil
}

// writeAdoptUntil records a window with d left, for resumeAdoption to find after a restart, and says
// when it shuts by the clock.
func writeAdoptUntil(d time.Duration) (time.Time, error) {
	until := time.Now().Add(d).Truncate(time.Second)
	return until, writeWhole(adoptPath, fmt.Sprintf("%s %s\n", until.UTC().Format(time.RFC3339), d.Round(time.Millisecond)))
}

// readAdopt is the window written down. One written by an earlier release says only when it shuts,
// and is given the longest window there is to have left at most (windowLeft).
func readAdopt() (until time.Time, left time.Duration, ok bool) {
	b, err := os.ReadFile(adoptPath)
	if err != nil {
		return time.Time{}, 0, false
	}
	end, rest, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	if until, err = time.Parse(time.RFC3339, end); err != nil {
		return time.Time{}, 0, false
	}
	if rest == "" {
		return until, firstInstallWindow, true
	}
	if left, err = time.ParseDuration(rest); err != nil {
		return time.Time{}, 0, false
	}
	return until, left, true
}

// serveWith has the server take a new key: every client is dropped, and the server listens again with
// it (Run applies it between serving and listening, the one moment nothing reads it).
func (a *API) serveWith(k *esphome.PSK) {
	a.mu.Lock()
	a.nextPSK = k
	a.mu.Unlock()
	a.Reconnect()
}

func (a *API) takeNextPSK() *esphome.PSK {
	a.mu.Lock()
	defer a.mu.Unlock()
	k := a.nextPSK
	a.nextPSK = nil
	if k != nil {
		a.useKey(k)
	}
	return k
}
