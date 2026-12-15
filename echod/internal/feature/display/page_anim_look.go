//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// What a shader of the animations is given, and nothing else: the time, the colors, a number for the state and
// a start value. No words, no appointments, no places. The
// numbers are the same four vec4s for each animation:
//
//	prm0 = (state, start value, strength, night)
//	prm1, prm2, prm3 = colors, 0 to 1 each, three used (what each animation does with them is in its file)
//
// The fourth number of prm1, prm2 and prm3 is the pack's own (pageAnim.Params), for an add-on's program.

// The states of the sky (pageanim/sky.glsl).
const (
	skyClear = iota
	skyCloudy
	skyRain
	skyPour
	skySnow
	skySleet
	skyFog
	skyStorm
	skyWind
	skyNoState = -1
)

// skyStateOf is the shader's number for a weather condition (Home Assistant's words), or skyNoState where no
// animation goes with it (a clear night: the night has none; an unknown word). The setting that keeps the
// sky still (weatherAnimation) is skyNow's.
func skyStateOf(cond string) int {
	switch fxFor(cond) {
	case fxClear:
		return skyClear
	case fxCloudy:
		return skyCloudy
	case fxRain:
		return skyRain
	case fxPour, fxHail:
		return skyPour
	case fxSnow:
		return skySnow
	case fxSleet:
		return skySleet
	case fxFog:
		return skyFog
	case fxStorm:
		return skyStorm
	case fxWind:
		return skyWind
	}
	return skyNoState
}

// animColors are the three colors an animation is given, by what it is: from the skin's inks in force.
func animColors(name string, in pageInk) [3]color.RGBA {
	switch name {
	case "sky":
		return [3]color.RGBA{in.Hot, in.Warm, in.Accent}
	case "pulse":
		return [3]color.RGBA{in.Accent, in.Hot, in.Accent}
	}
	return [3]color.RGBA{in.Accent, in.Hot, in.Warm}
}

// animLook is one frame of the animation an over at, its program in the helper's slot: the program, the
// numbers, the clock. elapsed is how long it has run (the shader's time, which begins again at the hour),
// fade 0 to 1 how much of it shows.
func animLook(slot int, an pageAnim, state int, seed float64, at image.Rectangle, in pageInk, night bool, elapsed time.Duration, fade float64) *gpu.AddonLook {
	name, src := an.Name, pageAnimSource(an.Name)
	if an.program().own() {
		name, src = "", an.Source // an add-on's has no say in what the device's names mean
	}
	l := &gpu.AddonLook{
		Program: gpu.FxProgram{Slot: slot, Kind: gpu.FxAddon, Src: src},
		Rect:    at,
		Time:    (elapsed % (gpu.AddonAgeMax * time.Second)).Seconds(),
		Fade:    max(0, min(fade, 1)),
		Every:   gpu.AddonEveryMin,
		For:     gpu.AddonForMax,
	}
	n := 0.0
	if night {
		n = 1
	}
	l.Params[0], l.Params[1], l.Params[2], l.Params[3] = float64(max(state, 0)), seed, 1, n
	for i, c := range animColors(name, in) {
		l.Params[4+4*i], l.Params[5+4*i], l.Params[6+4*i] = float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
		l.Params[7+4*i] = an.Params[i]
	}
	return l
}
