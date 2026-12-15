//go:build !dot && !spot

package display

import (
	"context"
	"errors"
	"image"
	"log/slog"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addonhost"
	"github.com/HuskerMinion/techo5/echod/internal/feature/shaderguard"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/metrics"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/screen"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// An add-on's drawing program (turn3, pkg/addonapi/shader.go) on the turn's own page: where the guard lets it
// run (feature/shaderguard), the GPU draws it in the square the phase's frames would have, as a surface over
// the page (hardware/screen screen_surfaces.go), and the frames are not drawn under it. In every other case the
// frames are drawn, as on a device without this: before the check has passed, at night, when the device is hot,
// after two minutes on end, for a look laid over a page (the light and the captions there are drawn after the
// pictures, and a surface would cover them), with anything up over the turn's page, on the Spot and on GPUs
// behind Arm's kbase driver.
//
// The page is drawn at the look's pace, ten a second at least, which gives the program the voice; the helper
// draws it again by itself between two frames.

const (
	// turnShaderRest is how long after a turn's last frame a program is checked: the check uses the GPU.
	turnShaderRest = 3 * time.Second
	// turnShaderLook is how often the look chosen is asked whether it has a program not checked yet, and the
	// device's temperature is read.
	turnShaderLook = 5 * time.Second
	// turnShaderGap is the longest two frames of one turn are apart.
	turnShaderGap = 2 * time.Second
	// turnShaderOffFor is how long the frames are drawn after the screen could not draw a surface.
	turnShaderOffFor = time.Minute
)

// turnShaderSeams are what it reads of its surroundings; tests give their own.
type turnShaderSeams struct {
	Dev     animDevice
	Guard   animGuard
	Fit     func() bool    // whether the GPU draws the panel, and may be given an add-on's program
	GPUName func() string  // the GPU's name; it may ask the helper
	TempC   func() float64 // the CPU's temperature, 0 for not known
	Tell    func(id string, s addonapi.TurnShaderState)
	Chosen  func() (string, *turnPackView) // the add-on whose look is chosen, and its pack
	Now     func() time.Time
}

// turnShaderKey is one shader of one add-on, by its source.
type turnShaderKey struct{ addon, source string }

// turnShaderReg is where a shader stands with the guard.
type turnShaderReg struct {
	key   shaderguard.Key
	ok    bool
	dead  bool // banned, or refused by this side: the frames
	retry time.Time
	no    time.Time                // when the guard last did not let it draw
	state addonapi.TurnShaderState // what it is for the add-on, its name left out
}

type turnShaderTold struct{ addon, name string }

// turnShaders draws the programs of a Display.
type turnShaders struct {
	seams turnShaderSeams
	poke  chan struct{}
	temp  atomic.Uint64 // the last temperature, as math.Float64bits

	mu   sync.Mutex
	regs map[turnShaderKey]*turnShaderReg
	told map[turnShaderTold]addonapi.TurnShaderState
	tell []func()
	off  time.Time // until then the screen cannot draw surfaces

	dst     *image.RGBA    // the frame being drawn, whose page may have a program
	pending *gpu.AddonLook // for its Present
	by      *turnShaderReg // whose that is
	active  *turnShaderReg // whose program the helper draws
	drawn   bool           // the last frame had one
	frames  int            // how many frames on end had it, and the longest draw the helper said of them
	slowest time.Duration

	phase       string
	since       time.Time
	last        time.Time
	beat, flash time.Time
}

func newTurnShaders(s turnShaderSeams) *turnShaders {
	if s.Now == nil {
		s.Now = time.Now
	}
	return &turnShaders{seams: s, poke: make(chan struct{}, 1), regs: map[turnShaderKey]*turnShaderReg{}, told: map[turnShaderTold]addonapi.TurnShaderState{}}
}

// turnShadersNow is the display's, nil before it runs and where there is none.
var turnShadersNow atomic.Pointer[turnShaders]

func init() {
	turnShaderChanged = func(id string) {
		if g := turnShadersNow.Load(); g != nil {
			g.changed(id)
		}
	}
	turnShaderDrawn = func() bool {
		g := turnShadersNow.Load()
		if g == nil {
			return false
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.drawn
	}
}

// TurnShaderPut answers what this device would draw a program with (serve.TurnShaders).
func (k addonTurnSink) TurnShaderPut(_, _ string, _ addonapi.Cost) string {
	if g := turnShadersNow.Load(); g != nil && g.can() {
		return addonapi.TurnDrawsGPU
	}
	return addonapi.TurnDrawsFrames
}

// can is whether this device's GPU draws an add-on's program at all, as far as is known.
func (g *turnShaders) can() bool {
	g.mu.Lock()
	off := g.offLocked(g.seams.Now())
	g.mu.Unlock()
	return !off && g.seams.Fit()
}

func (g *turnShaders) offLocked(now time.Time) bool { return now.Before(g.off) }

// turnShaderBlocked is whether something is drawn over the turn's page, which a surface would cover.
func turnShaderBlocked(s scene) bool {
	return turnLightBlocked(s) || s.redClockFace() || s.showVolume || s.showNotification || s.showReminder ||
		s.showAnnouncement || s.popup != nil || s.updateActive || s.showCast || s.showDash || s.showVideo
}

// turnPackIn draws the pictures of the look v in band on the turn's page: its program where that may run, or its
// frames.
func (r *renderer) turnPackIn(s scene, band image.Rectangle, v *turnPackView, failed bool) {
	mid := packSquare(band)
	if !packCentered(v) {
		mid = turnBandSquare(band)
	}
	r.packMidAt, r.packMidGen = mid, v.gen
	at := r.turnPlaceIn(s, v, mid)
	if g := turnShadersNow.Load(); g != nil && !turnShaderBlocked(s) && g.claim(r.dst, at, s.eq, v, failed, s.now) {
		return
	}
	if at.at != at.mid || at.weight() < 1 {
		drawTurnPackFaded(r.dst, at.at, v, s.eq.phase, failed, s.eq, s.now, at.weight())
		return
	}
	drawTurnPack(r.dst, band, v, s.eq.phase, failed, s.eq, s.now)
}

// turnBandSquare is the square in the middle of band that a program has, in the steps the frames are scaled in.
func turnBandSquare(band image.Rectangle) image.Rectangle {
	side := min(band.Dx(), band.Dy(), gpu.AddonSideMax)
	side = max(side-side%turnSideStep, 0)
	at := image.Pt(band.Min.X+(band.Dx()-side)/2, band.Min.Y+(band.Dy()-side)/2)
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}
}

// begin starts a frame drawn into dst: what is drawn elsewhere meanwhile (a preview) has no program.
func (g *turnShaders) begin(dst *image.RGBA) {
	g.mu.Lock()
	g.dst, g.pending, g.by = dst, nil, nil
	g.mu.Unlock()
}

// claim has the GPU draw the phase's program at its place with the frame being drawn into dst, and says whether it
// will: where not, the frames are to be drawn. It never waits for the helper or for a check.
func (g *turnShaders) claim(dst *image.RGBA, place turnPlace, ev *eqView, v *turnPackView, failed bool, now time.Time) bool {
	id, ok := addonStyleID(ev.style)
	if !ok {
		return false
	}
	phase := turnPackPhase(ev.phase, failed)
	ref := v.pack.Phase(phase).Shader
	if ref != nil {
		// The frames' clock goes on with the phase, which says when the look has played out (turnPackSettled).
		turnPackTimed(v, phase, ev.night, now)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if dst == nil || dst != g.dst {
		return false
	}
	g.phaseLocked(phase, now)
	if ref == nil || g.offLocked(now) {
		return false
	}
	sh, ok := v.shaders[ref.Name]
	if !ok {
		return false
	}
	reg := g.regs[turnShaderKey{id, sh.source}]
	if reg == nil || !reg.ok || reg.dead || !g.seams.Fit() {
		return false
	}
	if ev.night {
		g.sayLocked(id, ref.Name, addonapi.TurnShaderState{State: addonapi.TurnShaderOff, Reason: addonapi.TurnShaderNight})
		return false
	}
	if (phase == addonapi.TurnDone || phase == addonapi.TurnFailed) && now.Sub(g.since) >= turnPackLoopFor && place.dock == 0 {
		return false // it holds still from here (turnPackSettled): a still is the frames'
	}
	if place.at.Empty() {
		return false
	}
	d := g.seams.Guard.May(reg.key, shaderguard.Input{TempC: math.Float64frombits(g.temp.Load())})
	if !d.Draw {
		st := turnShaderStateOf(d)
		reg.no = now
		if d.Banned {
			reg.dead, reg.state = true, st
		}
		g.sayLocked(id, ref.Name, st)
		return false
	}
	look := &gpu.AddonLook{
		Program:    gpu.FxProgram{Slot: turnShaderSlot(v, ref.Name), Kind: gpu.FxAddon, Src: sh.source},
		Rect:       place.at,
		Time:       math.Mod(now.Sub(g.since).Seconds(), gpu.AddonAgeMax),
		SinceBeat:  turnShaderAge(g.beat, now),
		SinceFlash: turnShaderAge(g.flash, now),
		Level:      turnEnergy(ev),
		Fade:       place.weight(),
		Phase:      slices.Index(turnShaderPhases, phase),
		Bands:      turnShaderBands(ev.level),
		Every:      gpu.AddonEveryMin,
		For:        gpu.AddonForMax,
	}
	copy(look.Params[:], ref.Params)
	if sh.docks {
		look.Params[len(look.Params)-2], look.Params[len(look.Params)-1] = place.dock, place.fade
	}
	for i, t := range sh.textures {
		look.Textures = append(look.Textures, gpu.FxTexture{Slot: gpu.AddonTex0 + i, W: t.img.Rect.Dx(), H: t.img.Rect.Dy(), Smooth: true, Pix: t.img.Pix, Gen: t.gen})
	}
	g.sayLocked(id, ref.Name, addonapi.TurnShaderState{State: addonapi.TurnShaderReady})
	g.pending, g.by = look, reg
	return true
}

// ready is whether every phase of the look v of add-on id is drawn by a program that may run: one that was let
// not draw is left out of it for a while, so that a look does not come and go with each try.
func (g *turnShaders) ready(id string, v *turnPackView, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.offLocked(now) || !g.seams.Fit() {
		return false
	}
	for _, phase := range turnShaderPhases {
		ref := v.pack.Phase(phase).Shader
		if ref == nil {
			return false
		}
		reg := g.regs[turnShaderKey{id, v.shaders[ref.Name].source}]
		if reg == nil || !reg.ok || reg.dead || !reg.no.IsZero() && now.Sub(reg.no) < turnShaderOffFor {
			return false
		}
	}
	return true
}

// turnShaderPhases are the phases in the order of a program's phase number.
var turnShaderPhases = []string{addonapi.TurnListening, addonapi.TurnThinking, addonapi.TurnReplying, addonapi.TurnDone, addonapi.TurnFailed}

// phaseLocked follows the turn: when its phase began, its beat (heard enough, and thinking) and its flash (the
// answer said).
func (g *turnShaders) phaseLocked(phase string, now time.Time) {
	if gap := now.Sub(g.last); gap > turnShaderGap || gap < 0 {
		g.phase, g.beat, g.flash = "", time.Time{}, time.Time{}
	}
	g.last = now
	if phase == g.phase {
		return
	}
	switch {
	case g.phase == addonapi.TurnListening && phase == addonapi.TurnThinking:
		g.beat = now
	case g.phase == addonapi.TurnReplying && phase == addonapi.TurnDone:
		g.flash = now
	}
	g.phase, g.since = phase, now
}

func turnShaderAge(at, now time.Time) float64 {
	if at.IsZero() {
		return gpu.AddonAgeMax
	}
	return min(max(now.Sub(at).Seconds(), 0), gpu.AddonAgeMax)
}

// turnShaderBands is the voice's bands as a program has them: fewer, each the loudest of those it stands for.
func turnShaderBands(level []float64) (out [gpu.AddonBands]float64) {
	for i := range level {
		j := i * len(out) / len(level)
		out[j] = max(out[j], min(level[i], 1))
	}
	return out
}

// turnShaderSlot is the slot of the helper's a look's program goes in: one each, so that a new phase does not
// have it compiled again. The page animations' slots are among them, and never drawn on a turn's page.
func turnShaderSlot(v *turnPackView, name string) int {
	return gpu.AddonSlot0 + max(slices.Index(v.pack.ShaderNames(), name), 0)%gpu.AddonSlots
}

// turnShaderStateOf is the guard's no as the add-on is told it.
func turnShaderStateOf(d shaderguard.Decision) addonapi.TurnShaderState {
	s := addonapi.TurnShaderState{State: addonapi.TurnShaderOff}
	if d.Banned {
		s.State = addonapi.TurnShaderRefused
	}
	switch d.Reason {
	case shaderguard.Refused:
		s.Reason = addonapi.TurnShaderCompile
	case shaderguard.Slow, shaderguard.Hard, shaderguard.TimedOut, shaderguard.Hung, shaderguard.Limit:
		s.Reason = addonapi.TurnShaderSlow
	case shaderguard.Night:
		s.Reason = addonapi.TurnShaderNight
	case shaderguard.Hot:
		s.Reason = addonapi.TurnShaderHeat
	case shaderguard.Crashed, shaderguard.HelperDied, shaderguard.Unfinished, shaderguard.Stopped:
		s.Reason = addonapi.TurnShaderProbe
	default:
		s.Reason = addonapi.TurnShaderDevice
	}
	return s
}

// sayLocked has the add-on told what became of its program, when that changed (run sends it).
func (g *turnShaders) sayLocked(id, name string, s addonapi.TurnShaderState) {
	k := turnShaderTold{id, name}
	s.Name = name
	if g.told[k] == s {
		return
	}
	g.told[k] = s
	g.tell = append(g.tell, func() { g.seams.Tell(id, s) })
	g.wake()
}

// hasShader is whether one of the pack's programs is source.
func (v *turnPackView) hasShader(source string) bool {
	for _, sh := range v.shaders {
		if sh.source == source {
			return true
		}
	}
	return false
}

func (g *turnShaders) wake() {
	select {
	case g.poke <- struct{}{}:
	default:
	}
}

// changed is an add-on's pack set or gone: its programs are looked at again, and it is told of them again, as
// it may be the add-on started anew.
func (g *turnShaders) changed(id string) {
	g.mu.Lock()
	for k := range g.told {
		if k.addon == id {
			delete(g.told, k)
		}
	}
	g.mu.Unlock()
	g.wake()
}

// present is the frame's side right before its Present: it gives the screen the program's surface, and says
// whether the frame has one. A frame without one lets the guard know that the last is no longer drawn.
func (g *turnShaders) present() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	look, by := g.pending, g.by
	g.dst, g.pending = nil, nil
	if look != nil && !g.seams.Dev.SetSurfaces([]*gpu.AddonLook{look}) {
		// The screen draws none (the cores draw the panel, or the helper refused): this one frame has an empty
		// place, the next has the frames.
		slog.Info("display: the screen cannot draw an add-on's program; its frames are drawn")
		g.off, look = g.seams.Now().Add(turnShaderOffFor), nil
	}
	if look == nil {
		by = nil
	}
	if g.active != nil && g.active != by {
		g.seams.Guard.Unload(g.active.key)
		slog.Info("display: an add-on's program was drawn", "add-on", g.active.key.Addon, "frames", g.frames, "slowest", g.slowest)
		g.frames, g.slowest = 0, 0
	}
	g.active, g.by, g.drawn = by, nil, by != nil
	return g.drawn
}

// shown is the frame's side right after a Present that had a program: what it came to.
func (g *turnShaders) shown(rep screen.SurfaceReport) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reg := g.active
	if reg == nil || (!rep.Used && rep.Err == nil) {
		return
	}
	switch {
	case errors.Is(rep.Err, gpu.ErrNoSurfaces):
		g.off = g.seams.Now().Add(turnShaderOffFor)
	case errors.Is(rep.Err, gpu.ErrSurfaceSet):
		// Refused on this side, so a fault of this side's: nothing was sent, and nothing would change.
		slog.Warn("display: an add-on's program was not sent; its frames are drawn", "add-on", reg.key.Addon, "err", rep.Err)
		reg.dead = true
	case rep.Err != nil:
		g.seams.Guard.Drew(reg.key, gpu.AddonDrawn{}, rep.Err)
	case len(rep.Results) > 0:
		g.frames, g.slowest = g.frames+1, max(g.slowest, rep.Results[0].Drawn.Last)
		g.seams.Guard.Drew(reg.key, rep.Results[0].Drawn, rep.Results[0].Err)
	}
}

