//go:build !dot && !spot

package display

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/shaderguard"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

const shaderTestStyle = addonStylePrefix + "orbit"

// shaderRig is turnShaders with a stand-in screen and guard, and a look whose phases have the program "ring"
// and one plain white frame.
type shaderRig struct {
	g     *turnShaders
	dev   *fakeAnimDev
	guard *fakeAnimGuard
	v     *turnPackView
	now   time.Time
	fit   bool
	temp  float64
	said  []addonapi.TurnShaderState
	r     *renderer
}

func newShaderRig(t *testing.T) *shaderRig {
	t.Helper()
	k := &shaderRig{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), fit: true}
	frame := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range frame.Pix {
		frame.Pix[i] = 255
	}
	ph := addonapi.TurnPhase{Frames: []string{"still"}, Shader: &addonapi.TurnShaderRef{Name: "ring", Params: []float64{0.5, 2}}}
	k.v = &turnPackView{
		pack: addonapi.TurnPack{Phases: map[string]addonapi.TurnPhase{
			addonapi.TurnListening: ph, addonapi.TurnThinking: ph, addonapi.TurnReplying: ph, addonapi.TurnDone: ph}},
		frames:  map[string]*image.RGBA{"still": frame},
		keys:    map[*image.RGBA]string{frame: "still"},
		shaders: map[string]turnShaderView{"ring": {source: "vec4 shade(vec2 p) { return vec4(0.0); }", textures: []turnShaderTexture{{frame, 7}}}},
	}
	k.dev = &fakeAnimDev{now: func() time.Time { return k.now }, gpuOK: true}
	k.guard = &fakeAnimGuard{register: shaderguard.Decision{Draw: true}, may: shaderguard.Decision{Draw: true}}
	k.g = newTurnShaders(turnShaderSeams{
		Dev: k.dev, Guard: k.guard,
		Fit:     func() bool { return k.fit },
		GPUName: func() string { return "test" },
		TempC:   func() float64 { return k.temp },
		Tell:    func(_ string, s addonapi.TurnShaderState) { k.said = append(k.said, s) },
		Chosen:  func() (string, *turnPackView) { return "orbit", k.v },
		Now:     func() time.Time { return k.now },
	})
	k.r = newRenderer(image.NewRGBA(image.Rect(0, 0, 1280, 800)))
	turnShadersNow.Store(k.g)
	resetAddonTurnPhase()
	t.Cleanup(func() { turnShadersNow.Store(nil); resetAddonTurnPhase() })
	return k
}

func (k *shaderRig) check() {
	k.g.register(context.Background())
	for _, f := range k.g.tell {
		f()
	}
	k.g.tell = nil
}

// frame draws one frame of the turn's page and says whether the program is drawn, and whether the frames are.
func (k *shaderRig) frame(s scene) (program, frames bool) {
	s.now = k.now
	if s.eq == nil {
		s.eq = &eqView{phase: s.phase}
	}
	s.eq.style = shaderTestStyle
	fillCanvas(k.r.dst, color.RGBA{A: 255})
	k.g.begin(k.r.dst)
	k.r.turnPackIn(s, image.Rect(40, 100, 1240, 500), k.v, s.failed != "")
	program = k.g.present()
	k.dev.present()
	if program {
		k.g.shown(k.dev.TakeSurfaces())
	}
	return program, k.r.dst.RGBAAt(640, 300).R > 100
}

func (k *shaderRig) want(t *testing.T, what string, s scene, program bool) {
	t.Helper()
	if p, f := k.frame(s); p != program || f == program {
		t.Errorf("%s: program %v, frames %v; want program %v and the frames only without it", what, p, f, program)
	}
}

