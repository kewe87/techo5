//go:build !dot && !spot

package display

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addonhost"
	"github.com/HuskerMinion/techo5/echod/internal/feature/shaderguard"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

const dockTestSource = "vec4 shade(vec2 p) { return vec4(fade * (1.0 - dock)); }"

// useDockLook has the look of a shaderRig chosen as the turn screen, with a header and a dock, its program checked.
func useDockLook(t *testing.T, head *addonapi.TurnHeader, dock *addonapi.TurnDock, words bool) *shaderRig {
	t.Helper()
	k := newShaderRig(t)
	k.v.pack.Header, k.v.pack.Dock = head, dock
	if !words {
		k.v.pack.Words = &addonapi.TurnWords{None: true}
	}
	k.v.gen = 1
	k.v.shaders["ring"] = turnShaderView{source: addonapi.DeviceShader(dockTestSource), docks: true}
	h := useTurnHost(t, addonapi.TurnAbove)
	h.styles = []addonhost.TurnStyle{{ID: "orbit", Name: "Orbit"}}
	h.frames.Pack = k.v.pack
	addonTurn.mu.Lock()
	addonTurn.packs = map[string]*turnPackView{"orbit": k.v}
	addonTurn.mu.Unlock()
	if err := config.Set().Screen().TurnStyle(shaderTestStyle); err != nil {
		t.Fatal(err)
	}
	fxOverlayBegin(true)
	t.Cleanup(func() { fxOverlayBegin(false) })
	k.check()
	if got := turnStyleValue(); got != shaderTestStyle {
		t.Fatalf("the turn screen is %q", got)
	}
	return k
}

func TestDockSquareGoesFromTheMiddleToTheCorner(t *testing.T) {
	mid, corner := image.Rect(408, 168, 872, 632), image.Rect(40, 692, 128, 780)
	if dockSquare(mid, corner, 0) != mid || dockSquare(mid, corner, 1) != corner {
		t.Error("it does not begin and end where the look is")
	}
	last := mid
	for k := 0.01; k < 1; k += 0.01 {
		b := dockSquare(mid, corner, k)
		if b.Dx() != b.Dy() || b.Dx() > last.Dx() || b.Min.X > last.Min.X+1 || !b.In(image.Rect(0, 0, 1280, 800)) {
			t.Fatalf("at %.2f %v after %v", k, b, last)
		}
		last = b
	}
}

// dockTalk is a talk with a page in frames drawn as the display draws them.
type dockTalk struct {
	*dockFrames
	k     *shaderRig
	o     *gpu.Overlay
	look  *gpu.AddonLook // the program's surface, nil in a frame without
	state string
}

func newDockTalk(t *testing.T, k *shaderRig) *dockTalk {
	t.Helper()
	t.Cleanup(func() { dockHolds.Store(false) })
	f := &dockFrames{t: t, d: &Display{poke: make(chan struct{}, 1), r: k.r}, now: k.now, heard: dockAsk}
	return &dockTalk{dockFrames: f, k: k}
}

func (h *dockTalk) step(dt time.Duration) scene {
	h.t.Helper()
	fxOverlayBegin(true)
	h.k.g.begin(h.k.r.dst)
	s := h.frame(dt)
	h.k.now = h.now
	h.k.r.draw(s)
	h.o, h.look, h.state = fxOverlayTake(), nil, h.dockFrames.state()
	program := h.k.g.present()
	h.k.dev.present()
	if program {
		h.look = h.k.dev.looks[len(h.k.dev.looks)-1][0]
	}
	return s
}

