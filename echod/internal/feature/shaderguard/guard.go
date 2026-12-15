//go:build linux

// Package shaderguard decides whether an add-on's shader may run, and remembers what it did, so that a shader
// that crashes the helper, hangs the GPU or is too slow is not tried again in a loop.
//
// What it is given and what it says (the part of the display that draws add-on looks, which is not here yet,
// calls these; a Guard is safe for concurrent use):
//
//	g := shaderguard.Open(Options{Dir: layout.StateDir, Version: version})
//	k := g.KeyFor(addonID, src, gpu.Name())  // one key for each shader: add-on, source, GPU, version
//	g.Register(ctx, k, src)  // once: the check (blocks up to gpu.CheckTimeout, so off the draw path)
//	g.May(k, Input{Night, TempC}) // before each frame with the shader: Draw false says why, and the frames go
//	g.Drew(k, drawn, err)    // after each: the two results of the draw (gpu.AddonDrawn, error)
//	g.Unload(k)              // when the helper no longer holds the program (the slot is reused, the look ended)
//	g.Attach()               // once: gpu.OnHelperLost -> HelperLost; Snapshot is the state for diagnostics
//
// Only a lasting reason keeps a shader off for good: refused, too slow, crashed, or the helper died while it
// was loaded (Reason.Permanent). They are stored in a file in Dir. Busy, unavailable, an old helper, the
// night, the heat, a limit or a store that cannot be written are no fault of the add-on: the frames are drawn
// for now, it is asked again later, and none of it is written to the file.
//
// What keeps a loop from running: before a shader is first sent in a run, its marker (state trying) is written
// and flushed. It stays until the shader has run for OKAfter (state ok). A marker found at the start is an
// attempt that did not finish (a crash that took the device with it, a power cut): it is counted, and the
// second in a row bans the shader, so that a shader that brings the device down is tried twice at most, while
// one power cut during the first seconds does not ban a good one. A new TECHO5 version is a new key, and so
// one more attempt.
//
// Lock order: the Guard's lock is taken inside the gpu package's (the hook is called with it held), so the
// Guard never calls into gpu while holding its own, except in Attach's hook, which does not.
package shaderguard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// What the guard holds a shader to. The limits of time are the design's (2d, 2e). On the 2nd gen Show 8 a ring
// with a cost of 302 takes 1.8 ms a draw and 6 ms at its slowest, and one near the most a source may cost 22 ms,
// which the check turns down.
const (
	// OKAfter is how long a shader runs without being let go before its marker is taken off (state ok).
	OKAfter = 3 * time.Second
	// StreakGap is the longest a gap between two asks is still one run: the helper redraws a look for up to
	// gpu.AddonForMax by itself, and the display asks again before it ends.
	StreakGap = 2 * time.Second
	// MaxStreak is the most a shader is drawn in one run; after it the frames are drawn until it is not asked
	// for for StreakGap.
	MaxStreak = 120 * time.Second
	// PauseFor is how long the shaders stay off after the night was seen, or the heat.
	PauseFor = 10 * time.Minute
	// CheckEvery is the least between two checks of one add-on's shaders.
	CheckEvery = time.Minute
	// DeathWindow, DeathsToStop: this many lost helpers within the window, each with a shader in it, stop all
	// shaders until the daemon is started again.
	DeathWindow  = 10 * time.Minute
	DeathsToStop = 2
	// StrikesToBan unfinished attempts in a row ban the shader; TimeoutsToBan checks that ran out of time, in
	// one run, and RefusalsToBan draws the helper refused, in a row, too.
	StrikesToBan  = 2
	TimeoutsToBan = 2
	RefusalsToBan = 3
	// StoreRetry is how long a file that could not be written is left alone before it is tried again.
	StoreRetry = time.Minute
	// HeatLimitC is the temperature (the CPU zone's, in degrees, given as Input.TempC) from which the shaders
	// pause: under 68, from which the kernel of the 2nd gen Show 8 slows the processor down (it rests at about
	// 35). HeatRiseK is how much it may rise from the first reading of one run; a guess.
	HeatLimitC = 65.0
	HeatRiseK  = 12.0
)

// Reason says why a shader is not drawn, or was banned.
type Reason string