// register has the guard check the programs of the look chosen that it has not yet, one at a time, when no turn
// is on. It is never called on the path of a frame: a check takes seconds.
func (g *turnShaders) register(ctx context.Context) {
	id, v := g.seams.Chosen()
	if v == nil {
		return
	}
	g.mu.Lock()
	for k, reg := range g.regs { // sources no longer in the pack; the guard remembers what it knows of them
		if reg != g.active && reg != g.by && (k.addon != id || !v.hasShader(k.source)) {
			delete(g.regs, k)
		}
	}
	g.mu.Unlock()
	for _, name := range v.pack.ShaderNames() {
		sh, ok := v.shaders[name]
		if !ok {
			continue
		}
		fit, gpuName := g.seams.Fit(), ""
		if fit {
			gpuName = g.seams.GPUName()
		}
		now := g.seams.Now()
		k := turnShaderKey{id, sh.source}
		g.mu.Lock()
		if !fit || g.offLocked(now) {
			g.sayLocked(id, name, addonapi.TurnShaderState{State: addonapi.TurnShaderRefused, Reason: addonapi.TurnShaderDevice})
			g.mu.Unlock()
			continue
		}
		reg := g.regs[k]
		if reg == nil {
			reg = &turnShaderReg{key: g.seams.Guard.KeyFor(id, sh.source, gpuName), state: addonapi.TurnShaderState{State: addonapi.TurnShaderChecking}}
			g.regs[k] = reg
		}
		if _, said := g.told[turnShaderTold{id, name}]; !said {
			g.sayLocked(id, name, reg.state)
		}
		wait := reg.ok || reg.dead || now.Before(reg.retry) || now.Sub(g.last) < turnShaderRest
		g.mu.Unlock()
		if wait {
			continue
		}
		d := g.seams.Guard.Register(ctx, reg.key, sh.source)
		if ctx.Err() != nil {
			return
		}
		g.mu.Lock()
		switch {
		case d.Draw:
			reg.ok, reg.state = true, addonapi.TurnShaderState{State: addonapi.TurnShaderReady}
			slog.Info("display: an add-on's program passed its check", "add-on", id, "shader", name, "check", d.Detail)
		case d.Banned:
			reg.dead, reg.state = true, turnShaderStateOf(d)
			slog.Warn("display: an add-on's program did not pass its check; its frames are drawn", "add-on", id, "shader", name, "reason", string(d.Reason), "check", d.Detail)
		default:
			// Not said yet (busy, asked too soon, no helper): asked again later.
			reg.retry = latestTime(d.Retry, now.Add(animRegisterRetry))
			slog.Info("display: an add-on's program is not checked yet", "add-on", id, "shader", name, "reason", string(d.Reason), "check", d.Detail)
		}
		g.sayLocked(id, name, reg.state)
		g.mu.Unlock()
	}
}

