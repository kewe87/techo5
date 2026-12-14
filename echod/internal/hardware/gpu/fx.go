//go:build linux

package gpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"golang.org/x/sys/unix"
)

// Effects: what techo5-gpu draws over the canvas (the helper's "effects"). The canvas holds the page
// alone and is copied only when the page changes; a frame program (a fragment shader of echod's own)
// is run for every pixel of the panel over it, and items, quads with a program of their own, are laid
// over that, each placed and colored by its program from its own numbers and `since`, the seconds
// since the frame was asked for. A frame can be drawn again by the helper every few milliseconds, with
// no request from here, for an effect that moves by itself.
//
// Everything the helper is given is kept by it until it is replaced, and is sent again here only when
// it changed. A new helper (the old one died) knows nothing, and is given all of it again.

// OP_FX_*, as the helper has them.
const (
	opFxProgram = 11
	opFxTexture = 12
	opFxPresent = 13
	opFxItems   = 15
)

// The kinds of program (OP_FX_PROGRAM's a[1]).
const (
	// FxFrame is a frame's: its source defines vec3 fx(vec2 c), the color of the canvas's pixel c.
	FxFrame = 0
	// FxItems is the items': one source with both halves, the vertex one under #ifdef VERTEX.
	FxItems = 2
)

// The helper's limits.
const (
	fxPrograms = 16
	fxTextures = 10
	fxItemSets = 4
	fxParams   = 32
	// FxItemFloats is the numbers an item has: a0, a1 and a2, four each.
	FxItemFloats = 12
)

// FxProgram is the source of the program in a slot.
type FxProgram struct {
	Slot int
	Kind int
	Src  string
}

// FxTexture is a picture a program reads as t<Slot>: W x H pixels, bytes R, G, B, A.
type FxTexture struct {
	Slot, W, H int
	// Smooth reads it between its texels, else at the nearest.
	Smooth bool
	Pix    []byte
	// Gen changes whenever Pix does; a texture with the Gen the helper has is not sent again.
	Gen uint64
}

// FxItemSet is the items one items program draws in a frame: Count of them, FxItemFloats numbers each.
type FxItemSet struct {
	Program int
	Set     int // which of the helper's four sets of items
	// Reads is the texture slots the program reads, a bit each.
	Reads uint32
	Items []float32
}

// Overlay is what the GPU draws over the canvas in one frame.
type Overlay struct {
	Frame FxProgram
	// Params are the frame program's numbers, p[0] up, four each (at most fxParams). The helper keeps a
	// buffer of them: give the same count every time.
	Params [][4]float32
	// Programs are the others it uses (the items'), each in a slot of its own.
	Programs []FxProgram
	Textures []FxTexture
	Items    []FxItemSet
	// Every, for how long: the helper draws the frame again every Every, up to For after the request or
	// until the next request, with `since` moving on. Zero is once.
	Every, For time.Duration
	// Kept says the canvas is as the last Present or FxPresent left it, so it is not copied again. A
	// helper that no FxPresent has copied the canvas to yet is given it all the same.
	Kept bool
	// Tag, when not 0, has the helper count the frames it shows from now on under that number, and say
	// how they went on stderr (StatsOn). 0 counts nothing.
	Tag uint32
	// Surfaces are add-on looks drawn over the frame, after the ring and the items (fx_surfaces.go): FxPresent
	// shows the frame with them, and says nothing of how each went, FxPresentSurfaces does. Their Every and For
	// are their own; the frame's clock (Every, For above) is the ring's, and is never slowed for them.
	Surfaces []*AddonLook
}

// fxState is what the running helper has been given.
type fxState struct {
	h      *helper
	progs  map[int]string
	texs   map[int]*fxTex
	items  map[int]*fxItems
	params *buffer // the frame program's numbers
	nparam int     // vec4s in params
	canvas bool    // an FxPresent has copied the canvas to this helper
}

type fxTex struct {
	buf  *buffer
	w, h int
	gen  uint64
	have bool
}

