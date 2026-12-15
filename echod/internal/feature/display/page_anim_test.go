//go:build !dot && !spot

package display

import (
	"bytes"
	"context"
	"errors"
	"image"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/feature/shaderguard"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/screen"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// fakeAnimDev is the screen as the animator sees it, with the helper's rule that a renewal needs a frame with
// surfaces shown before it.
type fakeAnimDev struct {
	mu      sync.Mutex
	now     func() time.Time
	gpuOK   bool
	pending []*gpu.AddonLook
	live    bool
	sets    int
	renews  []time.Time
	looks   [][]*gpu.AddonLook
	report  screen.SurfaceReport
	failNow error // the next frame's and renewals' answer
}

func (f *fakeAnimDev) SetSurfaces(l []*gpu.AddonLook) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.gpuOK {
		return false
	}
	f.pending = l
	f.sets++
	return true
}

// present is the frame's Present: what was set is shown (the canvas copied), or nothing was set.
func (f *fakeAnimDev) present() {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.pending
	f.pending, f.live = nil, false
	if len(l) == 0 {
		return
	}
	f.report = screen.SurfaceReport{Used: true, Err: f.failNow}
	if f.failNow == nil {
		f.live = true
		f.report.Results = make([]gpu.SurfaceResult, len(l))
	}
	f.looks = append(f.looks, l)
}

func (f *fakeAnimDev) TakeSurfaces() screen.SurfaceReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.report
	f.report = screen.SurfaceReport{}
	return r
}

func (f *fakeAnimDev) RenewSurfaces(l []*gpu.AddonLook) screen.SurfaceReport {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.live {
		return screen.SurfaceReport{Err: screen.ErrNoRenewal}
	}
	f.renews = append(f.renews, f.now())
	f.looks = append(f.looks, l)
	if f.failNow != nil {
		f.live = false
		return screen.SurfaceReport{Used: true, Err: f.failNow}
	}
	return screen.SurfaceReport{Used: true, Results: make([]gpu.SurfaceResult, len(l))}
}

// requests is the times the helper was sent a request: frames with surfaces and renewals.
func (f *fakeAnimDev) requests(frames []time.Time) []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append(append([]time.Time{}, frames...), f.renews...)
}

// fakeAnimGuard is the guard with answers a test gives.
type fakeAnimGuard struct {
	mu       sync.Mutex
	register shaderguard.Decision
	may      shaderguard.Decision
	hold     chan struct{} // Register waits for it, when not nil
	regs     int
	mays     int
	drew     int
	unloads  int
}

func (g *fakeAnimGuard) KeyFor(addon, src, gpuName string) shaderguard.Key {
	return shaderguard.Key{Addon: addon, Source: shaderguard.SourceHash(src), GPU: gpuName, Version: "t"}
}

func (g *fakeAnimGuard) Register(ctx context.Context, k shaderguard.Key, src string) shaderguard.Decision {
	if g.hold != nil {
		select {
		case <-g.hold:
		case <-ctx.Done():
			return shaderguard.Decision{Reason: shaderguard.Unavailable}
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.regs++
	return g.register
}

func (g *fakeAnimGuard) May(shaderguard.Key, shaderguard.Input) shaderguard.Decision {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mays++
	return g.may
}

func (g *fakeAnimGuard) Drew(shaderguard.Key, gpu.AddonDrawn, error) {
	g.mu.Lock()
	g.drew++
	g.mu.Unlock()
}

func (g *fakeAnimGuard) Unload(shaderguard.Key) {
	g.mu.Lock()
	g.unloads++
	g.mu.Unlock()
}

// animRig is an animator with a clock, a screen and a guard that are the test's, on the Jarvis sample page.
type animRig struct {
	t     *testing.T
	a     *animator
	dev   *fakeAnimDev
	g     *fakeAnimGuard
	now   time.Time
	frame []time.Time // when a frame carried surfaces
	r     *renderer
	in    animIn
	log   *bytes.Buffer
}

func newAnimRig(t *testing.T) *animRig {
	t.Helper()
	useCommand(t)
	return buildAnimRig(t)
}

// buildAnimRig is newAnimRig on the screen as it already is (a test that has set the language, the text size or
// the night itself).
func buildAnimRig(t *testing.T) *animRig {
	t.Helper()
	rg := &animRig{t: t, now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local), log: &bytes.Buffer{}}
	rg.dev = &fakeAnimDev{now: func() time.Time { return rg.now }, gpuOK: true}
	rg.g = &fakeAnimGuard{register: shaderguard.Decision{Draw: true}, may: shaderguard.Decision{Draw: true}}
	rg.a = newAnimator(animatorSeams{Dev: rg.dev, Guard: rg.g, Now: func() time.Time { return rg.now },
		GPUName: func() (string, bool) { return "Fake GPU", true }})
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(rg.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(was) })

	rg.r = newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	animSampleWeather(rg.r, [6]int{skyRain, skySnow, skyClear, skyCloudy, skyFog, skyStorm})
	rg.in = animIn{
		Skin: skin(), Anims: skinAnims(), Slots: rg.r.pageSlotsAt(), Ring: ringFieldFor(show8Wide, show8High),
		W: show8Wide, H: show8High, Ink: pageInks(false),
		State: func(slot string, anim pageAnim) int { return skyRain },
	}
	return rg
}

