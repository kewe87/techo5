//go:build !dot && !spot

package display

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/shaderguard"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/screen"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// The animations of the new pages: small shaders the GPU draws over a place of a page, over the page's own still.
// The page keeps drawing its still; an animation that fails (no GPU helper, an old one, the guard says no, the
// check fails, the helper goes) leaves the still whole, and the reason is logged once. The skin pack's pages part
// says which runs where: one of the device's (pageanim/*.glsl), or a program of the add-on's own that gave the
// skin, held to the same check.
//
// What the shaders are given is time, colors, a number for the state and a start value (page_anim_look.go).
// How it runs: the page's frame (about once a second) carries the first request, the canvas copied as for any
// frame; the requests after it come from renew, which sends only the request (the helper draws each surface by
// itself every 33 ms for 300 ms after it), so the page is not drawn again for them and the canvas not sent.

const (
	// animPlaces is how many places of a page run at once.
	animPlaces = 2
	// animIdleStop is how long without operation or speech until the animations stop softly.
	animIdleStop = 2 * time.Minute
	// animRequestsMax is how many requests the helper is sent for animations in any second.
	animRequestsMax = 5
	// animRenewEvery is the pace of the requests between frames (animRequestsMax a second would be 200 ms).
	animRenewEvery = 250 * time.Millisecond
	// animFade is how long an animation takes to come in and to go out softly.
	animFade = 400 * time.Millisecond
	// animPlanTTL is how long a frame's plan is renewed without a frame confirming it: frames come at least once
	// a second on a page that stands; one that does not is gone, and so the animation.
	animPlanTTL = 2500 * time.Millisecond
	// animRunMax is how long one run goes on before it stops softly and rests animRunGap: the guard allows
	// MaxStreak of asks without a gap, and this keeps well under it.
	animRunMax = shaderguard.MaxStreak - 5*time.Second
	animRunGap = shaderguard.StreakGap + 500*time.Millisecond
	// animRegisterRetry is how long Register waits before it is asked again where it could not say.
	animRegisterRetry = 20 * time.Second
)

// animSel is one place that runs: its name, the animation, where it is on the canvas, and the state it is given.
type animSel struct {
	Slot  string
	Anim  pageAnim
	At    image.Rectangle
	State int
}

// animIn is what a frame gives the animator.
type animIn struct {
	Now     time.Time
	Skin    string
	Anims   map[string]pageAnim // place -> animation, from the pack
	Slots   []pageSlot          // the places of the frame just drawn
	Ring    image.Rectangle     // the ring's field, which nothing goes over
	W, H    int                 // the canvas
	Blocked bool                // something is up that no animation goes over (animBlocked)
	Night   bool
	Idle    time.Duration // since the last touch or speech
	Ink     pageInk
	State   func(slot string, anim pageAnim) int // skyNoState for a place with nothing to show
}

// animRank orders the places: the main one of a page first, then the days from the top.
func animRank(slot string) int {
	switch {
	case strings.HasSuffix(slot, ".now"), strings.HasSuffix(slot, ".home"), strings.HasSuffix(slot, ".next"):
		return 0
	}
	if i := strings.LastIndexByte(slot, '.'); i >= 0 {
		if n, err := strconv.Atoi(slot[i+1:]); err == nil {
			return n
		}
	}
	return 1000
}

// animSelect is the places that run in a frame: of those the pack gives an animation and that have a state, in the
// fixed order, the first animPlaces whose areas are whole on the canvas, small enough, clear of one another and
// of the ring's field.
func animSelect(in animIn) []animSel {
	var all []animSel
	for _, s := range in.Slots {
		name, ok := in.Anims[s.Name]
		if !ok {
			continue
		}
		st := 0
		if in.State != nil {
			st = in.State(s.Name, name)
		}
		if st == skyNoState {
			continue
		}
		all = append(all, animSel{Slot: s.Name, Anim: name, At: s.At, State: st})
	}
	slices.SortStableFunc(all, func(a, b animSel) int { return animRank(a.Slot) - animRank(b.Slot) })
	canvas := image.Rect(0, 0, in.W, in.H)
	var out []animSel
	for _, c := range all {
		if len(out) >= animPlaces {
			break
		}
		if c.At.Empty() || !c.At.In(canvas) || c.At.Dx() > 600 || c.At.Dy() > 600 || c.At.Overlaps(in.Ring) {
			continue
		}
		clear := true
		for _, o := range out {
			clear = clear && !o.At.Overlaps(c.At)
		}
		if clear {
			out = append(out, c)
		}
	}
	return out
}