func TestAnAddonsLookGoesIntoTheCornerAndRests(t *testing.T) {
	k := useDockLook(t, &addonapi.TurnHeader{Title: "ORBIT", Phase: true, Rules: true}, &addonapi.TurnDock{Rest: "still"}, false)
	useCommandKeep(t)
	h := newDockTalk(t, k)
	const dt = 40 * time.Millisecond
	h.voice(voice.State{Phase: "listening"})
	h.step(dt)
	mid, corner := packSquare(k.r.jarvisBand("")), k.r.dockCorner()
	if h.state != dockFull || h.look == nil || h.look.Rect != mid || h.look.Params[14] != 0 || h.look.Params[15] != 1 || h.look.Fade != 1 {
		t.Fatalf("listening: %s, %+v", h.state, h.look)
	}
	if h.o == nil || h.o.Frame.Slot != dockSlot || h.o.Params[6][2] != 1 || h.o.Params[7][3] == 0 {
		t.Fatalf("the header is not the GPU's: %+v", h.o)
	}
	dockKinds[0].arm(h.dockFrames)
	for range 20 {
		h.step(dt)
	}
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Sunny.", Audio: true})
	last, frames := h.look, 0
	for range 60 {
		h.step(dt)
		if h.look == nil || h.o == nil {
			t.Fatalf("%s: nothing is drawn", h.state)
		}
		if h.look.Rect.Dx() > last.Rect.Dx() || h.look.Params[14] < last.Params[14] {
			t.Fatalf("back on its way: %v after %v", h.look.Rect, last.Rect)
		}
		if h.look.Rect != last.Rect {
			frames++
		}
		last = h.look
	}
	if h.state != dockDocked || last.Rect != corner || last.Params[14] < 0.98 || last.Fade != 1 || frames < 5 {
		t.Fatalf("docked: %s at %v (dock %.3f) after %d steps", h.state, last.Rect, last.Params[14], frames)
	}
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Sunny."})
	var blends int
	for range 100 {
		h.step(dt)
		if h.state == dockStanding {
			break
		}
		if r := h.o.Params[6][3]; r > 0 && r < 1 {
			blends++
			if h.look == nil || math.Abs(h.look.Fade+float64(r)-1) > 1e-6 {
				t.Fatalf("the program and its still do not add up: %v and %v", h.look, r)
			}
		}
	}
	if h.state != dockStanding || blends < 3 {
		t.Fatalf("after the talk: %s, %d frames of both", h.state, blends)
	}
	h.step(dt)
	if h.look != nil || h.o != nil || k.r.restSeenAt() != corner {
		t.Errorf("at rest: %v, %v, the still at %v", h.look, h.o, k.r.restSeenAt())
	}
	if c := k.r.dst.RGBAAt((corner.Min.X+corner.Max.X)/2, (corner.Min.Y+corner.Max.Y)/2); c != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("the still is not in the corner: %v", c)
	}
	// The next talk grows out of it.
	h.step(dockFollow)
	h.voice(voice.State{Phase: "listening"})
	h.step(dt)
	if h.look == nil && h.o == nil || h.state == dockFull {
		t.Errorf("a new talk begins in the middle: %s", h.state)
	}
	for range 60 {
		h.step(dt)
	}
	if h.state != dockFull || h.look == nil || h.look.Rect != mid || h.look.Fade != 1 {
		t.Errorf("the new talk: %s, %+v", h.state, h.look)
	}
}

// A program that may not be drawn any more in the middle of it: the frames are drawn at once where it was, and the
// turn and the page are from the next frame what they are for any look.
func TestAnAddonsDockEndsWithItsProgram(t *testing.T) {
	k := useDockLook(t, nil, &addonapi.TurnDock{}, false)
	h := newDockTalk(t, k)
	h.voice(voice.State{Phase: "listening"})
	h.step(frameDt)
	dockKinds[0].arm(h.dockFrames)
	h.step(frameDt)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Sunny.", Audio: true})
	for range 100 {
		h.step(frameDt)
	}
	if h.state != dockDocked {
		t.Fatalf("the look is %s", h.state)
	}
	k.guard.may = shaderguard.Decision{Reason: shaderguard.Hot}
	h.step(frameDt)
	c := k.r.dockCorner()
	if h.look != nil || k.r.dst.RGBAAt((c.Min.X+c.Max.X)/2, (c.Min.Y+c.Max.Y)/2).R != 255 {
		t.Error("the frames are not drawn where the program was")
	}
	if h.o == nil || h.o.Kept {
		t.Error("the canvas the frames are in is not sent")
	}
	for range 10 {
		h.step(frameDt)
		if h.state != dockNone || h.look != nil {
			t.Fatalf("the dock goes on: %s", h.state)
		}
	}
	if k.guard.may = (shaderguard.Decision{Draw: true}); packMayDock(shaderTestStyle, h.now) {
		t.Error("offered again at once")
	}
	if !packMayDock(shaderTestStyle, h.now.Add(turnShaderOffFor)) {
		t.Error("not offered again")
	}
}