// register has the guard pass the animations the skin names, as run's goroutine does.
func (rg *animRig) register() {
	rg.t.Helper()
	rg.step() // a frame first: it gives the animator the skin
	rg.a.register(context.Background())
}

// step is a frame at rg.now: the animator's part, then the screen's Present and what it said.
func (rg *animRig) step() []*gpu.AddonLook {
	rg.in.Now = rg.now
	looks := rg.a.Frame(rg.in)
	if len(looks) > 0 {
		if !rg.dev.SetSurfaces(looks) {
			rg.a.unavailable()
		} else {
			rg.frame = append(rg.frame, rg.now)
		}
	}
	rg.dev.present()
	rg.a.Shown(rg.dev.TakeSurfaces())
	return looks
}

// run goes on for d, a frame each second and a tick of the renewals each 50 ms.
func (rg *animRig) run(d time.Duration) {
	end := rg.now.Add(d)
	nextFrame := rg.now
	for rg.now.Before(end) {
		if !rg.now.Before(nextFrame) {
			rg.step()
			nextFrame = rg.now.Add(time.Second)
		}
		rg.a.renew()
		rg.now = rg.now.Add(50 * time.Millisecond)
	}
}

func (rg *animRig) logged(sub string) int { return strings.Count(rg.log.String(), sub) }

// slotNames of the looks, by the rects they cover.
func rectsOf(l []*gpu.AddonLook) []image.Rectangle {
	var out []image.Rectangle
	for _, x := range l {
		out = append(out, x.Rect)
	}
	return out
}

func TestAnimSelectionOrderAndLimit(t *testing.T) {
	rg := newAnimRig(t)
	sel := animSelect(rg.in)
	if len(sel) != animPlaces {
		t.Fatalf("selected %d places, want %d: %v", len(sel), animPlaces, sel)
	}
	if sel[0].Slot != "weather.now" || sel[1].Slot != "weather.day.1" {
		t.Errorf("order %v, want weather.now then weather.day.1", sel)
	}
	for _, s := range sel {
		if s.At.Overlaps(rg.in.Ring) || s.At.Overlaps(sel[0].At) && s.Slot != sel[0].Slot {
			t.Errorf("%v overlaps the ring field %v or another", s, rg.in.Ring)
		}
	}

	// Without the main place the days from the top; a place with nothing to show is passed by.
	in := rg.in
	in.Anims = map[string]pageAnim{"weather.day.2": {Name: "sky"}, "weather.day.1": {Name: "sky"}, "weather.day.3": {Name: "sky"}}
	in.State = func(slot string, _ pageAnim) int {
		if slot == "weather.day.1" {
			return skyNoState
		}
		return skyRain
	}
	if sel := animSelect(in); len(sel) != 2 || sel[0].Slot != "weather.day.2" || sel[1].Slot != "weather.day.3" {
		t.Errorf("without a state for day 1: %v", sel)
	}

	// A place over the ring's field, outside the canvas, empty, too big, or over another is not run.
	in = rg.in
	in.Anims = map[string]pageAnim{"weather.now": {Name: "sky"}, "weather.day.1": {Name: "sky"}, "weather.day.2": {Name: "sky"}}
	in.Slots = []pageSlot{
		{Name: "weather.now", At: in.Ring},
		{Name: "weather.day.1", At: image.Rect(-5, 0, 50, 50)},
		{Name: "weather.day.2", At: image.Rect(10, 10, 10, 50)},
		{Name: "weather.day.3", At: image.Rect(300, 100, 301, 101)},
	}
	if sel := animSelect(in); len(sel) != 0 {
		t.Errorf("selected %v from places that are not to be run", sel)
	}
	in.Anims = map[string]pageAnim{"weather.now": {Name: "sky"}, "weather.day.1": {Name: "sky"}}
	in.Slots = []pageSlot{
		{Name: "weather.now", At: image.Rect(300, 100, 400, 200)},
		{Name: "weather.day.1", At: image.Rect(350, 150, 450, 250)},
	}
	if sel := animSelect(in); len(sel) != 1 || sel[0].Slot != "weather.now" {
		t.Errorf("places over each other: %v", sel)
	}
	in.Slots = []pageSlot{{Name: "weather.now", At: image.Rect(0, 0, 601, 100)}}
	if sel := animSelect(in); len(sel) != 0 {
		t.Errorf("a place wider than the helper takes: %v", sel)
	}
}