// run checks programs, reads the temperature and tells the add-ons, until ctx is done.
func (g *turnShaders) run(ctx context.Context) {
	tick := time.NewTicker(turnShaderLook)
	defer tick.Stop()
	for {
		g.temp.Store(math.Float64bits(g.seams.TempC()))
		g.register(ctx)
		g.mu.Lock()
		tell := g.tell
		g.tell = nil
		g.mu.Unlock()
		for _, f := range tell {
			f()
		}
		select {
		case <-ctx.Done():
			return
		case <-g.poke:
		case <-tick.C:
		}
	}
}

// turnShadersStart makes the display's and runs it until ctx is done; guard is the daemon's one guard.
func (d *Display) turnShadersStart(ctx context.Context, guard *shaderguard.Guard) {
	board := metrics.Reader{}
	g := newTurnShaders(turnShaderSeams{
		Dev: d.dev, Guard: guard,
		Fit:     func() bool { return screen.DrawnByGPU() && !gpu.Kbase() },
		GPUName: gpu.Name,
		TempC: func() float64 {
			if t := metrics.CPUTemperature(board.Temperatures()); t.Known {
				return t.Value
			}
			return 0
		},
		Tell: func(id string, s addonapi.TurnShaderState) { addonhost.Get().TurnShaderState(id, s) },
		Chosen: func() (string, *turnPackView) {
			style := turnStyleValue()
			id, _ := addonStyleID(style)
			return id, addonTurnPack(style)
		},
	})
	turnShadersNow.Store(g)
	go func() {
		defer turnShadersNow.CompareAndSwap(g, nil)
		g.run(ctx)
	}()
}

// turnShaderPresent is the frame's side right before its Present (turnShaders.present).
func turnShaderPresent() bool {
	g := turnShadersNow.Load()
	return g != nil && g.present()
}

// turnShaderBegin starts a frame (turnShaders.begin).
func turnShaderBegin(dst *image.RGBA) {
	if g := turnShadersNow.Load(); g != nil {
		g.begin(dst)
	}
}
