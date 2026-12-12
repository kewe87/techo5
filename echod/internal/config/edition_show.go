//go:build !dot && !spot && !panel

package config

// editionLook is the Jarvis Edition's look on the Show's builds (Echo Show, Skylight, ThinkSmart): the
// Jarvis skin and turn screen, the Words clock, the dark Midnight theme and the Saira font, which is
// the skin's own and so is what the words are in with the skin off as well, and "Hey Jarvis" to wake
// it. The names are those of feature/display's skins, turn screens, clock styles, of lib/palette's
// themes, of lib/fonts' families and of the wake word models the image carries; tests keep them true.
func editionLook() (EditionLook, bool) {
	return EditionLook{
		Skin:       "jarvis",
		TurnStyle:  "jarvis",
		ClockStyle: "words",
		Theme:      "Midnight",
		Font:       "saira",
		WakeID:     "hey_jarvis",
	}, true
}