func TestAnimRunsTwoPlacesAndTheRingAtRestTogetherWithoutOverlap(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	looks := rg.step()
	if len(looks) != 2 {
		t.Fatalf("%d surfaces, want 2", len(looks))
	}
	ring := ringFieldFor(show8Wide, show8High)
	for _, r := range rectsOf(looks) {
		if r.Overlaps(ring) {
			t.Errorf("surface %v is over the ring's field %v", r, ring)
		}
	}
	if looks[0].Rect.Overlaps(looks[1].Rect) {
		t.Errorf("the two surfaces overlap: %v", rectsOf(looks))
	}
	for _, l := range looks {
		if l.Program.Slot < gpu.AddonSlot0 || l.Every < gpu.AddonEveryMin || l.For > gpu.AddonForMax {
			t.Errorf("a look outside what the helper takes: slot %d every %v for %v", l.Program.Slot, l.Every, l.For)
		}
	}
}

// A page's block is any of these: the animation goes, at once.
func TestAnimBlocks(t *testing.T) {
	blocks := map[string]func(s *scene, on, night *bool){
		"call":           func(s *scene, _, _ *bool) { s.call.Phase = phone.Ringing },
		"pin":            func(s *scene, _, _ *bool) { s.pin.open = true },
		"settings":       func(s *scene, _, _ *bool) { s.showDrawer = true },
		"camera":         func(s *scene, _, _ *bool) { s.showCamera = true },
		"alert":          func(s *scene, _, _ *bool) { s.showAlert = true },
		"wifi":           func(s *scene, _, _ *bool) { s.showWifi = true },
		"alarm sheet":    func(s *scene, _, _ *bool) { s.showSheet = true },
		"question":       func(s *scene, _, _ *bool) { s.setupAsking = true },
		"recording":      func(s *scene, _, _ *bool) { s.announceRecording = true },
		"volume":         func(s *scene, _, _ *bool) { s.showVolume = true },
		"notification":   func(s *scene, _, _ *bool) { s.showNotification = true },
		"reminder":       func(s *scene, _, _ *bool) { s.showReminder = true },
		"announcement":   func(s *scene, _, _ *bool) { s.showAnnouncement = true },
		"popup":          func(s *scene, _, _ *bool) { s.popup = &hass.Event{} },
		"update":         func(s *scene, _, _ *bool) { s.updateActive = true },
		"cast":           func(s *scene, _, _ *bool) { s.showCast = true },
		"dash":           func(s *scene, _, _ *bool) { s.showDash = true },
		"a turn":         func(s *scene, _, _ *bool) { s.phase = "listening" },
		"ring docked":    func(s *scene, _, _ *bool) { s.dock.out.State = dockDocked },
		"ring growing":   func(s *scene, _, _ *bool) { s.dock.out.State = dockDocking },
		"ring shrinking": func(s *scene, _, _ *bool) { s.dock.out.State = dockUndocking },
		"ring full":      func(s *scene, _, _ *bool) { s.dock.out.State = dockFull },
		"ring fading":    func(s *scene, _, _ *bool) { s.dock.out.State = dockFading },
		"screen off":     func(_ *scene, on, _ *bool) { *on = false },
		"night":          func(_ *scene, _, night *bool) { *night = true },
	}
	base := func() (scene, bool, bool) {
		s := scene{phase: "idle"}
		s.dock.out.State = dockStanding
		return s, true, false
	}
	if s, on, night := base(); animBlocked(s, on, night) {
		t.Fatal("a page that stands is blocked")
	}
	for name, mut := range blocks {
		s, on, night := base()
		mut(&s, &on, &night)
		if !animBlocked(s, on, night) {
			t.Errorf("%s: the animation is not stopped", name)
		}
		// Through the animator: a running animation is cut by the frame that has the block.
		rg := newAnimRig(t)
		rg.register()
		rg.now = rg.now.Add(time.Second)
		if len(rg.step()) == 0 {
			t.Fatalf("%s: nothing ran before the block", name)
		}
		rg.in.Blocked = animBlocked(s, on, night)
		rg.now = rg.now.Add(time.Second)
		if l := rg.step(); len(l) != 0 {
			t.Errorf("%s: the frame with the block carries %d surfaces", name, len(l))
		}
		// And it does not come back by renewing.
		n := len(rg.dev.renews)
		rg.run(2 * time.Second)
		if len(rg.dev.renews) != n {
			t.Errorf("%s: %d renewals after the block", name, len(rg.dev.renews)-n)
		}

		// The control, for this block alone: the same scene without exactly this state asks again, in the
		// same run, so the block is what stopped it and nothing else in the scene.
		cs, con, cnight := base()
		if animBlocked(cs, con, cnight) {
			t.Errorf("%s: the scene without the block is blocked", name)
		}
		rg.in.Blocked = animBlocked(cs, con, cnight)
		rg.now = rg.now.Add(5 * time.Second)
		if l := rg.step(); len(l) == 0 {
			t.Errorf("%s: the scene without the block does not ask", name)
		}
	}
}

