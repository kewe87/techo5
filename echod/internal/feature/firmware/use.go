package firmware

import (
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/announce"
	"github.com/HuskerMinion/techo5/echod/internal/feature/babymon"
	"github.com/HuskerMinion/techo5/echod/internal/feature/busy"
	"github.com/HuskerMinion/techo5/echod/internal/feature/media"
	"github.com/HuskerMinion/techo5/echod/internal/feature/sendspin"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// What holds off installing an update by itself, since the restart would cut it off.

const (
	// alarmAhead is how soon an alarm has to be due for the install to wait until it has rung.
	alarmAhead = 15 * time.Minute

	// touchedWithin is how long after a touch of the screen the device still counts as in use.
	touchedWithin = 30 * time.Minute

	// groupHeardWithin is how recently a group's stream has to have sent something audible to count, so
	// that a quiet passage or the gap between two songs is still the music playing.
	groupHeardWithin = time.Minute
)

// The device as installing by itself looks at it; stand-ins in tests.
var (
	deviceLook      = busy.Look
	trackPlaying    = func() bool { playing, _ := media.Get().Playing(); return playing }
	soundComingOut  = func() bool { return speaker.Get().Sounding() }
	groupHeardAt    = func() time.Time { return sendspin.Get().ReceivedAudibleAt() }
	announcing      = func() bool { return announce.Get().Recording() }
	babyListening   = babymon.Listening
	installRunning  = update.Installing
	firstRunPending = func() bool { return config.Get().FirstRunPending() }
)

// touchedAt is when a finger last landed on or lifted from the screen, nil for never (watchTouch).
var touchedAt atomic.Pointer[time.Time]

// lastTouch is when the screen was last touched: now with a finger on it, zero for never.
var lastTouch = func(now time.Time) time.Time {
	if fingerDown() {
		return now
	}
	if t := touchedAt.Load(); t != nil {
		return *t
	}
	return time.Time{}
}

// inUse is whether somebody is using the device, or is about to.
func inUse(now time.Time) bool {
	return active(now) || now.Sub(lastTouch(now)) < touchedWithin
}

// active is inUse apart from the screen being touched: something the device is doing now, or has to do
// shortly.
func active(now time.Time) bool {
	// Not s.Media: a group's server goes on holding the speaker while paused, for as long as its queue
	// waits there, so what is heard is asked instead.
	s := deviceLook(now)
	switch {
	case s.Ring, s.Voice, s.Call, s.Sound, s.Light:
		return true
	// A running timer, however long it has left.
	case !s.NextTimer.IsZero():
		return true
	// Before the clock is set, an alarm's time says nothing.
	case now.Year() >= 2020 && !s.NextAlarm.IsZero() && !s.NextAlarm.After(now.Add(alarmAhead)):
		return true
	}
	if at := groupHeardAt(); !at.IsZero() && now.Sub(at) < groupHeardWithin {
		return true
	}
	// First run still pending is somebody partway through setting the device up (feature/firstrun):
	// it waits until they are done, so nothing restarts under them.
	// Somebody listening to the baby monitor would lose the room until the restart is over, and may not
	// be looking at the page to see it.
	return trackPlaying() || soundComingOut() || announcing() || babyListening() || installRunning() || firstRunPending()
}
