package config

// EntityGroups is whether the alarm and timer entities and the system ones are listed in Home Assistant on
// two sub-devices of their own rather than on the device itself (feature/api groups.go). Off unless
// somebody turns it on. The two sub-devices are declared either way: Home Assistant removes the entries of
// a sub-device a firmware stops declaring, with the user's changes to them.
type EntityGroups struct {
	On bool `json:"on,omitempty"`
}

type EntityGroupsWriter struct{ st *Store }

// On is taken back when it could not be saved: entities moved for a choice that did not hold would move
// back at the next start, and an area or an automation set up in between would be for the wrong place.
func (w EntityGroupsWriter) On(v bool) error {
	return w.st.UpdateOrUndo(func(c *Config) { c.EntityGroups.On = v })
}