func TestAnimFadeIdleAndRunCap(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	l := rg.step()
	if len(l) == 0 || l[0].Fade != 0 {
		t.Fatalf("the first frame: %d surfaces, fade %v; it comes in from 0", len(l), fadeOf(l))
	}
	rg.now = rg.now.Add(animFade / 2)
	if f := fadeOf(rg.step()); f < 0.45 || f > 0.55 {
		t.Errorf("fade at half of %v: %v", animFade, f)
	}
	rg.now = rg.now.Add(animFade)
	if f := fadeOf(rg.step()); f != 1 {
		t.Errorf("fade when in: %v", f)
	}

	// Two minutes without operation: out over animFade, then none.
	rg.in.Idle = animIdleStop
	rg.now = rg.now.Add(time.Second)
	l = rg.step()
	if len(l) == 0 || l[0].Fade != 1 {
		t.Errorf("the stop's first frame: %d surfaces, fade %v; it goes out from where it was", len(l), fadeOf(l))
	}
	rg.now = rg.now.Add(animFade / 2)
	if f := fadeOf(rg.step()); f <= 0 || f >= 1 {
		t.Errorf("fade half way out: %v", f)
	}
	rg.now = rg.now.Add(animFade)
	if l := rg.step(); len(l) != 0 {
		t.Errorf("%d surfaces after the fade out", len(l))
	}
	rg.now = rg.now.Add(10 * time.Second)
	if l := rg.step(); len(l) != 0 {
		t.Errorf("%d surfaces while idle", len(l))
	}
	// An operation brings it back.
	rg.in.Idle = 0
	rg.now = rg.now.Add(time.Second)
	if l := rg.step(); len(l) == 0 {
		t.Error("nothing after an operation")
	}

	// A run is capped below the guard's streak: it stops softly, rests, and goes on.
	rg = newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	var most time.Duration
	var last time.Time
	var gap time.Duration
	start := rg.now
	for rg.now.Sub(start) < 3*time.Minute {
		if l := rg.step(); len(l) > 0 {
			if !last.IsZero() {
				gap = max(gap, rg.now.Sub(last))
			}
			last = rg.now
			most = max(most, rg.now.Sub(start))
		}
		rg.now = rg.now.Add(time.Second)
	}
	if gap <= shaderguard.StreakGap {
		t.Errorf("the longest gap in the asks is %v, not past the guard's %v: it would be stopped hard", gap, shaderguard.StreakGap)
	}
	if most < 3*time.Minute-animRunGap-5*time.Second {
		t.Errorf("it went on only until %v of 3m", most)
	}
}

func fadeOf(l []*gpu.AddonLook) float64 {
	if len(l) == 0 {
		return -1
	}
	return l[0].Fade
}

