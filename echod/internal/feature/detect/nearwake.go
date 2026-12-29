package detect

import (
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/mute"
	"github.com/HuskerMinion/techo5/echod/internal/feature/nearest"
	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/feature/ring"
	"github.com/HuskerMinion/techo5/echod/internal/feature/takes"
	"github.com/HuskerMinion/techo5/echod/internal/feature/talkback"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
)

// mayJoinNear is whether a near miss in slot may be claimed once another device has heard the word for
// sure. Only with nothing else going on, where the word heard over the cutoff would simply open a turn:
// with the microphones muted, on a call, in a turn or over a ring, a word this device was not sure of
// changes nothing, and the rules for one it was sure of stay as they are.
func mayJoinNear(slot int, h heard, muted bool) bool {
	return !muted && !h.ringing && !h.turnOpen && h.phase == phone.Idle && routeFor(slot, h) == routeTurn
}

// nearMiss is slot's near miss for feature/nearest, if there is one that may be claimed now.
func (d *Detect) nearMiss(slot int) (nearest.NearMiss, bool) {
	if !isWakeSlot(slot) {
		return nearest.NearMiss{}, false
	}
	peak, cutoff, at, ok := d.engine.NearPeak(slot, time.Now())
	if !ok {
		return nearest.NearMiss{}, false
	}
	muted, err := mute.Get().Muted()
	h := heard{
		phase:    phone.Get().State().Phase,
		talkBack: talkback.Get().Busy(),
		ringing:  ring.IsSounding(),
		turnOpen: voice.Get().Busy(),
		speaking: speakingOver(),
		takes:    takes.Get().Holding(),
	}
	if !mayJoinNear(slot, h, muted || err != nil) {
		return nearest.NearMiss{}, false
	}
	return nearest.NearMiss{Peak: peak, Cutoff: cutoff, At: at, Take: func() {
		// As a detection does before its turn opens (openTurn).
		d.engine.TakeNear(slot, time.Now())
		d.direction.set()
		voice.Get().WakeCrossed(slot, peak, cutoff, at, time.Time{})
		d.scored(slot, peak)
	}}, true
}