// animBlocked is whether something is up that no animation goes over: what no ring goes over (restBlocked), the
// cards, the volume, the popup, a turn of the voice, an update, the cast and the video, and a frame that is the
// compositor's (the ring grows or shrinks: dock states other than standing; the small ring turns).
func animBlocked(s scene, on, night bool) bool {
	switch s.dock.out.State {
	case "", dockNone, dockStanding:
	default:
		return true
	}
	return !on || night || s.spin.on || restBlocked(s) || s.phase != "idle" || s.showVolume || s.showNotification || s.showReminder ||
		s.showAnnouncement || s.popup != nil || s.updateActive || s.showCast || s.showDash
}

// animStateOf is the state a place is given, from what the scene shows (nothing but a number leaves here).
func animStateOf(s scene, slot string, anim pageAnim) int {
	if anim.Name != "sky" && !anim.program().own() {
		return 0
	}
	cond := ""
	switch {
	case slot == "weather.now":
		cond = weatherNow(s.weather, s.forecast, s.now)
	case strings.HasPrefix(slot, "weather.day."):
		n, err := strconv.Atoi(strings.TrimPrefix(slot, "weather.day."))
		if err != nil || n < 0 || n >= len(s.forecast) {
			return skyNoState
		}
		cond = s.forecast[n].Condition
	default:
		return 0
	}
	if skyNow(cond) == fxNone {
		return skyNoState // the setting keeps the sky still, or there is nothing to show of it (a clear night)
	}
	return skyStateOf(cond)
}

// animDevice is the screen's side of it (hardware/screen screen_surfaces.go).
type animDevice interface {
	SetSurfaces([]*gpu.AddonLook) bool
	TakeSurfaces() screen.SurfaceReport
	RenewSurfaces([]*gpu.AddonLook) screen.SurfaceReport
}

// animGuard is the shader guard's side of it (feature/shaderguard).
type animGuard interface {
	KeyFor(addon, src, gpuName string) shaderguard.Key
	Register(ctx context.Context, k shaderguard.Key, src string) shaderguard.Decision
	May(k shaderguard.Key, in shaderguard.Input) shaderguard.Decision
	Drew(k shaderguard.Key, drawn gpu.AddonDrawn, err error)
	Unload(k shaderguard.Key)
}

// animatorSeams are what the animator reads of its surroundings; tests give their own.
type animatorSeams struct {
	Dev     animDevice
	Guard   animGuard
	GPUName func() (string, bool) // the GPU's name, false while the GPU does not draw the panel
	Now     func() time.Time
}

type animState int

const (
	animOff     animState = iota // nothing runs
	animRunning                  // asking, fading in and on
	animStopped                  // fading out
)

// animator runs the animations of a Display.
type animator struct {
	seams animatorSeams

	mu     sync.Mutex
	skin   string
	anims  map[string]pageAnim
	poke   chan struct{}
	logged map[string]bool
	born   time.Time // when the animator began: the idle time counts from no later than that

	reg map[animProgram]*animReg // for the skin in force

	state    animState
	runStart time.Time
	stopAt   time.Time
	capped   bool // the stop is the run's cap: rest, then go on
	pauseTo  time.Time
	seed     float64
	since    map[string]time.Time // a place's first frame in the run, for its fade in

	plan   []animSel
	ink    pageInk
	night  bool
	planAt time.Time
	sent   []animSel
	asked  time.Time
	reqs   []time.Time
	failed bool // the surfaces were refused for this skin: stills
}

// animReg is where an animation stands with the guard.
type animReg struct {
	slot int // the helper's slot for the program
	key  shaderguard.Key
	ok   bool
	dead bool // banned or failed for good: the still
}

func newAnimator(s animatorSeams) *animator {
	if s.Now == nil {
		s.Now = time.Now
	}
	return &animator{seams: s, poke: make(chan struct{}, 1), logged: map[string]bool{}, reg: map[animProgram]*animReg{}, since: map[string]time.Time{}}
}

// once logs msg for a reason the first time only.
func (a *animator) once(reason, msg string, args ...any) {
	if a.logged[reason] {
		return
	}
	a.logged[reason] = true
	slog.Info("display: animations: "+msg, args...)
}