// A look with the turn's words has them and its pictures on the page after a talk that brought none.
func TestADockingLookKeepsItsWords(t *testing.T) {
	k := useDockLook(t, nil, &addonapi.TurnDock{Rest: "still"}, true)
	h := newDockTalk(t, k)
	h.voice(voice.State{Phase: "listening"})
	h.step(frameDt)
	h.voice(voice.State{Phase: "replying", Heard: "a question", Reply: "An answer.", Audio: true})
	h.step(frameDt)
	h.voice(voice.State{Phase: "idle", Heard: "a question", Reply: "An answer."})
	for i := range 250 {
		if s := h.step(frameDt); s.phase != "lingering" || s.reply == "" || h.look == nil || h.look.Fade != 1 {
			t.Fatalf("frame %d: %s, %+v", i, s.phase, h.look)
		}
	}
}

func TestWhatRestsInTheCorner(t *testing.T) {
	useCommand(t)
	rest := func() restLook { return restLookNow() }
	if l := rest(); !l.ring {
		t.Errorf("the Jarvis skin: %+v", l)
	}
	k := useDockLook(t, nil, &addonapi.TurnDock{Rest: "still", Spin: true}, false)
	if l := rest(); l.ring || l.pack != k.v || !restSpins(k.now) {
		t.Errorf("a look with a still: %+v", l)
	}
	k.v.pack.Dock = &addonapi.TurnDock{}
	if !rest().none() {
		t.Error("a look without one leaves something")
	}
	k.v.pack.Dock = nil
	if l := rest(); !l.ring {
		t.Errorf("any other look in the Jarvis skin: %+v", l)
	}
}

func TestAStillTurnsOnceAround(t *testing.T) {
	k := useDockLook(t, nil, &addonapi.TurnDock{Rest: "still", Spin: true}, false)
	field := ringFieldFor(show8Wide, show8High)
	ask := func(at time.Duration) *gpu.Overlay {
		fxOverlayBegin(true)
		k.r.spinRest(field, k.now, spinView{on: true, t: at})
		return fxOverlayTake()
	}
	a, b := ask(0), ask(ringSpinTime)
	if a == nil || a.Params[0][3] != 0 || math.Abs(float64(b.Params[0][3])-2*math.Pi) > 1e-5 || a.Params[6][3] != 1 {
		t.Fatalf("it does not begin and end as it stands: %+v", a)
	}
	if len(a.Textures) != 1 || a.Textures[0].Slot != 1 || a.Textures[0].W != field.Dx() {
		t.Errorf("the still: %+v", a.Textures)
	}
}

