//go:build linux

package gpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"time"
)

// Add-on looks: a drawing program an add-on gave (its shader, pkg/addonapi's turn3), run by the helper over
// a rectangle of the canvas. The helper holds it to far more than this does: its source is checked again,
// it has a head, a tail, a quad and a scissor of the helper's own, it is given no canvas, and every field of
// the request below is held to its range there. What is checked here is what the helper would refuse, so
// that a bug on this side shows as an error here and not as a frame that is not drawn.
//
// Nothing in the daemon gives this an add-on's source yet (the part that measures a program and guards
// against a slow one is not there): FxAddonPresent has no caller outside tests, and a test says so.
//
// The helper keeps what it was given until it is replaced, as for FxPresent: a program is sent when its
// text changes, a picture when its Gen does, the numbers in a buffer both map, once. A new helper is
// given all of it again.

const opFxAddon = 16

// FxAddon is the kind (FxProgram.Kind) of an add-on's program: its source defines vec4 shade(vec2 p), and
// the helper's head and tail do the rest.
const FxAddon = 3

// The helper's limits on an add-on's look, which it holds each request to itself.
const (
	// AddonSlot0 is the first of the AddonSlots program slots an add-on's programs go in; the effects of
	// echod's own use those below it.
	AddonSlot0 = 12
	AddonSlots = fxPrograms - AddonSlot0
	// AddonTex0 is the first of the AddonTexs texture slots an add-on's pictures go in, which its program
	// reads as t0 to t3; each picture is at most AddonTexSide on a side, and all of them together at
	// most AddonTexBytes.
	AddonTex0     = 6
	AddonTexs     = 4
	AddonTexSide  = 1024
	AddonTexBytes = 6 << 20
	// AddonSrcMax is the most bytes of an add-on's program, AddonSideMax the most pixels a side of its
	// rectangle may be.
	AddonSrcMax  = 8 << 10
	AddonSideMax = 600
	// AddonEveryMin and AddonForMax are what the helper puts Every and For in: it draws a look again no
	// oftener than every AddonEveryMin, and for no longer than AddonForMax after a request.
	AddonEveryMin = 33 * time.Millisecond
	AddonForMax   = 300 * time.Millisecond
	// AddonBands and AddonParams are how many numbers of each a program is given (bands[] and prm0 to
	// prm3); AddonAgeMax is where seconds stop counting (time begins again, the two ages stay).
	AddonBands  = 18
	AddonParams = 16
	AddonAgeMax = 3600
	// AddonParam is the most a param may be, either way.
	AddonParam = 1000
)

// The numbers' buffer, in floats: time, level, phase, fade; sinceBeat, sinceFlash and two that are 0; the
// bands and two that are 0; the params. The helper's struct addon_in.
const (
	addonFloats = 8 + AddonBands + 2 + AddonParams
	addonBands  = 8
	addonParams = addonBands + AddonBands + 2
)

// AddonLook is one frame of an add-on's look: the program, the pictures it reads, where it is drawn and the
// numbers it is given.
type AddonLook struct {
	// Program is the add-on's source (Kind FxAddon), in a slot from AddonSlot0.
	Program FxProgram
	// Textures are the pictures t0 to t3 read, in the slots from AddonTex0 up: t0 is slot AddonTex0.
	Textures []FxTexture
	// Rect is where it is drawn, in canvas pixels: inside the canvas, and at most AddonSideMax a side.
	Rect image.Rectangle
	// Time is the seconds since the phase began, in 0 to AddonAgeMax; SinceBeat and SinceFlash the seconds
	// since the look's beat and flash, in 0 to AddonAgeMax (AddonAgeMax for none lately). The helper goes
	// on counting all three while it draws the look again by itself.
	Time, SinceBeat, SinceFlash float64
	// Level, Fade are 0 to 1: how loud the voice is, and how much of the look shows (it is drawn at this
	// fraction of its own color and alpha).
	Level, Fade float64
	// Phase is 0 listening, 1 thinking, 2 replying, 3 done, 4 failed.
	Phase int
	// Bands are bands[] of the program, 0 to 1 each; Params are prm0 to prm3, each in -AddonParam to
	// AddonParam.
	Bands  [AddonBands]float64
	Params [AddonParams]float64
	// Every, For: the helper draws the look again every Every (at least AddonEveryMin), for up to For
	// (at most AddonForMax) after this request or until the next one. Zero Every is once.
	Every, For time.Duration
	// Kept says the canvas is as the last present left it, as for Overlay. A helper that has none yet is
	// given it all the same, by the helper itself.
	Kept bool
}

