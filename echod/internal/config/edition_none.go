//go:build dot || spot || panel

package config

// editionLook is nothing on the Dot's, the Spot's and the Panel's builds: they keep upstream's
// defaults. The Jarvis look is the Show's (edition_show.go), and has not run anywhere else.
func editionLook() (EditionLook, bool) { return EditionLook{}, false }
