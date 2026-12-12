package config

// Edition is what this fork's build ships as a device's look, and whether the device has had it.
//
// A build of the Jarvis Edition starts a device in the Jarvis look (edition_show.go) instead of
// upstream's plain one. The settings it sets can not be told "never chosen" from "chosen as the
// default" (see the package comment), so a preset is never a default: it is written into the file
// once, over what is still empty or still upstream's, and the device is marked as having had it.
// After that nobody touches those settings but their owner.
type Edition struct {
	// Applied is the level of the preset the device has had (EditionLevel), empty for none. A later
	// level of the preset can tell a device that has had an earlier one from one that has had none.
	Applied string `json:"applied,omitempty"`
}

// EditionLevel is the preset this build puts on a device. It is the one name for it in the file.
const EditionLevel = "jarvis-1"

// EditionLook is the settings an edition's build presets. An empty one is not preset.
type EditionLook struct {
	Skin       string
	TurnStyle  string
	ClockStyle string
	Theme      string
	Font       string

	// WakeID is the wake word of slot 0. It is the one setting here that changes how the device is
	// talked to, so it goes only on a device that starts from nothing (EditionWriter.Apply).
	WakeID string
}

// EditionPreset is what this build presets, and false for a build that presets nothing.
func EditionPreset() (EditionLook, bool) { return editionLook() }

type EditionWriter struct{ st *Store }

func (w Writer) Edition() EditionWriter { return EditionWriter(w) }

// Apply puts the edition's preset on the device, and reports whether it did.
//
// fresh is a device that starts from nothing: a new one, one reset for someone else, a gift install.
// It gets everything, the wake word included, whether or not it has had the preset. Any other device
// is one that came from another build with its settings: it gets the look once, when it has not had
// the preset, and keeps its wake word, since a device that heard "Alexa" must not stop hearing it with
// an update.
//
// Either way a setting is set only where it is empty or still upstream's own; anything else is the
// owner's. What a preset sets that the owner meant to be empty (no skin chosen on purpose) can not be
// told from one that was never set, and is set too: that is what the migration is for.
//
// Nothing is written for a device that has had it, nor on a build with no preset.
func (w EditionWriter) Apply(fresh bool) (bool, error) {
	look, ok := editionLook()
	if !ok {
		return false, nil
	}
	if !fresh && w.st.Get().Edition.Applied != "" {
		return false, nil
	}
	err := w.st.Update(func(c *Config) {
		c.fillEdition(look, fresh)
		c.Edition.Applied = EditionLevel
	})
	return err == nil, err
}

// fillEdition sets the look where it is empty or upstream's, and the wake word where it is upstream's
// too when wake says so.
func (c *Config) fillEdition(look EditionLook, wake bool) {
	s := &c.Screen
	fill := func(dst *string, v string, upstream ...string) {
		if v == "" {
			return
		}
		for _, u := range append(upstream, "") {
			if *dst == u {
				*dst = v
				return
			}
		}
	}
	fill(&s.Skin, look.Skin)
	fill(&s.TurnStyle, look.TurnStyle)
	fill(&s.ClockStyle, look.ClockStyle)
	fill(&s.Theme, look.Theme, DefaultTheme)
	fill(&s.Font, look.Font)
	if wake {
		c.fillEditionWake(look.WakeID)
	}
}

// fillEditionWake puts id on slot 0 when that slot is still the one a new device comes with (or, with
// no word chosen on purpose, empty), and the word is not already on another slot.
func (c *Config) fillEditionWake(id string) {
	if id == "" || c.Wake.NoneChosen || c.Wake.Uses(id) {
		return
	}
	if len(c.Wake.Words) == 0 {
		c.Wake.Words = defaultWords()
	}
	if w := &c.Wake.Words[0]; w.Addon == "" && (w.ID == DefaultWakeID || w.ID == "") {
		w.ID = id
	}
}
