package firmware

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/busy"
)

// quietDevice stands in for a device nobody is using, until the test says otherwise.
func quietDevice(t *testing.T) {
	t.Helper()
	look, playing, sound, group := deviceLook, trackPlaying, soundComingOut, groupHeardAt
	ann, inst, first, touched := announcing, installRunning, firstRunPending, lastTouch
	baby, camera := babyListening, cameraWatched
	t.Cleanup(func() {
		deviceLook, trackPlaying, soundComingOut, groupHeardAt = look, playing, sound, group
		announcing, installRunning, firstRunPending, lastTouch = ann, inst, first, touched
		babyListening, cameraWatched = baby, camera
	})
	no := func() bool { return false }
	deviceLook = func(time.Time) busy.Snapshot { return busy.Snapshot{} }
	trackPlaying, soundComingOut, announcing, installRunning, firstRunPending = no, no, no, no, no
	babyListening, cameraWatched = no, no
	groupHeardAt = func() time.Time { return time.Time{} }
	lastTouch = func(time.Time) time.Time { return time.Time{} }
}

// uses is every way of using the device that holds off an update, each as it is at now.
func uses(now time.Time) map[string]func() {
	yes := func() bool { return true }
	look := func(s busy.Snapshot) func() {
		return func() { deviceLook = func(time.Time) busy.Snapshot { return s } }
	}
	return map[string]func(){
		"an alarm or timer ringing":  look(busy.Snapshot{Ring: true}),
		"a voice turn":               look(busy.Snapshot{Voice: true}),
		"a call or Drop In":          look(busy.Snapshot{Call: true}),
		"an announcement playing":    look(busy.Snapshot{Sound: true}),
		"the wake light":             look(busy.Snapshot{Light: true}),
		"a timer ending soon":        look(busy.Snapshot{NextTimer: now.Add(timerAhead)}),
		"the camera watched":         func() { cameraWatched = yes },
		"an alarm due shortly":       look(busy.Snapshot{NextAlarm: now.Add(alarmAhead)}),
		"a track playing":            func() { trackPlaying = yes },
		"sound from another source":  func() { soundComingOut = yes },
		"a Sendspin stream heard":    func() { groupHeardAt = func() time.Time { return now.Add(-10 * time.Second) } },
		"an announcement recorded":   func() { announcing = yes },
		"an install running":         func() { installRunning = yes },
		"first run":                  func() { firstRunPending = yes },
		"the baby monitor listened":  func() { babyListening = yes },
		"the screen touched lately":  func() { lastTouch = func(time.Time) time.Time { return now.Add(-29 * time.Minute) } },
		"a finger on the screen now": func() { lastTouch = func(now time.Time) time.Time { return now } },
	}
}

func TestEveryUseHoldsOffAnUpdate(t *testing.T) {
	now := time.Date(2026, 9, 30, 3, 0, 0, 0, time.Local)
	for name := range uses(now) {
		t.Run(name, func(t *testing.T) {
			quietDevice(t)
			if inUse(now) {
				t.Fatal("a quiet device counts as in use")
			}
			uses(now)[name]()
			if !inUse(now) {
				t.Error("does not hold off the update")
			}
		})
	}
}

// What is over, or still a while off, holds nothing up.
func TestWhatIsPastOrFarOffDoesNotHoldOffAnUpdate(t *testing.T) {
	now := time.Date(2026, 9, 30, 3, 0, 0, 0, time.Local)
	quietDevice(t)
	deviceLook = func(time.Time) busy.Snapshot {
		// The timer too: one an add-on keeps running for hours must not hold updates off for good.
		return busy.Snapshot{NextAlarm: now.Add(alarmAhead + time.Second), NextTimer: now.Add(timerAhead + time.Second)}
	}
	groupHeardAt = func() time.Time { return now.Add(-groupHeardWithin) }
	lastTouch = func(time.Time) time.Time { return now.Add(-touchedWithin) }
	// A paused group goes on holding the speaker, which busy counts as media.
	s := deviceLook(now)
	s.Media = true
	deviceLook = func(time.Time) busy.Snapshot { return s }
	if inUse(now) {
		t.Error("counts as in use")
	}
}