// Frame is the frame's part: given the page just drawn, the surfaces to carry with its Present (nil for none).
// It never waits for the helper or the guard's check (Register is run's).
func (a *animator) Frame(in animIn) []*gpu.AddonLook {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.skinLocked(in.Skin, in.Anims)
	now := in.Now
	if len(a.anims) == 0 || a.failed || in.Blocked {
		a.endLocked()
		return nil
	}
	sel := a.usable(animSelect(in))
	if len(sel) == 0 {
		a.endLocked()
		return nil
	}
	if now.Before(a.pauseTo) {
		return nil
	}
	if a.state == animOff {
		if in.Idle >= animIdleStop {
			return nil // it stopped for no operation, and comes back with one
		}
		a.state, a.runStart, a.capped = animRunning, now, false
		a.seed = float64(now.Unix() % 997)
		a.since = map[string]time.Time{}
	}
	if a.state == animRunning && (in.Idle >= animIdleStop || now.Sub(a.runStart) >= animRunMax) {
		a.state, a.stopAt, a.capped = animStopped, now, in.Idle < animIdleStop
	}
	if a.state == animStopped && now.Sub(a.stopAt) >= animFade {
		a.endLocked()
		if a.capped {
			a.pauseTo = now.Add(animRunGap)
		}
		return nil
	}
	a.plan, a.ink, a.night, a.planAt = sel, in.Ink, in.Night, now
	return a.requestLocked(now)
}

// usable keeps the selected places whose animation is registered and not dead.
func (a *animator) usable(sel []animSel) []animSel {
	var out []animSel
	for _, s := range sel {
		if r := a.reg[s.Anim.program()]; r != nil && r.ok && !r.dead {
			out = append(out, s)
		}
	}
	return out
}

// fadeLocked is how much of a place shows at now: in over animFade from its first frame, out over animFade from
// the stop.
func (a *animator) fadeLocked(slot string, now time.Time) float64 {
	st, ok := a.since[slot]
	if !ok {
		st = now
		a.since[slot] = now
	}
	f := float64(now.Sub(st)) / float64(animFade)
	if a.state == animStopped {
		f = min(f, 1-float64(now.Sub(a.stopAt))/float64(animFade))
	}
	return max(0, min(f, 1))
}

// requestLocked is the looks of the plan at now, as far as the guard lets them be drawn, and notes the request.
func (a *animator) requestLocked(now time.Time) []*gpu.AddonLook {
	var looks []*gpu.AddonLook
	var sent []animSel
	for _, s := range a.plan {
		r := a.reg[s.Anim.program()]
		if r == nil || !r.ok || r.dead {
			continue
		}
		d := a.seams.Guard.May(r.key, shaderguard.Input{Night: a.night})
		if !d.Draw {
			a.once("guard-"+string(d.Reason), "the guard keeps an animation on the still", "animation", s.Anim.Name, "reason", string(d.Reason), "banned", d.Banned)
			if d.Banned {
				r.dead = true
			}
			continue
		}
		looks = append(looks, animLook(r.slot, s.Anim, s.State, a.seed+float64(len(sent)), s.At, a.ink, a.night, now.Sub(a.runStart), a.fadeLocked(s.Slot, now)))
		sent = append(sent, s)
	}
	a.sent = sent
	if len(looks) > 0 {
		a.noteLocked(now)
	}
	return looks
}

// noteLocked notes a request made at now.
func (a *animator) noteLocked(now time.Time) {
	a.asked = now
	a.reqs = append(slices.DeleteFunc(a.reqs, func(t time.Time) bool { return now.Sub(t) >= time.Second }), now)
}

// roomLocked is whether another request fits in the second before now.
func (a *animator) roomLocked(now time.Time) bool {
	n := 0
	for _, t := range a.reqs {
		if now.Sub(t) < time.Second {
			n++
		}
	}
	return n < animRequestsMax
}

// endLocked stops the run (what is on the panel goes with the next frame, which has no surfaces) and lets the
// guard know it is not asked for any more.
func (a *animator) endLocked() {
	if a.state != animOff {
		for _, r := range a.reg {
			if r.ok {
				a.seams.Guard.Unload(r.key)
			}
		}
	}
	a.state, a.plan, a.sent = animOff, nil, nil
}