func TestAnAddonsProgramIsDrawnOnceChecked(t *testing.T) {
	k := newShaderRig(t)
	level := make([]float64, eqBands)
	level[31] = 0.8
	s := scene{phase: "listening", eq: &eqView{phase: "listening", level: level}}
	k.want(t, "before its check", s, false)
	k.now = k.now.Add(time.Minute)
	k.check()
	k.want(t, "checked", s, true)
	look := k.dev.looks[0][0]
	if want := image.Rect(448, 108, 832, 492); look.Rect != want {
		t.Errorf("drawn at %v, want %v", look.Rect, want)
	}
	if look.Params[0] != 0.5 || look.Params[1] != 2 || look.Bands[17] != 0.8 || look.Level <= 0 || look.Phase != 0 || look.Fade != 1 {
		t.Errorf("given %+v", look)
	}
	if len(look.Textures) != 1 || look.Textures[0].Slot != gpu.AddonTex0 || look.Textures[0].Gen != 7 {
		t.Errorf("given pictures %+v", look.Textures)
	}
	if k.guard.drew != 1 {
		t.Errorf("the guard was told of %d draws, want 1", k.guard.drew)
	}
	k.now = k.now.Add(100 * time.Millisecond)
	k.want(t, "thinking", scene{phase: "thinking"}, true)
	k.now = k.now.Add(time.Second)
	k.want(t, "thinking on", scene{phase: "thinking"}, true)
	if l := k.dev.looks[2][0]; l.Phase != 1 || l.Time != 1 || l.SinceBeat != 1 || l.SinceFlash != gpu.AddonAgeMax {
		t.Errorf("thinking: phase %d, time %v, beat %v, flash %v", l.Phase, l.Time, l.SinceBeat, l.SinceFlash)
	}
	if !turnShaderDrawn() {
		t.Error("the frame's pace is not told that a program is drawn")
	}
	// The turn is over: another page is drawn, with no program.
	k.g.begin(k.r.dst)
	if k.g.present() || turnShaderDrawn() || k.guard.unloads != 1 {
		t.Errorf("after the turn: drawn %v, let go %d times", turnShaderDrawn(), k.guard.unloads)
	}
}

func TestAnAddonsFramesAreDrawnWhereItsProgramMayNotRun(t *testing.T) {
	s := scene{phase: "replying"}
	ready := func(t *testing.T) *shaderRig {
		k := newShaderRig(t)
		k.check()
		k.now = k.now.Add(time.Minute)
		k.want(t, "to begin with", s, true)
		k.now = k.now.Add(100 * time.Millisecond)
		return k
	}
	t.Run("night", func(t *testing.T) {
		k := ready(t)
		mays := k.guard.mays
		if p, _ := k.frame(scene{phase: "replying", eq: &eqView{phase: "replying", night: true}}); p {
			t.Error("drawn at night")
		}
		if k.guard.mays != mays {
			t.Error("the guard was asked at night, which pauses every shader")
		}
	})
	t.Run("hot", func(t *testing.T) {
		k := ready(t)
		k.guard.may = shaderguard.Decision{Reason: shaderguard.Hot}
		k.want(t, "hot", s, false)
		k.check()
		if got := k.said[len(k.said)-1]; got != (addonapi.TurnShaderState{Name: "ring", State: addonapi.TurnShaderOff, Reason: addonapi.TurnShaderHeat}) {
			t.Errorf("the add-on was told %+v", got)
		}
		k.guard.may = shaderguard.Decision{Draw: true}
		k.want(t, "cool again", s, true)
	})
	t.Run("banned", func(t *testing.T) {
		k := ready(t)
		k.guard.may = shaderguard.Decision{Reason: shaderguard.Slow, Banned: true}
		k.want(t, "too slow", s, false)
		k.guard.may = shaderguard.Decision{Draw: true}
		k.want(t, "banned for good", s, false)
	})
	t.Run("covered", func(t *testing.T) {
		k := ready(t)
		k.want(t, "under the volume", scene{phase: "replying", showVolume: true}, false)
	})
	t.Run("elsewhere", func(t *testing.T) {
		k := ready(t)
		k.g.begin(image.NewRGBA(k.r.dst.Rect))
		if k.g.claim(k.r.dst, turnPlace{at: turnBandSquare(k.r.dst.Rect), fade: 1}, &eqView{phase: "replying", style: shaderTestStyle}, k.v, false, k.now) {
			t.Error("a picture not for the screen was given a program")
		}
	})
	t.Run("no GPU", func(t *testing.T) {
		k := ready(t)
		k.fit = false
		k.want(t, "the cores draw the panel", s, false)
		if k.g.can() {
			t.Error("a program put now is said to be drawn on the GPU")
		}
	})
	t.Run("no surfaces", func(t *testing.T) {
		k := ready(t)
		k.dev.gpuOK = false
		if p, _ := k.frame(s); p {
			t.Error("drawn by a screen that cannot")
		}
		k.dev.gpuOK = true
		k.want(t, "after the screen said no", s, false)
		k.now = k.now.Add(turnShaderOffFor)
		k.want(t, "a minute later", s, true)
	})
	t.Run("old helper", func(t *testing.T) {
		k := ready(t)
		k.dev.failNow = gpu.ErrNoSurfaces
		k.frame(s)
		k.dev.failNow = nil
		k.want(t, "after the helper said it has none", s, false)
	})
	t.Run("not sent", func(t *testing.T) {
		k := ready(t)
		k.dev.failNow = gpu.ErrSurfaceSet
		k.frame(s)
		k.dev.failNow = nil
		k.want(t, "after it could not be sent", s, false)
	})
	t.Run("lingering", func(t *testing.T) {
		k := ready(t)
		k.want(t, "done", scene{phase: "lingering"}, true)
		ev := &eqView{phase: "lingering", style: shaderTestStyle, quiet: true}
		k.now = k.now.Add(1500 * time.Millisecond)
		k.want(t, "still playing", scene{phase: "lingering", eq: ev}, true)
		for range 8 {
			k.now = k.now.Add(time.Second)
			k.frame(scene{phase: "lingering", eq: ev})
		}
		k.now = k.now.Add(time.Second)
		k.want(t, "played out", scene{phase: "lingering", eq: ev}, false)
	})
}

