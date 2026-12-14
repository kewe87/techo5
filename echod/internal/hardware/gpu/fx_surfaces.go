//go:build linux

package gpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"syscall"
	"time"
)

// Add-on surfaces: up to SurfaceMax small add-on looks (AddonLook, as FxAddonPresent draws one) drawn together over
// a frame that is not theirs, whatever the frame is: a frame with a ring of echod's own (Overlay.Surfaces, FxPresent)
// or the canvas alone (PresentSurfaces). Rain beside the temperature while the ring stands small in a corner.
//
// They are given to the helper like items: one request each, for the next frame, and the frame's own request
// draws them. A helper from before them answers its ENOSYS to the first request, once: it is found out then and the
// calls say ErrNoSurfaces and show nothing, so that the caller shows a frame without them (a still picture drawn on
// the canvas); SurfacesSupported says it without drawing anything. With no surface given, no request of theirs is
// made and the frame is the one it always was, byte for byte.
//
// What the helper holds them to, beyond what it holds one look to (see AddonLook):
//
//   - at most SurfaceMax, none of them overlapping (edges may touch), SurfacePixelsMax pixels together;
//   - the program of each is held to the meter as before, its own draws; all the surfaces of one frame together are
//     held to SurfaceBudget of draws: when it is used up the rest are left out of the frame, in turns (the one left
//     out longest first), and the result says which (SurfaceSkipped). A surface left out is not drawn at all, and what
//     is under it shows: it never shows a picture of an earlier frame, and never half a one. The ring and the items
//     are drawn first and whole, and no surface slows them;
//   - the frame is drawn again by the helper for the surfaces that move, as for a look: each one's Every (33 ms at
//     least), for up to its For (300 ms at most) after the request, whichever clock the frame has (a ring's, where
//     there is one, is never slowed for them). A surface whose time is over is no longer drawn by those redraws: a
//     ring's frame goes on without it, the canvas alone stays as the last redraw left it;
//   - a program the meter lets go (AddonFlags) takes its surface out of the frame and nothing else, and a request for
//     it is refused with an *AddonLetGoError for that surface alone.
//
// Each surface has a result of its own (SurfaceResult), and an error of its own: a surface the helper refuses does not
// stop the others or the frame, which is shown with those that were taken. The meter's word of a program
// and the draw's time are those of the frame the call drew, not of the redraws by itself after it: what
// a redraw finds is told at the next request (a program let go is refused then, and its Last says how long it took).

const opFxSurface = 17

// What the helper holds surfaces to (SURF_* in tools/gpu/techo5-gpu.c, which a test holds these to).
const (
	// SurfaceMax is how many surfaces a frame has, SurfacePixelsMax the pixels their rectangles cover together.
	SurfaceMax       = 3
	SurfacePixelsMax = 360000
	// SurfaceBudget is the time the draws of one frame's surfaces may take together, before the rest are left out;
	// a program's first draw is not counted, as the meter does not.
	SurfaceBudget = 8 * time.Millisecond

	surfaceClear = 0x100 // OP_FX_SURFACE's a[0]: drop the surfaces given and not yet drawn
)

// ErrNoSurfaces is a helper from before surfaces: nothing was drawn, and the caller shows its frame without them.
var ErrNoSurfaces = errors.New("gpu: the helper cannot draw surfaces")

// ErrSurfaceSet is in every refusal of a set of surfaces made here, before anything is sent: the helper is as it was.
var ErrSurfaceSet = errors.New("gpu: the surfaces are refused before anything is sent")

// The reasons a set of surfaces is refused here, before anything is sent (the helper refuses the same, one request at
// a time).
var (
	ErrSurfaceCount   = errors.New("gpu: too many surfaces")
	ErrSurfaceOverlap = errors.New("gpu: surfaces overlap")
	ErrSurfacePixels  = errors.New("gpu: surfaces cover too many pixels")
	ErrSurfaceProgram = errors.New("gpu: two surfaces ask for different things in one program slot or picture slot")
)