const (
	// The lasting ones, which the file keeps.
	Refused    Reason = "refused"     // the source or the compiler's complaint, or the helper's refusal again and again
	Slow       Reason = "slow"        // over a limit in the check, or the helper's meter's soft threshold
	Hard       Reason = "hard"        // one draw over gpu.AddonHardLimit
	Crashed    Reason = "crashed"     // the check's process died of it
	HelperDied Reason = "helper_died" // the helper went while it was loaded
	Unfinished Reason = "unfinished"  // two starts in a row ended before it had run OKAfter
	TimedOut   Reason = "timeout"     // the check ran out of time, twice

	// The passing ones.
	Hung        Reason = "check_timeout" // the check ran out of time, the first time
	Busy        Reason = "busy"          // another check is running
	Unavailable Reason = "unavailable"   // no helper, no user to check as, no GL, or a check that said nothing
	HelperOld   Reason = "helper_old"    // the helper does not know the check
	OtherGPU    Reason = "other_gpu"     // the check ran on another GPU than the key's
	Checking    Reason = "checking"      // a check of this add-on is running
	Rate        Reason = "rate"          // the add-on was checked less than CheckEvery ago
	Night       Reason = "night"
	Hot         Reason = "hot"
	Limit       Reason = "limit"       // drawn for MaxStreak
	Stopped     Reason = "stopped"     // two helpers lost: no shaders until the daemon starts again
	NoStore     Reason = "store"       // the marker could not be written
	NotChecked  Reason = "not_checked" // Register has not passed it in this run
	BadKey      Reason = "bad_key"
)

// Permanent is whether the reason is one a shader is banned for, and the file keeps.
func (r Reason) Permanent() bool {
	switch r {
	case Refused, Slow, Hard, Crashed, HelperDied, Unfinished, TimedOut:
		return true
	}
	return false
}

// State is what the file holds of a shader.
type State string

const (
	Trying State = "trying" // sent (or about to be) and not yet run for OKAfter
	OK     State = "ok"
	Banned State = "banned"
)

// Key is one shader of one add-on, as one GPU of one TECHO5 version runs it: its state hangs on nothing less,
// so that two shaders (or two add-ons') never share one, and a new version, a new source or another GPU is a
// shader not seen before.
type Key struct {
	Addon   string // the add-on's id
	Source  string // SourceHash of its source
	GPU     string // the GPU as GL names it (gpu.Name)
	Version string // the TECHO5 version
}