// AddonDrawn is what the helper drew a look with: Every and For as it clamped them.
type AddonDrawn struct{ Every, For time.Duration }

// addonState is what the running helper has been given for add-on looks, beside d.fx's programs and
// pictures, which it shares.
type addonState struct {
	h   *helper
	buf *buffer // the numbers
}

func (a *addonState) free() {
	if a.buf != nil {
		a.buf.close()
	}
	*a = addonState{}
}

// check says what the helper would refuse of a look drawn on a canvas of cw x ch.
func (a *AddonLook) check(cw, ch int) error {
	p := a.Program
	switch {
	case p.Kind != FxAddon:
		return fmt.Errorf("gpu: an add-on's look wants a program of kind %d, not %d", FxAddon, p.Kind)
	case p.Slot < AddonSlot0 || p.Slot >= fxPrograms:
		return fmt.Errorf("gpu: an add-on's program goes in slot %d to %d, not %d", AddonSlot0, fxPrograms-1, p.Slot)
	case len(p.Src) == 0 || len(p.Src) > AddonSrcMax:
		return fmt.Errorf("gpu: an add-on's program is 1 to %d bytes, not %d", AddonSrcMax, len(p.Src))
	}
	r := a.Rect
	if r.Empty() || r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > cw || r.Max.Y > ch || r.Dx() > AddonSideMax || r.Dy() > AddonSideMax {
		return fmt.Errorf("gpu: an add-on's look is drawn in a rectangle inside the %dx%d canvas of at most %d a side, not %v", cw, ch, AddonSideMax, r)
	}
	if len(a.Textures) > AddonTexs {
		return fmt.Errorf("gpu: an add-on's look reads at most %d pictures, not %d", AddonTexs, len(a.Textures))
	}
	var bytes int
	var seen uint32
	for _, t := range a.Textures {
		switch {
		case t.Slot < AddonTex0 || t.Slot >= AddonTex0+AddonTexs:
			return fmt.Errorf("gpu: an add-on's pictures go in slots %d to %d, not %d", AddonTex0, AddonTex0+AddonTexs-1, t.Slot)
		case seen&(1<<t.Slot) != 0:
			return fmt.Errorf("gpu: an add-on's picture slot %d is given twice", t.Slot)
		case t.W <= 0 || t.H <= 0 || t.W > AddonTexSide || t.H > AddonTexSide:
			return fmt.Errorf("gpu: an add-on's picture is 1 to %d on a side, not %dx%d", AddonTexSide, t.W, t.H)
		}
		seen |= 1 << t.Slot
		bytes += t.W * t.H * 4
	}
	if bytes > AddonTexBytes {
		return fmt.Errorf("gpu: an add-on's pictures are %d bytes, at most %d", bytes, AddonTexBytes)
	}
	if a.Phase < 0 || a.Phase > 4 {
		return fmt.Errorf("gpu: an add-on's phase is 0 to 4, not %d", a.Phase)
	}
	in := func(name string, v, lo, hi float64) error {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
			return fmt.Errorf("gpu: an add-on's %s is %g to %g, not %v", name, lo, hi, v)
		}
		return nil
	}
	for _, c := range []struct {
		name string
		v    float64
		hi   float64
	}{{"time", a.Time, AddonAgeMax}, {"sinceBeat", a.SinceBeat, AddonAgeMax}, {"sinceFlash", a.SinceFlash, AddonAgeMax}, {"level", a.Level, 1}, {"fade", a.Fade, 1}} {
		if err := in(c.name, c.v, 0, c.hi); err != nil {
			return err
		}
	}
	for i, v := range a.Bands {
		if err := in(fmt.Sprintf("band %d", i), v, 0, 1); err != nil {
			return err
		}
	}
	for i, v := range a.Params {
		if err := in(fmt.Sprintf("param %d", i), v, -AddonParam, AddonParam); err != nil {
			return err
		}
	}
	if a.Every < 0 || a.For < 0 {
		return errors.New("gpu: an add-on's every and for are not negative")
	}
	return nil
}