type fxItems struct {
	buf *buffer
	n   int // floats
}

// FxPresent shows src (the canvas or the staging picture) with o drawn over it, returning once the
// page flip is done. A helper that was restarted since is given the display again first, and everything
// o names again. The helper's own refusal (a *StatusError, or from before the effects ENOSYS) leaves it
// running, and nothing shown: the caller may Present plainly instead.
func (d *Display) FxPresent(src *image.RGBA, o *Overlay) error {
	if o == nil {
		return errors.New("gpu: no overlay")
	}
	if len(o.Surfaces) > 0 {
		_, err := d.FxPresentSurfaces(src, o)
		return err
	}
	b, err := d.bufferOf(src)
	if err != nil {
		return err
	}
	if err := d.reopen(b); err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	h := running
	if h == nil || d.shown == nil || d.shown.sent != h {
		return ErrNoHelper
	}
	if d.fx.h != h {
		d.freeFx()
		d.fx = fxState{h: h, progs: map[int]string{}, texs: map[int]*fxTex{}, items: map[int]*fxItems{}}
	}
	_, err = d.fxSend(h, o)
	if broken(err) {
		drop(err)
	} else if err == nil {
		d.fx.canvas = true
	}
	return err
}

// freeFx lets go of the buffers the last helper was given.
func (d *Display) freeFx() {
	for _, t := range d.fx.texs {
		t.buf.close()
	}
	for _, it := range d.fx.items {
		it.buf.close()
	}
	if d.fx.params != nil {
		d.fx.params.close()
	}
	d.fx = fxState{}
}

// fxSend gives h what o needs that it does not have, and has it draw the frame (mu held), returning the helper's
// reply to the frame.
func (d *Display) fxSend(h *helper, o *Overlay) (reply, error) {
	for _, p := range append([]FxProgram{o.Frame}, o.Programs...) {
		if err := d.fxProgram(h, p); err != nil {
			return reply{}, err
		}
	}
	for _, t := range o.Textures {
		if err := d.fxTexture(h, t); err != nil {
			return reply{}, err
		}
	}
	for _, s := range o.Items {
		if err := d.fxItemSet(h, s); err != nil {
			return reply{}, err
		}
	}
	// A new helper's canvas is empty, whatever the caller kept: it is copied to it once.
	var flags uint32
	if o.Kept && d.fx.canvas {
		flags |= 1
	}
	// The frame program reads the textures the overlay gives; the items' own are in their Reads.
	var reads uint32
	for _, t := range o.Textures {
		reads |= 1 << t.Slot
	}
	n := len(o.Params)
	if n > fxParams {
		return reply{}, fmt.Errorf("gpu: %d effect parameters, at most %d", n, fxParams)
	}
	var fds []int
	if n > 0 {
		if d.fx.params != nil && d.fx.nparam != n {
			d.fx.params.close()
			d.fx.params = nil
		}
		if d.fx.params == nil {
			b, err := newBuffer("techo5-fx-params", n*16)
			if err != nil {
				return reply{}, err
			}
			d.fx.params, d.fx.nparam = b, n
		}
		for i, v := range o.Params {
			for j, f := range v {
				binary.LittleEndian.PutUint32(d.fx.params.mem[(i*4+j)*4:], math.Float32bits(f))
			}
		}
		fds = d.fx.params.fdFor()
	}
	rep, err := h.call(request{op: opFxPresent, a: [7]uint32{
		flags, uint32(o.Frame.Slot), uint32(n), reads, uint32(o.Every / time.Millisecond), uint32(o.For / time.Millisecond), o.Tag,
	}}, fds)
	if err == nil && fds != nil {
		d.fx.params.given()
	}
	return rep, err
}