func TestAnimRequestRateAndNoPageRedraw(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	rg.run(30 * time.Second)
	reqs := rg.dev.requests(rg.frame)
	if len(reqs) < 30 {
		t.Fatalf("only %d requests in 30 s: it does not keep going", len(reqs))
	}
	for i, t0 := range reqs {
		n := 0
		for _, t1 := range reqs {
			if !t1.Before(t0) && t1.Sub(t0) < time.Second {
				n++
			}
		}
		if n > animRequestsMax {
			t.Fatalf("%d requests within a second from request %d", n, i)
		}
	}
	// The page is drawn by its own frames, a second apart; between them only renewals go to the helper.
	if rg.dev.sets > 31 {
		t.Errorf("the screen was given surfaces for %d frames in 30 s", rg.dev.sets)
	}
	if len(rg.dev.renews) == 0 {
		t.Error("no renewals between the frames")
	}
	// A renewal only when a frame with surfaces was shown before it (the helper's canvas is the one to keep).
	rg.dev.live = false // the last frame was not one with surfaces: the helper's canvas is not the page
	n := len(rg.dev.renews)
	rg.now = rg.now.Add(animRenewEvery)
	rg.a.renew()
	if len(rg.dev.renews) != n {
		t.Error("a renewal went to the helper after a frame that had no surfaces")
	}
}

// With no frame confirming the plan the renewals stop by themselves.
func TestAnimStopsWithoutFrames(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	rg.step()
	for i := 0; i < 100; i++ { // 5 s of ticks, no frame
		rg.now = rg.now.Add(50 * time.Millisecond)
		rg.a.renew()
	}
	n := len(rg.dev.renews)
	if n == 0 || n > 12 {
		t.Errorf("%d renewals in the 2.5 s the plan lives", n)
	}
	for i := 0; i < 100; i++ {
		rg.now = rg.now.Add(50 * time.Millisecond)
		rg.a.renew()
	}
	if len(rg.dev.renews) != n {
		t.Error("it renews a plan nobody confirms")
	}
	if rg.g.unloads == 0 {
		t.Error("the guard was not told it is not asked for any more")
	}
}

// Register is the guard's check, which waits up to ten seconds: a frame never waits for it.
func TestAnimRegisterIsNotOnTheDrawPath(t *testing.T) {
	rg := newAnimRig(t)
	rg.g.hold = make(chan struct{})
	rg.step() // gives the skin
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rg.a.register(ctx); close(done) }()
	time.Sleep(20 * time.Millisecond) // inside Register, waiting
	frames := make(chan struct{})
	go func() {
		for i := 0; i < 5; i++ {
			rg.now = rg.now.Add(time.Second)
			if l := rg.step(); len(l) != 0 {
				t.Error("surfaces before the check passed")
			}
			rg.a.renew()
		}
		close(frames)
	}()
	select {
	case <-frames:
	case <-time.After(2 * time.Second):
		t.Fatal("frames wait for Register")
	}
	cancel()
	<-done
	if rg.g.regs != 0 {
		t.Errorf("Register answered %d times for a canceled wait", rg.g.regs)
	}
	// And only register calls it: frames and renewals never do.
	rg2 := newAnimRig(t)
	rg2.register()
	before := rg2.g.regs
	rg2.now = rg2.now.Add(time.Second)
	rg2.run(10 * time.Second)
	if rg2.g.regs != before {
		t.Errorf("Register was called %d times on the draw path", rg2.g.regs-before)
	}
}