// numbers writes a's numbers where the helper reads them.
func (a *AddonLook) numbers(mem []byte) {
	put := func(i int, v float64) { binary.LittleEndian.PutUint32(mem[i*4:], math.Float32bits(float32(v))) }
	for i := 0; i < addonFloats; i++ {
		put(i, 0)
	}
	put(0, a.Time)
	put(1, a.Level)
	put(2, float64(a.Phase))
	put(3, a.Fade)
	put(4, a.SinceBeat)
	put(5, a.SinceFlash)
	for i, v := range a.Bands {
		put(addonBands+i, v)
	}
	for i, v := range a.Params {
		put(addonParams+i, v)
	}
}

// FxAddonPresent shows src (the canvas or the staging picture) with an add-on's look drawn over a rectangle
// of it, returning once the page flip is done. Whatever the helper needs that it does not have (a new helper
// has nothing) is given first. The helper's own refusal (a *StatusError, with what the compiler said for
// a program) leaves it running and nothing shown: the caller may Present plainly instead.
func (d *Display) FxAddonPresent(src *image.RGBA, a *AddonLook) (AddonDrawn, error) {
	if a == nil {
		return AddonDrawn{}, errors.New("gpu: no look")
	}
	if err := a.check(d.w, d.h); err != nil {
		return AddonDrawn{}, err
	}
	b, err := d.bufferOf(src)
	if err != nil {
		return AddonDrawn{}, err
	}
	if err := d.reopen(b); err != nil {
		return AddonDrawn{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	h := running
	if h == nil || d.shown == nil || d.shown.sent != h {
		return AddonDrawn{}, ErrNoHelper
	}
	if d.fx.h != h {
		d.freeFx()
		d.fx = fxState{h: h, progs: map[int]string{}, texs: map[int]*fxTex{}, items: map[int]*fxItems{}}
	}
	if d.addon.h != h {
		d.addon.free()
		d.addon.h = h
	}
	drawn, err := d.addonSend(h, a)
	if broken(err) {
		drop(err)
	}
	return drawn, err
}

// addonSend gives h what a needs that it does not have, and has it draw the look (mu held).
func (d *Display) addonSend(h *helper, a *AddonLook) (AddonDrawn, error) {
	if err := d.fxProgram(h, a.Program); err != nil {
		return AddonDrawn{}, err
	}
	var reads uint32
	for _, t := range a.Textures {
		if err := d.fxTexture(h, t); err != nil {
			return AddonDrawn{}, err
		}
		reads |= 1 << t.Slot
	}
	if d.addon.buf == nil {
		buf, err := newBuffer("techo5-addon-numbers", addonFloats*4)
		if err != nil {
			return AddonDrawn{}, err
		}
		d.addon.buf = buf
	}
	a.numbers(d.addon.buf.mem)
	fds := d.addon.buf.fdFor()
	var flags uint32
	if a.Kept {
		flags |= 1
	}
	r := a.Rect
	rep, err := h.call(request{op: opFxAddon, a: [7]uint32{
		flags, uint32(a.Program.Slot),
		uint32(r.Min.X) | uint32(r.Min.Y)<<16, uint32(r.Max.X) | uint32(r.Max.Y)<<16,
		uint32(a.Every / time.Millisecond), uint32(a.For / time.Millisecond), reads,
	}}, fds)
	if err != nil {
		return AddonDrawn{}, err
	}
	if fds != nil {
		d.addon.buf.given()
	}
	return AddonDrawn{Every: time.Duration(rep.wire.a[0]) * time.Millisecond, For: time.Duration(rep.wire.a[1]) * time.Millisecond}, nil
}