// The header of a look in the Jarvis skin's colors, with its title, is the Jarvis screen's, on the cores and as the
// GPU's strip.
func TestALooksHeaderIsTheJarvisHeader(t *testing.T) {
	useCommand(t)
	k := useDockLook(t, &addonapi.TurnHeader{Title: jarvisName, Phase: true, Rules: true}, nil, false)
	useCommandKeep(t)
	now := k.now
	jarvisState.set = false
	ev := &eqView{phase: "replying", style: shaderTestStyle}
	s := scene{now: now, phase: "replying", eq: ev}
	ground := turnGround(s)
	u := k.r.packHUDFor(s, k.v, ev, ground)
	u.layout = k.r.hudLayout(u.layout.title, u.layout.said, jarvisFace(k.r.s(17)), "look") // in the same face
	st := *k.r.hudStripFor(u.layout, u.glows)
	was := k.r.jarvisStripFor(u.layout.said, true)
	if string(st.pix) != string(was.pix) {
		t.Error("the GPU's strip is another")
	}
	line, _, _, gain := jarvisColors(false, 0, ground)
	if u.line != line || u.gain != gain || !u.glows {
		t.Errorf("the line is %v, the Jarvis ring's %v", u.line, line)
	}
	fillCanvas(k.r.dst, ground)
	band := k.r.jarvisBand("")
	k.r.packHeader(u, packSquare(band), band, now)
	got := append([]byte(nil), k.r.dst.Pix...)
	fillCanvas(k.r.dst, ground)
	R := float64(packSquare(band).Dx()) / 2 / jarvisReach
	jarvisRules(k.r.dst, band, (band.Min.X+band.Max.X)/2, (band.Min.Y+band.Max.Y)/2, R, line, true, gain)
	k.r.jarvisBar(s, ground)
	if string(got) != string(k.r.dst.Pix) {
		t.Error("the cores draw another")
	}
}

func TestAHeaderWithoutATitleOrAWord(t *testing.T) {
	k := useDockLook(t, &addonapi.TurnHeader{Title: "ORBIT"}, nil, false)
	s := scene{now: k.now, phase: "listening", eq: &eqView{phase: "listening", style: shaderTestStyle}}
	u := k.r.packHUDFor(s, k.v, s.eq, eqGround)
	if u.layout.said != "" || !u.layout.lamp.Empty() || u.layout.markTo < k.r.w*3/4 {
		t.Errorf("a word where none is asked for: %+v", u.layout)
	}
	if st := k.r.hudStripFor(u.layout, u.glows); st.hud.title != "ORBIT" {
		t.Errorf("the strip is of %q", st.hud.title)
	}
}

// useCommandKeep is useCommand for a test that has its settings already.
func useCommandKeep(t *testing.T) {
	t.Helper()
	keepPalette(t)
	was, wasPreview := show8Clock, skinPreview
	show8Clock, skinPreview = func() bool { return true }, skinJarvis
	applyTheme(current())
	t.Cleanup(func() { show8Clock, skinPreview = was, wasPreview; applyTheme(current()) })
}

// asJarvis is a request of a look's as the Jarvis compositor's numbers, whose reference (refCompose) then says
// what is to be seen of everything but the pictures: the two programs put the same screen together.
func asJarvis(o *gpu.Overlay) *gpu.Overlay {
	p, q := o.Params, make([][4]float32, jarvisParams)
	R := p[0][2] / jarvisReach
	q[0] = [4]float32{p[0][0], p[0][1], R, 0}
	q[14], q[15], q[16], q[17] = p[2], p[3], p[4], p[5]
	q[18] = [4]float32{p[1][0], p[1][1], p[1][2] / jarvisReach, p[1][3]}
	q[3][1], q[6][2] = p[12][3], p[13][0]
	q[7] = p[9]
	q[19] = [4]float32{p[6][0], p[6][1], p[6][2], p[10][3]}
	q[20] = [4]float32{p[7][0], p[7][1], p[7][2], p[7][3]}
	q[21] = [4]float32{p[8][0], p[8][1], p[8][2]/R + 1e-5, p[8][3]} // rounded down again
	q[22][1] = p[11][3]
	q[28], q[29], q[30] = p[10], p[11], p[12]
	return &gpu.Overlay{Params: q, Textures: o.Textures[:1]}
}