// ErrSurfaceGone is the error of a surface whose program the helper no longer had when it drew the frame.
var ErrSurfaceGone = errors.New("gpu: the helper no longer had the surface's program when it drew the frame")

// SurfaceState is what the helper did with a surface in the frame it drew.
type SurfaceState uint8

const (
	// SurfaceDrawn: it is in the frame.
	SurfaceDrawn SurfaceState = iota
	// SurfaceSkipped: it was left out, the frame's surfaces having used the budget; what is under it shows.
	SurfaceSkipped
	// SurfaceGone: it was left out, its program being gone (let go, or taken away).
	SurfaceGone
	// SurfaceNone: it was not given (the helper refused it, see SurfaceResult.Err), so it is not in the frame.
	SurfaceNone
)

func (s SurfaceState) String() string {
	switch s {
	case SurfaceDrawn:
		return "drawn"
	case SurfaceSkipped:
		return "skipped"
	case SurfaceGone:
		return "gone"
	case SurfaceNone:
		return "none"
	}
	return fmt.Sprintf("state %d", uint8(s))
}

// SurfaceResult is what became of one surface of a frame, the same position as in the call's surfaces. Drawn is what the
// shader guard reads, as for one look: Every and For as the helper put them, Last how long this surface's draw took in
// the frame (its program's latest when it was left out), Flags what the program's meter has seen, which are not 0 once
// it let the program go (the surface was drawn, and the program is no longer in the helper). Err is the helper's
// refusal of this surface or why it is not in the frame: an *AddonLetGoError for a program the meter had let go, a
// *StatusError for any other refusal (with a compiler's complaint in the text for a program), ErrSurfaceGone.
type SurfaceResult struct {
	Drawn AddonDrawn
	State SurfaceState
	// Left is how many of the frame's redraws by itself left this surface out for the budget, since the last frame
	// that was asked for told of it.
	Left int
	Err  error
}

// check says what the helper would refuse of the surfaces s on a canvas of cw x ch, as a set.
func checkSurfaces(cw, ch int, s []*AddonLook) error {
	if len(s) > SurfaceMax {
		return fmt.Errorf("%w: %d, at most %d", ErrSurfaceCount, len(s), SurfaceMax)
	}
	pixels := 0
	srcs := map[int]string{}
	texs := map[int]FxTexture{}
	for i, a := range s {
		if a == nil {
			return fmt.Errorf("gpu: surface %d is nil", i)
		}
		if err := a.check(cw, ch); err != nil {
			return fmt.Errorf("surface %d: %w", i, err)
		}
		for j := 0; j < i; j++ {
			if a.Rect.Overlaps(s[j].Rect) {
				return fmt.Errorf("%w: %v and %v", ErrSurfaceOverlap, s[j].Rect, a.Rect)
			}
		}
		pixels += a.Rect.Dx() * a.Rect.Dy()
		if src, ok := srcs[a.Program.Slot]; ok && src != a.Program.Src {
			return fmt.Errorf("%w: program slot %d", ErrSurfaceProgram, a.Program.Slot)
		}
		srcs[a.Program.Slot] = a.Program.Src
		for _, t := range a.Textures {
			if o, ok := texs[t.Slot]; ok && (o.W != t.W || o.H != t.H || o.Gen != t.Gen || o.Smooth != t.Smooth) {
				return fmt.Errorf("%w: picture slot %d", ErrSurfaceProgram, t.Slot)
			}
			texs[t.Slot] = t
		}
	}
	if pixels > SurfacePixelsMax {
		return fmt.Errorf("%w: %d, at most %d", ErrSurfacePixels, pixels, SurfacePixelsMax)
	}
	return nil
}

// surfaces is what the running helper has said of surfaces, as addonState keeps it.
const (
	surfUnknown = iota
	surfYes
	surfNo
)

