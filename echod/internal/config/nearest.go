package config

import "time"

// Nearest is how this device takes part in deciding which of several devices that heard the same wake
// word answers it (feature/nearest).
type Nearest struct {
	// Off is whether it stays out. Taking part is the default: every device that shares a house word
	// takes part until someone turns it off, and an older file's "on" is read as nothing. With no
	// house word it changes nothing: it fails open (feature/nearest). Off, it answers every wake word
	// it hears, and Home Assistant keeps whichever device reached it first.
	Off bool `json:"off,omitempty"`

	// WindowMs is how long it waits, after its own wake word, to hear from the others. Zero is the
	// default.
	WindowMs int `json:"window_ms,omitempty"`

	// Offset is added to how well it heard the word, in dB, to even out hardware: a device that loses
	// when spoken to right beside it is raised, one that answers from across the room is lowered.
	Offset int `json:"offset,omitempty"`

	// NearMissOff is whether this device leaves its near misses alone. By default a wake word it heard
	// just under its cutoff is still claimed once another device has heard the same one for sure, and
	// answered here if it was heard more clearly here.
	NearMissOff bool `json:"near_miss_off,omitempty"`
}

const (
	// DefaultNearestWindowMs covers one device detecting the word a little later than another, and
	// the trip across Wi-Fi, which an access point can hold up for a while.
	DefaultNearestWindowMs = 300
	MinNearestWindowMs     = 100
	MaxNearestWindowMs     = 500

	MinNearestOffset = -30
	MaxNearestOffset = 30
)

// Enabled is whether this device takes part.
func (n Nearest) Enabled() bool { return !n.Off }

// NearMiss is whether a near miss here is claimed when another device heard the word for sure.
func (n Nearest) NearMiss() bool { return !n.NearMissOff }

// Window is how long to wait to hear from the others.
func (n Nearest) Window() time.Duration {
	ms := n.WindowMs
	if ms == 0 {
		ms = DefaultNearestWindowMs
	}
	return time.Duration(min(max(ms, MinNearestWindowMs), MaxNearestWindowMs)) * time.Millisecond
}

type NearestWriter struct{ st *Store }

func (w NearestWriter) On(v bool) error {
	return w.st.Update(func(c *Config) { c.Nearest.Off = !v })
}

func (w NearestWriter) NearMiss(v bool) error {
	return w.st.Update(func(c *Config) { c.Nearest.NearMissOff = !v })
}

func (w NearestWriter) WindowMs(ms int) error {
	ms = min(max(ms, MinNearestWindowMs), MaxNearestWindowMs)
	return w.st.Update(func(c *Config) { c.Nearest.WindowMs = ms })
}

func (w NearestWriter) Offset(db int) error {
	db = min(max(db, MinNearestOffset), MaxNearestOffset)
	return w.st.Update(func(c *Config) { c.Nearest.Offset = db })
}