// DOCK_GLSL_DUMP names a folder to write what tools/gpu/test_fxshader.c needs to run dockFrameSource on a software
// GL and check it, as TestDumpCompositor does for the Jarvis screen's program.
//
//	DOCK_GLSL_DUMP=/tmp/dock go test -run TestDumpDockFrame ./internal/feature/display
func TestDumpDockFrame(t *testing.T) {
	dir := os.Getenv("DOCK_GLSL_DUMP")
	if dir == "" {
		t.Skip("DOCK_GLSL_DUMP names the folder to write the program's inputs to")
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const w, h = show8Wide, show8High
	k := useDockLook(t, &addonapi.TurnHeader{Title: "ORBIT", Phase: true, Rules: true}, &addonapi.TurnDock{Rest: "still"}, false)
	useCommandKeep(t)
	still := k.v.frames["still"]
	for y := range 8 {
		for x := range 8 {
			still.SetRGBA(x, y, color.RGBA{uint8(x * 16), uint8(y * 16), 40, 160})
		}
	}
	page := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			page.SetRGBA(x, y, color.RGBA{uint8(40 + x*180/w), uint8(30 + y*150/h), uint8((x*7 + y*3) % 200), 255})
		}
	}
	ev := &eqView{phase: "replying", style: shaderTestStyle}
	ground := dockGround(ev)
	moving := [3]dockSpringParams{{Target: 1, A: -1, B: -dockOmega, Omega: dockOmega}, {Target: 1, Omega: dockOmega}, {Target: 1, Omega: dockOmegaPage}}
	at := func(x float64) [3]dockSpringParams {
		return [3]dockSpringParams{{Target: x, Omega: dockOmega}, {Target: 1, Omega: dockOmega}, {Target: 1, Omega: dockOmegaPage}}
	}
	for i, c := range []struct {
		springs [3]dockSpringParams
		t, rest float64
	}{{at(0), 0, 0}, {at(0.25), 0, 0}, {at(0.5), 0, 0}, {at(0.75), 0, 0}, {at(1), 0, 0}, {at(1), 0, 0.6}, {at(1), 0, 1}, {moving, 0.05, 0}, {moving, 0.1, 0}, {moving, 0.3, 0}} {
		s := scene{now: k.now, phase: "replying", eq: ev}
		pl := turnPlace{mid: packSquare(k.r.jarvisBand("")), fade: 1, rest: c.rest}
		fxOverlayBegin(true)
		if !k.r.packCompose(s, k.v, k.r.packHUDFor(s, k.v, ev, ground), pl, ground, composeIn{springs: c.springs, layer: true}) {
			t.Fatal("not composed")
		}
		o := fxOverlayTake()
		st := packStillFor(k.v, k.r.dockCorner().Dx(), false)
		if i == 0 {
			strip := o.Textures[0]
			write("frame.glsl", []byte(dockFrameSource))
			write("page.rgba", page.Pix)
			write("strip.rgba", strip.Pix)
			write("still.rgba", st.pix.Pix)
			write("meta.txt", fmt.Appendf(nil, "%d %d %d %d %d %d\n", w, h, strip.W, strip.H, dockParams, st.side))
		}
		pb := make([]byte, len(o.Params)*16)
		for j, p := range o.Params {
			for m, f := range p {
				binary.LittleEndian.PutUint32(pb[(j*4+m)*4:], math.Float32bits(f))
			}
		}
		write(fmt.Sprintf("case%d.params", i), pb)
		write(fmt.Sprintf("case%d.t", i), fmt.Appendf(nil, "%.6f\n", c.t))
		ref := asJarvis(o)
		corner := k.r.dockCorner()
		var probes []byte
		for y := 0; y < h; y++ {
			for x := y % 7; x < w; x += 7 {
				v := refCompose(ref, c.t, x, y, page)
				if p := image.Pt(x, y); c.rest > 0 && p.In(corner) {
					px := st.pix.RGBAAt(x-corner.Min.X, y-corner.Min.Y)
					for m, a := range [3]uint8{px.R, px.G, px.B} {
						v[m] = v[m]*(1-float64(px.A)/255*c.rest) + float64(a)/255*c.rest
					}
				}
				probes = fmt.Appendf(probes, "exact %d %d %.6f %.6f %.6f\n", x, y, min(v[0], 1), min(v[1], 1), min(v[2], 1))
			}
		}
		write(fmt.Sprintf("case%d.probes", i), probes)
	}
}