// Every way it cannot run leaves the still, with one entry in the log for the reason.
func TestAnimFallbacksLeaveTheStillAndLogOnce(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(rg *animRig)
		log      string
		notReady bool // the shader never passed: nothing is ever given to the screen
	}{
		{"no GPU helper", func(rg *animRig) {
			rg.a.seams.GPUName = func() (string, bool) { return "", false }
		}, "the GPU does not draw the panel", true},
		{"the guard bans it", func(rg *animRig) {
			rg.g.register = shaderguard.Decision{Banned: true, Reason: shaderguard.Slow}
		}, "did not pass the check", true},
		{"an old helper", func(rg *animRig) {
			rg.g.register = shaderguard.Decision{Reason: shaderguard.HelperOld}
		}, "did not pass the check", true},
		{"the check says wait", func(rg *animRig) {
			rg.g.register = shaderguard.Decision{Reason: shaderguard.Busy}
		}, "not checked yet", true},
		{"the check cannot run, and says what is missing", func(rg *animRig) {
			rg.g.register = shaderguard.Decision{Reason: shaderguard.Unavailable, Detail: "gpu: the shader cannot be checked here: no user to run it as"}
		}, "no user to run it as", true},
		{"the guard says no", func(rg *animRig) {
			rg.g.may = shaderguard.Decision{Reason: shaderguard.Limit}
		}, "the guard keeps an animation on the still", false},
		{"the guard bans it later", func(rg *animRig) {
			rg.g.may = shaderguard.Decision{Banned: true, Reason: shaderguard.Hard}
		}, "the guard keeps an animation on the still", false},
		{"the screen cannot", func(rg *animRig) {
			rg.dev.gpuOK = false
		}, "the screen cannot draw surfaces", false},
		{"the helper is from before surfaces", func(rg *animRig) {
			rg.dev.failNow = gpu.ErrNoSurfaces
		}, "the surfaces were not shown", false},
		{"the helper refuses", func(rg *animRig) {
			rg.dev.failNow = &gpu.StatusError{}
		}, "the surfaces were not shown", false},
		{"the set is refused", func(rg *animRig) {
			rg.dev.failNow = errors.Join(gpu.ErrSurfaceSet, gpu.ErrSurfaceOverlap)
		}, "the surfaces were not shown", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rg := newAnimRig(t)
			c.setup(rg)
			rg.register()
			rg.now = rg.now.Add(time.Second)
			rg.run(20 * time.Second)
			if rg.logged(c.log) != 1 {
				t.Errorf("%d log entries with %q, want 1:\n%s", rg.logged(c.log), c.log, rg.log.String())
			}
			// "Checked and may run" is said when they all passed, and not before.
			if want := map[bool]int{true: 0, false: 1}[c.notReady]; rg.logged("animations are checked and may run") != want {
				t.Errorf("%d lines that the animations are checked, want %d:\n%s", rg.logged("animations are checked and may run"), want, rg.log.String())
			}
			// What did get to the screen came before the failure was known: at most the first frame's.
			if len(rg.dev.renews) > 1 {
				t.Errorf("%d renewals after the failure", len(rg.dev.renews))
			}
			if c.notReady {
				if rg.dev.sets != 0 {
					t.Errorf("the screen was given %d frames with surfaces for a shader that is not ready", rg.dev.sets)
				}
			}
		})
	}

	// The control: with nothing wrong the same run does ask, so the cases above are not passing for want of it.
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	rg.run(20 * time.Second)
	if rg.dev.sets == 0 || len(rg.dev.renews) == 0 || rg.logged("animations:") != 1 || rg.logged("animations are checked and may run") != 1 {
		t.Errorf("the control run: %d frames, %d renewals, log %q", rg.dev.sets, len(rg.dev.renews), rg.log.String())
	}
}

// A skin without animations (and any other built-in skin) never asks the helper for anything, and the page's
// picture is not touched.
func TestAnimWithoutAnimsIsNothing(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	pix := append([]byte(nil), rg.r.dst.Pix...)
	for _, id := range builtinSkinOrder {
		if id == skinJarvis {
			continue
		}
		skinPreview = id
		rg.in.Skin, rg.in.Anims = skin(), skinAnims()
		rg.now = rg.now.Add(time.Second)
		rg.run(10 * time.Second)
	}
	if rg.dev.sets != 0 || len(rg.dev.renews) != 0 || rg.g.mays != 0 {
		t.Errorf("another skin: %d frames, %d renewals, %d guard asks", rg.dev.sets, len(rg.dev.renews), rg.g.mays)
	}
	if !bytes.Equal(pix, rg.r.dst.Pix) {
		t.Error("the page's picture changed")
	}
}

func TestAnimBeginsAfterASkinChange(t *testing.T) {
	rg := newAnimRig(t)
	rg.register()
	rg.now = rg.now.Add(time.Second)
	if len(rg.step()) == 0 {
		t.Fatal("no animation on the Jarvis skin")
	}
	skinPreview = builtinSkinOrder[0]
	if skinPreview == skinJarvis {
		skinPreview = builtinSkinOrder[1]
	}
	rg.in.Skin, rg.in.Anims = skin(), skinAnims()
	rg.now = rg.now.Add(time.Second)
	if l := rg.step(); len(l) != 0 {
		t.Errorf("%d surfaces on another skin", len(l))
	}
	if rg.g.unloads == 0 {
		t.Error("the guard was not told the animations are let go")
	}
	select {
	case <-rg.a.poke:
	default:
		t.Error("a change of skin does not wake Register")
	}
}