func (k Key) String() string {
	return k.Addon + "/" + short(k.Source) + " on " + k.GPU + " " + k.Version
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// Decision is the answer to a question whether a shader may be drawn.
type Decision struct {
	// Draw says whether it may be.
	Draw bool
	// Reason says why not, and is empty when it may.
	Reason Reason
	// Banned says the shader is off for good (until it is a new key), not for now.
	Banned bool
	// Retry is the earliest time it is worth asking again, when that is known.
	Retry time.Time
	// Detail is what Register's check said, for a log: its times, or the text of its error. It is empty
	// otherwise, and is not for deciding anything: Reason is.
	Detail string
}

func (d Decision) String() string {
	switch {
	case d.Draw:
		return "draw"
	case d.Banned:
		return "banned: " + string(d.Reason)
	}
	return "frames: " + string(d.Reason)
}

// Input is what the guard cannot see for itself, given with each ask. The zero value is a day, and a device
// whose temperature is not known.
type Input struct {
	// Night is whether the display shows its night look.
	Night bool
	// TempC is the CPU zone's temperature in degrees; 0 when it is not known. The guard does not read it.
	TempC float64
}

// CheckFunc is what Register checks a source with: gpu.CheckShader with its limits, unless Options says
// otherwise.
type CheckFunc func(ctx context.Context, src string) (gpu.CheckResult, error)

// Options are what Open takes.
type Options struct {
	// Dir is where the file is kept; layout.StateDir when empty.
	Dir string
	// Version is the TECHO5 version, which is part of every key.
	Version string
	// Now is the clock; time.Now when nil. Everything the guard does with time reads it, nothing sleeps.
	Now func() time.Time
	// Check is the check; gpu.CheckShader with its default limits when nil.
	Check CheckFunc
}

// item is what is known of one key: the first three fields are what the file holds.
type item struct {
	state  State
	reason Reason
	fails  int // earlier attempts that did not finish
	at     int64

	checked  bool // Register passed it in this run
	marked   bool // its marker was written in this run
	active   bool // loaded in the helper or asked for and not answered: what a lost helper is blamed on
	timeouts int
	refusals int
	last     time.Duration // the latest draw's time, for the diagnosis

	lastAsk     time.Time
	streakStart time.Time
	streakTemp  float64
}

// Guard is the guard of one daemon's shaders.
type Guard struct {
	dir, version string
	now          func() time.Time
	check        CheckFunc
	write        func(path string, data []byte) error // the file's write; a test's seam

	mu          sync.Mutex
	items       map[Key]*item
	lastCheck   map[string]time.Time // by add-on
	checking    map[string]bool
	deaths      []time.Time
	allOff      bool
	pausedUntil time.Time
	pauseWhy    Reason
	storeErr    error
	storeRetry  time.Time // a write that failed is not tried before
	loadNote    string
}

// Open reads the file in o.Dir and returns the guard. It does not fail: a file that cannot be read, is not ours
// or is damaged is started over (and Snapshot says so), and one that cannot be written leaves every shader
// that is not yet marked on the frames.
func Open(o Options) *Guard {
	g := &Guard{
		dir: o.Dir, version: o.Version, now: o.Now, check: o.Check, write: writeAtomic,
		items: map[Key]*item{}, lastCheck: map[string]time.Time{}, checking: map[string]bool{},
	}
	if g.dir == "" {
		g.dir = layout.StateDir
	}
	if g.version == "" {
		g.version = "dev"
	}
	if g.now == nil {
		g.now = time.Now
	}
	if g.check == nil {
		g.check = func(ctx context.Context, src string) (gpu.CheckResult, error) {
			return gpu.CheckShader(ctx, src, gpu.CheckLimits{})
		}
	}
	g.load()
	return g
}

// KeyFor is the key of the shader src of the add-on, run on the GPU named gpuName by this version.
func (g *Guard) KeyFor(addon, src, gpuName string) Key {
	return Key{Addon: addon, Source: SourceHash(src), GPU: gpuName, Version: g.version}
}

// Register checks the shader (the gpu package's check, one at a time, a process of its own) and takes it in,
// once for each run: it says whether the shader may be tried, which May then asks for each frame. It blocks as
// long as the check takes (gpu.CheckTimeout at most), so call it off the path of drawing. A shader that is
// already banned is not checked; an add-on is checked at most once for CheckEvery, and a check that said nothing
// of the shader (busy, unavailable, an old helper) leaves it unchecked and unbanned.
func (g *Guard) Register(ctx context.Context, k Key, src string) Decision {
	g.mu.Lock()
	if !k.valid() || k.Source != SourceHash(src) {
		g.mu.Unlock()
		return Decision{Reason: BadKey}
	}
	now := g.now()
	it := g.item(k)
	switch {
	case it.state == Banned:
		g.mu.Unlock()
		return g.banned(it)
	case g.allOff:
		g.mu.Unlock()
		return Decision{Reason: Stopped}
	case it.checked:
		g.mu.Unlock()
		return Decision{Draw: true}
	case g.checking[k.Addon]:
		g.mu.Unlock()
		return Decision{Reason: Checking}
	}
	if at, ok := g.lastCheck[k.Addon]; ok && now.Before(at.Add(CheckEvery)) {
		g.mu.Unlock()
		return Decision{Reason: Rate, Retry: at.Add(CheckEvery)}
	}
	g.lastCheck[k.Addon] = now
	g.checking[k.Addon] = true
	g.mu.Unlock()

	res, err := g.check(ctx, src)

	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.checking, k.Addon)
	now = g.now()
	it = g.item(k)
	if it.state == Banned { // banned meanwhile, by a lost helper
		return g.banned(it)
	}
	if err != nil {
		d := g.checkFailed(it, k, now, err)
		d.Detail = err.Error()
		return d
	}
	if res.Renderer != "" && res.Renderer != k.GPU {
		return Decision{Reason: OtherGPU, Retry: now.Add(CheckEvery)}
	}
	it.checked, it.timeouts = true, 0
	return Decision{Draw: true, Detail: fmt.Sprintf("typical %v, slowest %v", res.Typical, res.Max)}
}

// checkFailed is what a check that did not pass means for the shader (mu held).
func (g *Guard) checkFailed(it *item, k Key, now time.Time, err error) Decision {
	retry := now.Add(CheckEvery)
	switch {
	case errors.Is(err, gpu.ErrShaderRefused), errors.Is(err, gpu.ErrCheckInput):
		return g.ban(it, k, Refused)
	case errors.Is(err, gpu.ErrShaderTooSlow):
		return g.ban(it, k, Slow)
	case errors.Is(err, gpu.ErrCheckCrashed):
		return g.ban(it, k, Crashed)
	case errors.Is(err, gpu.ErrCheckTimeout):
		// A hang is the shader's, or the device's load of the moment: once is told apart from twice.
		if it.timeouts++; it.timeouts >= TimeoutsToBan {
			return g.ban(it, k, TimedOut)
		}
		return Decision{Reason: Hung, Retry: retry}
	case errors.Is(err, gpu.ErrCheckBusy):
		return Decision{Reason: Busy, Retry: retry}
	case errors.Is(err, gpu.ErrCheckHelperOld):
		return Decision{Reason: HelperOld, Retry: retry}
	}
	// Unavailable, a cancelled context, anything that is not a verdict on the shader.
	return Decision{Reason: Unavailable, Retry: retry}
}