func TestAnAddonsProgramIsCheckedBetweenTurns(t *testing.T) {
	k := newShaderRig(t)
	k.frame(scene{phase: "listening"})
	k.check()
	if k.guard.regs != 0 {
		t.Error("checked during a turn")
	}
	k.now = k.now.Add(turnShaderRest)
	k.guard.register = shaderguard.Decision{Reason: shaderguard.Rate}
	k.check()
	k.check()
	if k.guard.regs != 1 {
		t.Errorf("asked %d times, want once until the wait is over", k.guard.regs)
	}
	k.guard.register = shaderguard.Decision{Reason: shaderguard.Refused, Banned: true}
	k.now = k.now.Add(animRegisterRetry)
	k.check()
	want := []addonapi.TurnShaderState{
		{Name: "ring", State: addonapi.TurnShaderChecking},
		{Name: "ring", State: addonapi.TurnShaderRefused, Reason: addonapi.TurnShaderCompile}}
	if len(k.said) != 2 || k.said[0] != want[0] || k.said[1] != want[1] {
		t.Errorf("the add-on was told %+v, want %+v", k.said, want)
	}
	// The add-on put its pack again (it was started anew): it is told again, and nothing is checked twice.
	k.g.changed("orbit")
	k.check()
	if len(k.said) != 3 || k.said[2] != want[1] || k.guard.regs != 2 {
		t.Errorf("told %+v after %d checks", k.said, k.guard.regs)
	}
	// Another source is another program.
	k.v.shaders["ring"] = turnShaderView{source: "vec4 shade(vec2 p) { return vec4(1.0); }"}
	k.guard.register = shaderguard.Decision{Draw: true}
	k.check()
	if k.guard.regs != 3 || len(k.g.regs) != 1 {
		t.Errorf("%d checks, %d programs kept", k.guard.regs, len(k.g.regs))
	}
	k.want(t, "the new one", scene{phase: "listening"}, true)
}