// fxProgramSource gives the helper src to compile in slot: it answers with what the compiler said when
// it cannot.
func (d *Display) fxProgram(h *helper, p FxProgram) error {
	if p.Slot < 0 || p.Slot >= fxPrograms {
		return fmt.Errorf("gpu: effect program slot %d", p.Slot)
	}
	if src, ok := d.fx.progs[p.Slot]; ok && src == p.Src {
		return nil
	}
	fd, err := unix.MemfdCreate("techo5-fx-source", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if _, err := unix.Write(fd, []byte(p.Src)); err != nil {
		return err
	}
	r, err := h.call(request{op: opFxProgram, a: [7]uint32{uint32(p.Slot), uint32(p.Kind)}}, []int{fd})
	if err != nil {
		if text := cstring(r.wire.text[:]); text != "" {
			return fmt.Errorf("gpu: effect program %d: %w: %s", p.Slot, err, text)
		}
		return fmt.Errorf("gpu: effect program %d: %w", p.Slot, err)
	}
	d.fx.progs[p.Slot] = p.Src
	return nil
}

// fxTexture gives the helper t's pixels, through a buffer both map, when they are not what it has.
func (d *Display) fxTexture(h *helper, t FxTexture) error {
	if t.Slot < 0 || t.Slot >= fxTextures || t.W <= 0 || t.H <= 0 || len(t.Pix) != t.W*t.H*4 {
		return fmt.Errorf("gpu: effect texture %d: %dx%d with %d bytes", t.Slot, t.W, t.H, len(t.Pix))
	}
	tx := d.fx.texs[t.Slot]
	if tx != nil && (tx.w != t.W || tx.h != t.H) {
		tx.buf.close()
		tx = nil
	}
	if tx == nil {
		b, err := newBuffer("techo5-fx-texture", t.W*t.H*4)
		if err != nil {
			return err
		}
		tx = &fxTex{buf: b, w: t.W, h: t.H}
		d.fx.texs[t.Slot] = tx
	}
	if tx.have && tx.gen == t.Gen {
		return nil
	}
	copy(tx.buf.mem, t.Pix)
	var smooth uint32
	if t.Smooth {
		smooth = 1
	}
	fds := tx.buf.fdFor()
	if _, err := h.call(request{op: opFxTexture, a: [7]uint32{uint32(t.Slot), uint32(t.W), uint32(t.H), smooth}}, fds); err != nil {
		return fmt.Errorf("gpu: effect texture %d: %w", t.Slot, err)
	}
	if fds != nil {
		tx.buf.given()
	}
	tx.gen, tx.have = t.Gen, true
	return nil
}

// fxItemSet gives the helper s's items, in a buffer both map that is written in place.
func (d *Display) fxItemSet(h *helper, s FxItemSet) error {
	if s.Set < 0 || s.Set >= fxItemSets || s.Program < 0 || s.Program >= fxPrograms || len(s.Items)%FxItemFloats != 0 {
		return fmt.Errorf("gpu: effect items: set %d, program %d, %d numbers", s.Set, s.Program, len(s.Items))
	}
	count := len(s.Items) / FxItemFloats
	var fds []int
	if count > 0 {
		it := d.fx.items[s.Set]
		if it != nil && it.n != len(s.Items) {
			it.buf.close()
			it = nil
		}
		if it == nil {
			b, err := newBuffer("techo5-fx-items", len(s.Items)*4)
			if err != nil {
				return err
			}
			it = &fxItems{buf: b, n: len(s.Items)}
			d.fx.items[s.Set] = it
		}
		for i, v := range s.Items {
			binary.LittleEndian.PutUint32(it.buf.mem[i*4:], math.Float32bits(v))
		}
		fds = it.buf.fdFor()
		var has uint32
		if fds != nil {
			has = 1
		}
		if _, err := h.call(request{op: opFxItems, a: [7]uint32{uint32(s.Program), uint32(count), 0, s.Reads, uint32(s.Set), has}}, fds); err != nil {
			return fmt.Errorf("gpu: effect items: %w", err)
		}
		if fds != nil {
			it.buf.given()
		}
		return nil
	}
	_, err := h.call(request{op: opFxItems, a: [7]uint32{uint32(s.Program), 0, 0, s.Reads, uint32(s.Set), 0}}, nil)
	return err
}