// skinLocked takes the skin in force: another one lets the old go and registers the new.
func (a *animator) skinLocked(skin string, anims map[string]pageAnim) {
	if skin == a.skin && maps.Equal(anims, a.anims) {
		return
	}
	a.endLocked()
	a.skin, a.anims, a.failed, a.pauseTo = skin, anims, false, time.Time{}
	a.reg = map[animProgram]*animReg{}
	for _, an := range anims {
		a.reg[an.program()] = &animReg{}
	}
	for i, p := range animPrograms(a.reg) {
		a.reg[p].slot = gpu.AddonSlot0 + i%gpu.AddonSlots
	}
	select {
	case a.poke <- struct{}{}:
	default:
	}
}

// animPrograms is the programs of reg in a fixed order.
func animPrograms(reg map[animProgram]*animReg) []animProgram {
	return slices.SortedFunc(maps.Keys(reg), func(a, b animProgram) int {
		return cmp.Or(strings.Compare(a.Addon, b.Addon), strings.Compare(a.Name, b.Name), strings.Compare(a.Source, b.Source))
	})
}

// Shown is what the frame's Present did with the surfaces it carried.
func (a *animator) Shown(rep screen.SurfaceReport) {
	if !rep.Used && rep.Err == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reportLocked(rep)
}

// reportLocked takes what the helper said of the last request: the guard gets the real answers, and a failure of
// the surfaces themselves leaves the stills.
func (a *animator) reportLocked(rep screen.SurfaceReport) {
	if errors.Is(rep.Err, screen.ErrNoRenewal) {
		return
	}
	if rep.Err != nil {
		reason := "refused"
		switch {
		case errors.Is(rep.Err, gpu.ErrNoSurfaces):
			reason = "helper-old"
		case errors.Is(rep.Err, gpu.ErrSurfaceSet):
			reason = "set"
		}
		a.once("surfaces-"+reason, "the surfaces were not shown; the stills stay", "reason", reason, "err", rep.Err)
		a.failed = true
		a.endLocked()
		return
	}
	for i, r := range rep.Results {
		if i < len(a.sent) {
			if reg := a.reg[a.sent[i].Anim.program()]; reg != nil {
				a.seams.Guard.Drew(reg.key, r.Drawn, r.Err)
			}
		}
	}
}

// renew is one tick of the requests between frames; it reports whether it sent one.
func (a *animator) renew() bool {
	now := a.seams.Now()
	a.mu.Lock()
	if a.state == animOff || a.plan == nil {
		a.mu.Unlock()
		return false
	}
	if now.Sub(a.planAt) > animPlanTTL {
		a.endLocked() // no frame confirmed it: the page is not standing
		a.mu.Unlock()
		return false
	}
	if now.Sub(a.asked) < animRenewEvery || !a.roomLocked(now) {
		a.mu.Unlock()
		return false
	}
	last := false
	if a.state == animStopped && now.Sub(a.stopAt) >= animFade {
		last = true // fully faded: one more request says so, and it ends
	}
	looks := a.requestLocked(now)
	if last {
		a.endLocked()
	}
	a.mu.Unlock()
	if len(looks) == 0 {
		return false
	}
	rep := a.seams.Dev.RenewSurfaces(looks)
	a.mu.Lock()
	if !last {
		a.reportLocked(rep)
	}
	a.mu.Unlock()
	return true
}

// register has the guard check the animations of the skin that are not yet, one at a time, until each is
// answered. It is the only place that calls Register, and it is never on the path of a frame.
func (a *animator) register(ctx context.Context) {
	a.mu.Lock()
	var todo []animProgram
	for _, p := range animPrograms(a.reg) {
		if r := a.reg[p]; !r.ok && !r.dead {
			todo = append(todo, p)
		}
	}
	skin := a.skin
	a.mu.Unlock()
	for _, p := range todo {
		name, ok := a.seams.GPUName()
		if !ok {
			a.mu.Lock()
			a.once("no-gpu", "the GPU does not draw the panel; the stills stay")
			a.mu.Unlock()
			return
		}
		owner, src := "techo5.anim."+p.Name, pageAnimSource(p.Name)
		if p.own() {
			owner, src = p.Addon, p.Source
		}
		k := a.seams.Guard.KeyFor(owner, src, name)
		d := a.seams.Guard.Register(ctx, k, src)
		a.mu.Lock()
		if a.skin != skin || a.reg[p] == nil {
			a.mu.Unlock()
			return // the skin changed meanwhile: the next round is its
		}
		r := a.reg[p]
		switch {
		case d.Draw:
			r.key, r.ok = k, true
		case d.Banned || d.Reason == shaderguard.HelperOld:
			r.dead = true
			a.once("register-"+string(d.Reason), "an animation did not pass the check; the still stays", "animation", p.Name, "reason", string(d.Reason), "check", d.Detail)
		default:
			// Not said yet (busy, rate, no helper): asked again later, the still meanwhile. The check's own words
			// are said once with the reason: a reason alone ("unavailable") does not say what is missing.
			a.once("register-wait-"+string(d.Reason), "an animation is not checked yet; the still stays for now", "animation", p.Name, "reason", string(d.Reason), "check", d.Detail)
		}
		if a.allCheckedLocked() {
			a.once("animations-ok", "animations are checked and may run")
		}
		a.mu.Unlock()
	}
}