// May says whether the shader may be drawn now: ask before each frame that would have it. A yes makes the shader
// loaded and in flight, as far as a lost helper is concerned, until Drew says it is not or Unload. The first
// yes of a run writes the shader's marker, and flushes it, before it is given. A shader asked for without a
// gap of StreakGap is one run: after MaxStreak of it the frames are drawn, until a gap ends it.
func (g *Guard) May(k Key, in Input) Decision {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !k.valid() {
		return Decision{Reason: BadKey}
	}
	it := g.items[k]
	switch {
	case it != nil && it.state == Banned:
		return g.banned(it)
	case g.allOff:
		return Decision{Reason: Stopped}
	case it == nil || !it.checked:
		return Decision{Reason: NotChecked}
	}
	now := g.now()
	if it.lastAsk.IsZero() || now.Before(it.lastAsk) || now.Sub(it.lastAsk) > StreakGap {
		it.streakStart, it.streakTemp = now, 0
	}
	it.lastAsk = now
	if in.TempC > 0 && it.streakTemp == 0 {
		it.streakTemp = in.TempC
	}
	switch {
	case in.Night:
		g.pause(now, Night)
	case in.TempC >= HeatLimitC, in.TempC > 0 && it.streakTemp > 0 && in.TempC-it.streakTemp > HeatRiseK:
		g.pause(now, Hot)
	}
	if now.Before(g.pausedUntil) {
		return Decision{Reason: g.pauseWhy, Retry: g.pausedUntil}
	}
	if now.Sub(it.streakStart) >= MaxStreak {
		return Decision{Reason: Limit}
	}
	if !it.marked {
		if err := g.mark(it, k, now); err != nil {
			return Decision{Reason: NoStore, Retry: g.storeRetry}
		}
	}
	it.active = true
	return Decision{Draw: true}
}

func (g *Guard) pause(now time.Time, why Reason) {
	g.pausedUntil, g.pauseWhy = now.Add(PauseFor), why
}

// mark writes the shader's marker and flushes it, before the shader is first sent in this run (mu held). A
// shader that was ok is marked again: a crash of the same shader must not be a free loop either.
func (g *Guard) mark(it *item, k Key, now time.Time) error {
	if now.Before(g.storeRetry) {
		return g.storeErr
	}
	prev := *it
	it.state, it.at = Trying, now.Unix()
	if err := g.save(); err != nil {
		it.state, it.at = prev.state, prev.at
		g.storeRetry = now.Add(StoreRetry)
		slog.Warn("shaderguard: marker not written, the frames are drawn", "key", k, "err", err)
		return err
	}
	it.marked = true
	return nil
}

// Drew says what a draw came to: the two results of the gpu package's draw of an add-on's look. A shader the helper's meter let go (the
// flags, or a *gpu.AddonLetGoError) is banned, slow or hard. A refusal by the helper is counted and the third in
// a row bans it. After OKAfter of a run without any of that the marker is taken off. A transport error is the
// helper's loss, which the hook tells (HelperLost), and is not told twice.
func (g *Guard) Drew(k Key, drawn gpu.AddonDrawn, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	it := g.items[k]
	if it == nil || it.state == Banned {
		return
	}
	now := g.now()
	flags := drawn.Flags
	if err != nil {
		var lg *gpu.AddonLetGoError
		var st *gpu.StatusError
		switch {
		case errors.As(err, &lg) && lg.Flags.Unloaded():
			flags = lg.Flags
		case errors.As(err, &lg), errors.As(err, &st):
			it.active = false
			if it.refusals++; it.refusals >= RefusalsToBan {
				g.ban(it, k, Refused)
			}
			return
		default:
			return
		}
	}
	if drawn.Last > 0 {
		it.last = drawn.Last
	}
	switch {
	case flags&gpu.AddonFlagHard != 0:
		g.ban(it, k, Hard)
	case flags&gpu.AddonFlagSlow != 0:
		g.ban(it, k, Slow)
	default:
		it.refusals = 0
		if it.state == Trying && it.marked && !it.streakStart.IsZero() && now.Sub(it.streakStart) >= OKAfter {
			it.state, it.fails, it.at = OK, 0, now.Unix()
			g.saveQuiet(k)
		}
	}
}