// SurfacesSupported says whether the helper can draw surfaces, asking it the first time (a helper from before them says
// ENOSYS). Nothing is drawn. The error is the helper's being gone.
func (d *Display) SurfacesSupported() (bool, error) {
	if err := d.reopen(nil); err != nil {
		return false, err
	}
	mu.Lock()
	defer mu.Unlock()
	h := running
	if h == nil || d.shown == nil || d.shown.sent != h {
		return false, ErrNoHelper
	}
	d.takeAddon(h)
	ok, err := d.surfaceCaps(h)
	if broken(err) {
		drop(err)
	}
	return ok, err
}

// takeAddon makes the display's add-on state h's (mu held): a new helper has been given nothing.
func (d *Display) takeAddon(h *helper) {
	if d.fx.h != h {
		d.freeFx()
		d.fx = fxState{h: h, progs: map[int]string{}, texs: map[int]*fxTex{}, items: map[int]*fxItems{}}
	}
	if d.addon.h != h {
		d.addon.free()
		d.addon.h = h
	}
}

// surfaceCaps is whether h draws surfaces (mu held). The question is a request to drop what was given for the next
// frame, which is nothing, and which a helper from before surfaces answers with ENOSYS.
func (d *Display) surfaceCaps(h *helper) (bool, error) {
	switch d.addon.surf {
	case surfYes:
		return true, nil
	case surfNo:
		return false, nil
	}
	_, err := h.call(request{op: opFxSurface, a: [7]uint32{surfaceClear}}, nil)
	switch {
	case err == nil:
		d.addon.surf = surfYes
		return true, nil
	case errors.Is(err, syscall.ENOSYS):
		d.addon.surf = surfNo
		return false, nil
	}
	return false, err
}

// PresentSurfaces shows src (the canvas or the staging picture) with the surfaces s drawn over it, returning once the
// page flip is done: the canvas alone, as Present, and them. With no surface it is Present. The result of each surface
// is in the same position as it is in s, and its error is its own (see SurfaceResult); the error returned is the
// frame's: a *StatusError of the helper's refusal (it stays, and nothing is shown), ErrNoSurfaces for a helper from
// before surfaces, a refusal of the set here (ErrSurfaceCount, ErrSurfaceOverlap, ErrSurfacePixels, or what AddonLook
// says of one) which sends nothing.
func (d *Display) PresentSurfaces(src *image.RGBA, s []*AddonLook) ([]SurfaceResult, error) {
	if len(s) == 0 {
		return nil, d.Present(src)
	}
	return d.withSurfaces(src, s, func(h *helper) (reply, error) {
		return h.call(request{op: opPresent}, nil)
	})
}

// FxPresentSurfaces is FxPresent with o.Surfaces drawn over its frame, after the ring and the items; the results are as
// PresentSurfaces'. With none in o.Surfaces it is FxPresent.
func (d *Display) FxPresentSurfaces(src *image.RGBA, o *Overlay) ([]SurfaceResult, error) {
	if o == nil {
		return nil, errors.New("gpu: no overlay")
	}
	if len(o.Surfaces) == 0 {
		return nil, d.FxPresent(src, o)
	}
	return d.withSurfaces(src, o.Surfaces, func(h *helper) (reply, error) {
		rep, err := d.fxSend(h, o)
		if err == nil {
			d.fx.canvas = true
		}
		return rep, err
	})
}

// withSurfaces gives the helper s, then has frame draw the frame that draws them, and reads what the frame says of each
// (mu is not held by the caller; frame is called with it held).
func (d *Display) withSurfaces(src *image.RGBA, s []*AddonLook, frame func(h *helper) (reply, error)) ([]SurfaceResult, error) {
	if err := checkSurfaces(d.w, d.h, s); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSurfaceSet, err)
	}
	b, err := d.bufferOf(src)
	if err != nil {
		return nil, err
	}
	if err := d.reopen(b); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	h := running
	if h == nil || d.shown == nil || d.shown.sent != h {
		return nil, ErrNoHelper
	}
	d.takeAddon(h)
	ok, err := d.surfaceCaps(h)
	if err != nil {
		if broken(err) {
			drop(err)
		}
		return nil, err
	}
	if !ok {
		return nil, ErrNoSurfaces
	}
	res, err := d.surfaceSend(h, s)
	if err == nil {
		var rep reply
		if rep, err = frame(h); err == nil {
			d.surfaceRead(rep, s, res)
			return res, nil
		}
	}
	if broken(err) {
		drop(err)
	} else {
		// What was given for a frame that was not drawn is not for the next one.
		h.call(request{op: opFxSurface, a: [7]uint32{surfaceClear}}, nil)
	}
	return res, err
}