// allCheckedLocked is whether the skin has animations and every one of them has passed the check (a.mu held).
func (a *animator) allCheckedLocked() bool {
	for _, r := range a.reg {
		if !r.ok {
			return false
		}
	}
	return len(a.reg) > 0
}

// run is the animator's goroutine for the renewals between the frames, and, in a goroutine of its own (a check
// takes seconds, which the renewals do not wait for), Register for the skin: at the start, after a change of
// skin, and again where it could not say.
func (a *animator) run(ctx context.Context) {
	registered := make(chan struct{})
	go func() {
		defer close(registered)
		reg := time.NewTimer(0)
		defer reg.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.poke:
				a.register(ctx)
			case <-reg.C:
				a.register(ctx)
				reg.Reset(animRegisterRetry)
			}
		}
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			<-registered
			return
		case <-tick.C:
			a.renew()
		}
	}
}

// latestTime is the later of a and b.
func latestTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// animStart makes the display's animator and runs it until ctx is done: Register for the skin in the background
// at the start (and after a change of skin), the renewals between the frames, and the guard's hook for a
// helper that goes. Without a screen there is none.
func (d *Display) animStart(ctx context.Context) {
	if d.dev == nil || d.anim != nil {
		return
	}
	g := shaderguard.Open(shaderguard.Options{Version: layout.Version})
	a := newAnimator(animatorSeams{Dev: d.dev, Guard: g, GPUName: func() (string, bool) {
		if !screen.DrawnByGPU() {
			return "", false
		}
		return gpu.Name(), true
	}})
	a.born = time.Now()
	d.anim = a
	d.turnShadersStart(ctx, g)
	detach := g.Attach()
	go func() {
		defer detach()
		a.run(ctx)
	}()
}

// animFrame is the frame's side, right before its Present: the animations the page carries, if any. idleSince is
// the last touch or turn of speech.
func (d *Display) animFrame(s scene, on bool, now time.Time, night bool, idleSince time.Time) {
	a := d.anim
	if a == nil || d.dev == nil || d.r == nil {
		return
	}
	ring := image.Rectangle{}
	if commandOn() {
		ring = ringFieldFor(d.r.w, d.r.h)
	}
	in := animIn{
		Now: now, Skin: skin(), Anims: skinAnims(), Slots: d.r.pageSlotsAt(), Ring: ring, W: d.r.w, H: d.r.h,
		Blocked: animBlocked(s, on, night), Night: night, Idle: now.Sub(latestTime(idleSince, a.born)), Ink: pageInks(night),
		State: func(slot string, anim pageAnim) int { return animStateOf(s, slot, anim) },
	}
	if looks := a.Frame(in); len(looks) > 0 && !d.dev.SetSurfaces(looks) {
		a.unavailable()
	}
}

// animShown is the frame's side right after its Present: what the surfaces it carried came to.
func (d *Display) animShown() {
	if d.anim != nil && d.dev != nil {
		d.anim.Shown(d.dev.TakeSurfaces())
	}
}

// unavailable is the screen's answer that it cannot draw surfaces now (the cores draw the panel, or the helper
// refused effects): the stills, and a note once.
func (a *animator) unavailable() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.once("no-surfaces", "the screen cannot draw surfaces now; the stills stay")
	a.endLocked()
}

func (s animSel) String() string { return fmt.Sprintf("%s:%s@%v", s.Slot, s.Anim.Name, s.At) }