// Unload says the helper no longer holds the shader's program (its slot was given to another, or its look
// ended and it was let go): a helper lost after this is not the shader's doing.
func (g *Guard) Unload(k Key) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if it := g.items[k]; it != nil {
		it.active = false
	}
}

// HelperLost says the helper was lost (the hook gpu.OnHelperLost; Attach sets it). Every shader that was loaded
// in it or in flight is banned, helper_died; and the second helper lost with shaders in it within DeathWindow
// stops all shaders until the daemon is started again. One lost with none in it is nothing to this.
func (g *Guard) HelperLost() {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	var hit []Key
	for k, it := range g.items {
		if it.active {
			hit = append(hit, k)
		}
	}
	if len(hit) == 0 {
		return
	}
	sort.Slice(hit, func(i, j int) bool { return hit[i].String() < hit[j].String() })
	for _, k := range hit {
		g.banNoSave(g.items[k], k, HelperDied)
	}
	g.saveQuiet(hit[0])
	keep := g.deaths[:0]
	for _, at := range g.deaths {
		if now.Sub(at) < DeathWindow {
			keep = append(keep, at)
		}
	}
	g.deaths = append(keep, now)
	if len(g.deaths) >= DeathsToStop && !g.allOff {
		g.allOff = true
		slog.Warn("shaderguard: the helper was lost twice with add-on shaders in it, no shaders until the next start")
	}
}

// Attach has the gpu package tell HelperLost of each helper it loses, until the returned function takes it
// off. There is one hook for the whole daemon.
func (g *Guard) Attach() (detach func()) {
	gpu.OnHelperLost(func(error) { g.HelperLost() })
	return func() { gpu.OnHelperLost(nil) }
}

// item is the key's entry, made if there is none (mu held).
func (g *Guard) item(k Key) *item {
	it := g.items[k]
	if it == nil {
		it = &item{}
		g.items[k] = it
	}
	return it
}

func (g *Guard) banned(it *item) Decision {
	return Decision{Reason: it.reason, Banned: true}
}

// ban bans the shader for reason and writes it (mu held).
func (g *Guard) ban(it *item, k Key, reason Reason) Decision {
	g.banNoSave(it, k, reason)
	g.saveQuiet(k)
	return g.banned(it)
}

func (g *Guard) banNoSave(it *item, k Key, reason Reason) {
	it.state, it.reason, it.active, it.at = Banned, reason, false, g.now().Unix()
	slog.Warn("shaderguard: shader banned", "key", k, "reason", reason)
}

// saveQuiet writes the file, and says in the log and in Snapshot if it could not. A ban that could not be
// written is still in force in this run, and the marker still on disk makes the next start count it.
func (g *Guard) saveQuiet(k Key) {
	if err := g.save(); err != nil {
		g.storeRetry = g.now().Add(StoreRetry)
		slog.Warn("shaderguard: file not written", "key", k, "err", err)
	}
}

// Entry is what Snapshot says of one shader.
type Entry struct {
	Key     Key
	State   State // empty for a shader only registered
	Reason  Reason
	Fails   int
	Checked bool
	Active  bool
	Last    time.Duration // the latest draw's time
}

// Snapshot is the guard's state, for the diagnosis.
type Snapshot struct {
	Entries []Entry
	// Stopped is whether the shaders are stopped until the next start (two helpers lost).
	Stopped bool
	// PausedUntil, PausedBy: the shaders pause (night, heat) until then; zero when they do not.
	PausedUntil time.Time
	PausedBy    Reason
	// Store is the last error of the file's write, empty when it is well; Load what became of the file at
	// the start, empty when it was read or there was none.
	Store, Load string
}

// Snapshot is a copy: the guard goes on changing.
func (g *Guard) Snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := Snapshot{Stopped: g.allOff, Load: g.loadNote}
	if g.now().Before(g.pausedUntil) {
		s.PausedUntil, s.PausedBy = g.pausedUntil, g.pauseWhy
	}
	if g.storeErr != nil {
		s.Store = g.storeErr.Error()
	}
	for k, it := range g.items {
		s.Entries = append(s.Entries, Entry{Key: k, State: it.state, Reason: it.reason, Fails: it.fails,
			Checked: it.checked, Active: it.active, Last: it.last})
	}
	sort.Slice(s.Entries, func(i, j int) bool { return s.Entries[i].Key.String() < s.Entries[j].Key.String() })
	return s
}

func (e Entry) String() string {
	return fmt.Sprintf("%v %s %s fails=%d", e.Key, e.State, e.Reason, e.Fails)
}
