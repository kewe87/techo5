package diag

import (
	"sync/atomic"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/feature/activity"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/metrics"
)

// counters is what went wrong, and how often, since the daemon started: total increasing, so Home
// Assistant takes the fall to zero at a restart for what it is and keeps its sums.
type counters struct {
	// reconnects and dropouts are nil where the device cannot tell.
	reconnects *esphome.Sensor
	dropouts   *esphome.Sensor
	accepted   *esphome.Sensor
	rejected   *esphome.Sensor

	link           linkCount
	wakes, refused atomic.Uint64
}

// newCounters builds the counters. links and playback say whether this device can count the Wi-Fi's
// reconnects and the playback's dropouts.
func newCounters(links, playback bool) *counters {
	count := func(id, name, icon string, off bool) *esphome.Sensor {
		s := &esphome.Sensor{
			Base: esphome.Base{
				ObjectID: id, Name: name, Icon: icon, Category: esphome.CategoryDiagnostic,
				DisabledByDefault: off,
			},
			StateClass: esphome.StateClassTotalIncreasing,
		}
		s.Set(0)
		return s
	}
	c := &counters{
		// Off as it comes: every turn a wake word opens is already an event in Home Assistant.
		accepted: count("wake_words_accepted", "Wake words accepted", "mdi:account-voice", true),
		rejected: count("wake_words_rejected", "Wake words rejected", "mdi:account-voice-off", false),
	}
	if links {
		c.reconnects = count("wifi_reconnects", "Wifi reconnects", "mdi:wifi-refresh", false)
	}
	if playback {
		c.dropouts = count("audio_dropouts", "Audio dropouts", "mdi:volume-variant-off", false)
	}
	return c
}

func (c *counters) entities() []esphome.Entity {
	var out []esphome.Entity
	for _, s := range []*esphome.Sensor{c.reconnects, c.dropouts, c.accepted, c.rejected} {
		if s != nil {
			out = append(out, s)
		}
	}
	return out
}

// turn counts a finished turn that a wake word opened. Rejected is one Home Assistant's check said no
// to, or one nothing was said after; one another device answered is that device's, and counts here as
// neither.
func (c *counters) turn(r activity.Report) {
	switch {
	case r.Trigger != activity.WakeWord || r.Reason == activity.AnsweredElsewhere:
	case r.Ended == activity.NoSpeech || r.Reason == activity.WakeRejected:
		c.refused.Add(1)
	default:
		c.wakes.Add(1)
	}
}

// turnedDown counts a wake Home Assistant said no to before any turn opened for it.
func (c *counters) turnedDown() { c.refused.Add(1) }

// sample publishes the counts.
func (c *counters) sample(r metrics.Reader, dropouts func() uint64) {
	c.accepted.Set(float32(c.wakes.Load()))
	c.rejected.Set(float32(c.refused.Load()))
	if c.dropouts != nil {
		c.dropouts.Set(float32(dropouts()))
	}
	if c.reconnects != nil {
		if changes, up, ok := r.Carrier(); ok {
			c.reconnects.Set(float32(c.link.sample(changes, up)))
		}
	}
}

// linkCount turns the kernel's count of the link coming and going into reconnects: every time it came
// back after having been there. The link's first appearance is no reconnect.
type linkCount struct {
	seen, up, had bool
	changes       uint64
	total         uint64
}

// sample takes the kernel's count and whether the link is up now.
func (l *linkCount) sample(changes uint64, up bool) uint64 {
	if !l.seen {
		l.seen, l.up, l.had, l.changes = true, up, up, changes
		return 0
	}
	var came uint64
	switch {
	case changes < l.changes:
		// A new interface (the driver loaded again) counts from the start.
		if up {
			came = 1
		}
	default:
		// The changes alternate, starting with what undoes the state seen last.
		d := changes - l.changes
		if l.up {
			came = d / 2
		} else {
			came = (d + 1) / 2
		}
	}
	// Up again with nothing counted: an interface that could not be read between the two.
	if came == 0 && up && !l.up {
		came = 1
	}
	if came > 0 && !l.had {
		came--
		l.had = true
	}
	l.total += came
	l.had = l.had || up
	l.up, l.changes = up, changes
	return l.total
}
