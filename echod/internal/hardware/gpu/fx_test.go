//go:build linux

package gpu_test

import (
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

// overlay is a frame of two programs, a texture, one item and two lines of numbers, turn being the
// first number of each of the last two: what changes from one frame of an effect that moves to the next.
func overlay(turn float32, gen uint64) *gpu.Overlay {
	item := make([]float32, gpu.FxItemFloats)
	item[0] = turn
	return &gpu.Overlay{
		Frame:    gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }"},
		Programs: []gpu.FxProgram{{Slot: 1, Kind: gpu.FxItems, Src: "vec4 color() { return vec4(0.0); }"}},
		Params:   [][4]float32{{turn, 0, 0, 0}, {1, 2, 3, 4}},
		Textures: []gpu.FxTexture{{Slot: 0, W: 2, H: 2, Smooth: true, Pix: make([]byte, 16), Gen: gen}},
		Items:    []gpu.FxItemSet{{Program: 1, Set: 0, Reads: 1, Items: item}},
		Every:    16 * time.Millisecond,
		For:      1500 * time.Millisecond,
	}
}

// What the helper has is not given again: a program, a texture, the buffers of items and numbers cross
// once, and a frame that moves on is the new numbers in the buffers already there.
func TestFxPresentGivesTheHelperWhatItNeedsOnce(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.FxPresent(nil, overlay(0.25, 1)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 2 {
		t.Errorf("%d programs given, want the frame's and the items'", n)
	}
	if got := log.Ops("fxtexture"); len(got) != 1 || !strings.Contains(got[0], "slot=0 2x2 smooth=1 fd=true") {
		t.Errorf("textures: %q", got)
	}
	if got := log.Ops("fxitems"); len(got) != 1 || !strings.Contains(got[0], "program=1 count=1 reads=1 set=0 fd=true item0=0.25") {
		t.Errorf("items: %q", got)
	}
	if got := log.Ops("fxpresent"); len(got) != 1 ||
		!strings.Contains(got[0], "program=0 n=2 kept=false every=16 for=1500 fd=true p0=0.25") {
		t.Errorf("presents: %q", got)
	}

	if err := d.FxPresent(nil, overlay(0.5, 1)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 2 {
		t.Errorf("%d programs after a second frame, want the same two", n)
	}
	if n := len(log.Ops("fxtexture")); n != 1 {
		t.Errorf("%d textures after a second frame, want the one", n)
	}
	if got := log.Ops("fxitems"); len(got) != 2 || !strings.Contains(got[1], "fd=false item0=0.5") {
		t.Errorf("items: %q, want the new numbers in the buffer the helper has", got)
	}
	if got := log.Ops("fxpresent"); len(got) != 2 || !strings.Contains(got[1], "fd=false p0=0.5") {
		t.Errorf("presents: %q, want the new numbers in the buffer the helper has", got)
	}

	if err := d.FxPresent(nil, overlay(0.5, 2)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxtexture")); n != 2 {
		t.Errorf("%d textures after its pixels changed, want it given again", n)
	}
}

// A kept canvas is said to the helper, so it does not copy it again.
func TestFxPresentSaysTheCanvasIsKept(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := overlay(0, 1)
	o.Kept = true
	if err := d.FxPresent(nil, o); err != nil {
		t.Fatal(err)
	}
	if got := log.Ops("fxpresent"); len(got) != 1 || !strings.Contains(got[0], "kept=true") {
		t.Errorf("presents: %q", got)
	}
}

// A helper that was started again knows nothing: everything the frame names goes to it again.
func TestFxPresentAfterANewHelperGivesItAllAgain(t *testing.T) {
	noRetryWait(t)
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.FxPresent(nil, overlay(0.25, 1)); err != nil {
		t.Fatal(err)
	}
	d.Release(errors.New("test"))
	if err := d.Open(); err != nil {
		t.Fatal(err)
	}
	if err := d.FxPresent(nil, overlay(0.25, 1)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 4 {
		t.Errorf("%d programs given in all, want two to each helper", n)
	}
	if n := len(log.Ops("fxtexture")); n != 2 {
		t.Errorf("%d textures given in all, want one to each helper", n)
	}
	if got := log.Ops("fxpresent"); len(got) != 2 || !strings.Contains(got[1], "fd=true") {
		t.Errorf("presents: %q, want the numbers' buffer given to the new helper", got)
	}
}

// The helper's refusal of a program (its compiler's, say) is an answer that says why, and leaves it running
// for a plain Present.
func TestFxRefusalKeepsTheHelper(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "4x8", RefuseFx: syscall.EINVAL})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	err = d.FxPresent(nil, overlay(0, 1))
	var st *gpu.StatusError
	if !errors.As(err, &st) || !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("FxPresent: %v, want the helper's EINVAL", err)
	}
	if !strings.Contains(err.Error(), "fake compiler complaint") {
		t.Errorf("FxPresent: %v, want what the compiler said", err)
	}
	if err := d.Present(nil); err != nil {
		t.Fatalf("a plain present after the refusal: %v", err)
	}
	if n := len(log.Ops("hello")); n != 1 {
		t.Errorf("%d helpers started, want 1", n)
	}
}

// The tag the display gives a frame goes to the helper in the request's a[6], which counts the frames by
// it; no tag is 0, which counts nothing.
func TestFxPresentGivesTheHelperTheTag(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := overlay(0, 1)
	if err := d.FxPresent(nil, o); err != nil {
		t.Fatal(err)
	}
	o.Tag = 15<<3 | 7
	if err := d.FxPresent(nil, o); err != nil {
		t.Fatal(err)
	}
	got := log.Ops("fxpresent")
	if len(got) != 2 || !strings.HasSuffix(got[0], " tag=0") || !strings.HasSuffix(got[1], " tag=127") {
		t.Errorf("presents: %q, want tag 0 and then 127", got)
	}
}

// What the helper would refuse for its size is refused here, before a request is made.
func TestFxPresentChecksWhatItIsGiven(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "4x8"})
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tooMany := overlay(0, 1)
	tooMany.Params = make([][4]float32, 33)
	badTexture := overlay(0, 1)
	badTexture.Textures[0].Pix = make([]byte, 15)
	badItems := overlay(0, 1)
	badItems.Items[0].Items = make([]float32, gpu.FxItemFloats+1)
	for name, o := range map[string]*gpu.Overlay{"33 numbers": tooMany, "a texture short of pixels": badTexture, "items of a part": badItems, "none": nil} {
		if err := d.FxPresent(nil, o); err == nil {
			t.Errorf("%s were taken", name)
		}
	}
	if n := len(log.Ops("fxpresent")); n != 0 {
		t.Errorf("%d effect presents reached the helper, want none", n)
	}
}
