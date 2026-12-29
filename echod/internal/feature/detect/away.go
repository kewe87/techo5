package detect

import "time"

// After a wake word Home Assistant cannot take (voice.Away), the volume words listen for a moment with
// nothing playing, so that the level can still be changed by voice. Their models are loaded for that
// moment only, and each acts as a press of the volume key: there is no music it has to be heard over.

// openAway has the volume words listen for d from now, and unloads them after.
func (d *Detect) openAway(now time.Time, length time.Duration) {
	d.awayUntil.Store(now.Add(length).UnixNano())
	for _, c := range d.commands {
		if c.kind.away {
			c.follow()
			c.after(length, c.follow)
		}
	}
}

// awayOpen is whether that moment lasts at now. It is over at once when Home Assistant is back.
func (d *Detect) awayOpen(now time.Time) bool {
	return now.UnixNano() < d.awayUntil.Load() && (d.homeBack == nil || !d.homeBack())
}

// away is whether this word listens, and acts, for that alone.
func (c *command) away() bool { return c.kind.away && c.d.awayOpen(c.now()) }
