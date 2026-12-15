//go:build !dot && !spot

package display

import (
	"image"
	"image/draw"
)

// The Show's skins at work (skin.go, skin_looks.go): each frame, after the theme, the skin's own palette
// and its filter over the panel's rows; on the home clock, what it draws behind the time
// (skin_backdrops.go, skin_jarvis.go) and LCARS's frame (skin_lcars.go).

// skinBackdrops are what the skins draw behind the home clock, keyed by the pack's backdrop name.
var skinBackdrops = map[string]func(r *renderer, s scene){
	"synthwave":   (*renderer).synthwaveSun,
	"hal":         (*renderer).halBackdrop,
	"prairie":     (*renderer).prairiePhoto,
	"earthrise":   (*renderer).earthrisePhoto,
	"controlroom": (*renderer).controlFrame,
	"grid":        (*renderer).skinGrid,
	"jarvis":      (*renderer).jarvisBackdrop,
}

// applySkin puts the skin in force on the palette and the panel.
func applySkin(p skinPanel, w, h int) {
	applyTheme(current()) // the skin's palette, if it has one (applyTheme)
	if p != nil {
		p.SetFilter(skinFilterOn(w, h))
	}
}

// skinGrid is the backdrop "grid": the faint grid in the skin's accent, with what the turn screen rests with, if
// it does (restLookNow).
func (r *renderer) skinGrid(s scene) {
	if p := skinPack(); p != nil {
		r.restBackdrop(s, rgb(p.Colors.Accent), restLookNow())
	}
}

// skinBackdrop draws the skin's backdrop behind the home clock: a named backdrop first, else a
// pack's image background when no photo slideshow is showing on screen. What the turn screen rests with has its
// place in the corner over either (restPlanPlain).
func (r *renderer) skinBackdrop(s scene) {
	if b := skinBackdrops[skinBackdropName()]; b != nil {
		b(r, s)
		return
	}
	if s.slideshow != nil {
		return
	}
	if p := skinPack(); p != nil && p.Background.Kind == "image" {
		if img := skinBgImage(p, r.w, r.h); img != nil {
			draw.Draw(r.dst, image.Rect(0, 0, r.w, r.h), img, image.Point{}, draw.Src)
		}
	}
	r.restPend = r.restPlanPlain(s)
}
