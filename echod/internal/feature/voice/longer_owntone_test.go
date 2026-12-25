package voice

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

// fadingWakeSound gives the device a recording of the owner's own with a long, faint tail: loud for 200 ms,
// then 800 ms some 25 dB down, which the canceller is trusted with for the device's own sounds.
func fadingWakeSound(t *testing.T) {
	t.Helper()
	ms := int(speaker.Rate / 1000)
	ownWakeSamples(t, append(slices.Repeat([]int16{8000}, 200*ms), slices.Repeat([]int16{450}, 800*ms)...))
}

// Longer listening does not take the tail of a wake sound of the owner's own for somebody speaking, with
// the canceller on, and sends what is said after it uncut.
func TestLongerListeningWaitsOutARecordedWakeSound(t *testing.T) {
	wasClock := clock
	t.Cleanup(func() { streams.Wait(); clock = wasClock })
	g := newLongRig(t)
	g.says = []string{"next"}
	c := g.c
	fadingWakeSound(t)
	if err := config.Set().Wake(0).FollowUpTone(config.ToneHA); err != nil {
		t.Fatal(err)
	}
	if err := config.Set().Microphone().Cancel(true); err != nil {
		t.Fatal(err)
	}
	now, mu := time.Now(), sync.Mutex{}
	clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	pass := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }

	// The moment looked at lies between the two: past what holds the microphone for a sound the canceller
	// takes out, and before the recording has been heard to its end.
	const moment = 500 * time.Millisecond
	lead, length, ok := c.ownHeard(0, true)
	if !ok || toneEnds(0, true) >= moment || lead+length <= moment+500*time.Millisecond {
		t.Fatalf("not the sound this test needs: own %v, tone ends %v, heard until %v", ok, toneEnds(0, true), lead+length)
	}

	g.played(60 * time.Second)
	g.say(t, room(100*time.Millisecond, 60)) // the listening has taken its time from the clock
	pass(moment)
	g.say(t, room(600*time.Millisecond, 60), toneFor(500*time.Millisecond, 1500), room(time.Second, 60))
	for len(c.events) > 0 {
		c.handle(<-c.events)
	}
	if c.phase != phaseListening || c.longer == nil || c.longer.spoke {
		t.Fatalf("the sound's tail was taken for somebody: %v, %+v", c.phase, c.longer)
	}

	pass(lead + length)
	g.say(t, room(2*time.Second, 60), toneFor(400*time.Millisecond, 1500), room(3*time.Second, 60))
	g.run(t, func() bool { _, _, asked := g.state(); return asked == 1 })
	if got := g.got[0]; got < 2*samplesIn(time.Second) || got > 2*samplesIn(4*time.Second) {
		t.Errorf("%d bytes sent", got)
	}
}