// surfaceSend gives h what s need that it does not have, and each surface itself (mu held). An error is the helper's
// being unusable; a surface the helper refuses has it in its result and is not in the frame.
func (d *Display) surfaceSend(h *helper, s []*AddonLook) ([]SurfaceResult, error) {
	res := make([]SurfaceResult, len(s))
	for i, a := range s {
		r := &res[i]
		r.State = SurfaceNone
		err := d.fxProgram(h, a.Program)
		var reads uint32
		for _, t := range a.Textures {
			if err == nil {
				err = d.fxTexture(h, t)
			}
			reads |= 1 << t.Slot
		}
		if err != nil {
			if broken(err) {
				return res, err
			}
			r.Err = err
			continue
		}
		buf := d.addon.sbuf[i]
		if buf == nil {
			if buf, err = newBuffer("techo5-surface-numbers", addonFloats*4); err != nil {
				return res, err
			}
			d.addon.sbuf[i] = buf
		}
		a.numbers(buf.mem)
		fds := buf.fdFor()
		rc := a.Rect
		rep, err := h.call(request{op: opFxSurface, a: [7]uint32{
			uint32(i), uint32(a.Program.Slot),
			uint32(rc.Min.X) | uint32(rc.Min.Y)<<16, uint32(rc.Max.X) | uint32(rc.Max.Y)<<16,
			uint32(a.Every / time.Millisecond), uint32(a.For / time.Millisecond), reads,
		}}, fds)
		if err != nil {
			var st *StatusError
			if !errors.As(err, &st) {
				return res, err
			}
			if errors.Is(st.Errno, syscall.ECANCELED) {
				// Let go: the helper no longer has the source, so it is sent again if the program comes back.
				delete(d.fx.progs, a.Program.Slot)
				r.Err = &AddonLetGoError{
					Slot: a.Program.Slot, Flags: AddonFlags(rep.wire.a[2] & addonFlagMask),
					Last: time.Duration(rep.wire.a[2]>>addonLastShift) * time.Microsecond, Status: st,
				}
				continue
			}
			r.Err = err
			continue
		}
		if fds != nil {
			buf.given()
		}
		r.State = SurfaceDrawn
		r.Drawn.Every = time.Duration(rep.wire.a[0]) * time.Millisecond
		r.Drawn.For = time.Duration(rep.wire.a[1]) * time.Millisecond
	}
	return res, nil
}

// surfaceRead takes what the frame's reply says of each surface (mu held): two words each in its text, the helper's.
func (d *Display) surfaceRead(rep reply, s []*AddonLook, res []SurfaceResult) {
	for i := range s {
		r := &res[i]
		if r.Err != nil {
			continue
		}
		w0 := binary.LittleEndian.Uint32(rep.wire.text[i*8:])
		w1 := binary.LittleEndian.Uint32(rep.wire.text[i*8+4:])
		r.State = SurfaceState(w1 & 0xff)
		r.Left = int(w1 >> 8)
		r.Drawn.Flags = AddonFlags(w0 & addonFlagMask)
		r.Drawn.Last = time.Duration(w0>>addonLastShift) * time.Microsecond
		if r.Drawn.Flags.Unloaded() {
			delete(d.fx.progs, s[i].Program.Slot) // let go by this very frame
		}
		if r.State == SurfaceGone {
			delete(d.fx.progs, s[i].Program.Slot)
			r.Err = ErrSurfaceGone
		}
	}
}
