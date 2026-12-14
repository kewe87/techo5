//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

func jarvisGPUView(phase string, level float64) *eqView {
	l := make([]float64, eqBands)
	for i := range l {
		l[i] = level
	}
	return &eqView{level: l, peak: l, style: "jarvis", phase: phase}
}

// jarvisTestIn is the compositor's input for a ring in the middle of a 1280 x 800 screen, as the frame has
// it, for the state jarvisNow has worked out for now.
func jarvisTestIn(v *eqView, now time.Time) jarvisOverlayIn {
	ground := color.RGBA{5, 8, 12, 255}
	line, hot, _, gain := jarvisColors(false, jarvisState.look.warn, ground)
	return jarvisOverlayIn{
		cx: 640, cy: 400, R: 190, corner: image.Rect(1110, 27, 1227, 144), v: v, line: line, hot: hot, gain: gain,
		ground: ground, now: now, springs: settledSprings(), band: image.Rect(53, 168, 1227, 632),
	}
}

// The numbers for the GPU are the state jarvisNow worked out, in the places the program reads them, and
// the levels the voice goes to and has come from.
func TestJarvisGPUOverlayGivesTheRingsNumbers(t *testing.T) {
	jarvisVoice.set = false
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("replying", 0.5)
	jarvisNow(jarvisFor("replying", false), "replying", now, 3)
	jarvisNow(jarvisFor("replying", false), "replying", now.Add(40*time.Millisecond), 3.04)
	st := jarvisState
	in := jarvisTestIn(v, now.Add(40*time.Millisecond))
	in.tag = 77

	o := jarvisGPUOverlay(in)
	if o.Frame.Slot != 0 || o.Frame.Kind != gpu.FxFrame || o.Frame.Src != jarvisFrameSource {
		t.Errorf("frame program: %+v", o.Frame)
	}
	if len(o.Params) != jarvisParams || jarvisParams > 32 {
		t.Fatalf("%d lines of numbers, want %d, and the helper takes 32", len(o.Params), jarvisParams)
	}
	if o.Every <= 0 || o.For < 600*time.Millisecond || o.Tag != 77 || o.Kept {
		t.Errorf("the GPU draws the frame again every %v for %v, tag %d, kept %v", o.Every, o.For, o.Tag, o.Kept)
	}
	p := o.Params
	if p[0] != [4]float32{640, 400, 190, float32(st.look.bright)} {
		t.Errorf("middle, scale and brightness: %v", p[0])
	}
	if p[1][0] != float32(st.rotO) || p[1][1] != float32(st.rotI) || p[1][2] != float32(st.rotT) {
		t.Errorf("the turns: %v, want %v %v %v", p[1], st.rotO, st.rotI, st.rotT)
	}
	want := float32(turnEnergy(v) * st.look.voice)
	if p[2][2] != want || want == 0 || p[22][0] != want {
		t.Errorf("the voice it goes to %v and comes from %v, want %v both (a first request)", p[2][2], p[22][0], want)
	}
	if p[4][0] != float32(st.look.mouth) || p[4][1] != float32(in.gain) || p[4][2] != 1 {
		t.Errorf("mouth, gain and the scale: %v", p[4])
	}
	if p[5][0] != float32(st.look.spin) || p[5][1] != float32(-1.8*st.look.spin) {
		t.Errorf("how fast the segments and the coils turn: %v", p[5])
	}
	if p[7][0] != float32(in.line.R)/255 || p[7][2] != float32(in.line.B)/255 || p[8][1] != float32(in.hot.G)/255 {
		t.Errorf("colors: %v %v", p[7], p[8])
	}
	// 18 levels the voice goes to and 18 it comes from, each the voice's level times how far the rings
	// follow it; the numbers after them are not levels.
	for i := range 18 {
		for _, row := range []int{9, 23} {
			if got := p[row+i/4][i%4]; got != float32(0.5*st.look.voice) {
				t.Fatalf("level %d of p%d is %v, want %v", i, row, got, 0.5*st.look.voice)
			}
		}
	}
	for _, row := range []int{13, 27} {
		if p[row][2] != 0 || p[row][3] != 0 {
			t.Errorf("past the levels: %v", p[row])
		}
	}
	if p[22][2] != jarvisVoiceTau {
		t.Errorf("how fast the levels are eased: %v", p[22])
	}
	// The dock: the springs, a ground, no page's layer, and where the small ring goes.
	for i, s := range settledSprings() {
		if p[14+i] != [4]float32{float32(s.Target), float32(s.A), float32(s.B), float32(s.Omega)} {
			t.Errorf("spring %d: %v", i, p[14+i])
		}
	}
	if p[17] != [4]float32{5.0 / 255, 8.0 / 255, 12.0 / 255, 0} {
		t.Errorf("the ground and the layer: %v", p[17])
	}
	if c := p[18]; c[0] != 1168.5 || c[1] != 85.5 || math.Abs(float64(c[2])-117.0/2/jarvisReach) > 1e-4 || c[3] != jarvisScrim {
		t.Errorf("the corner: %v", c)
	}
	// No header given: the GPU draws none, and has no texture.
	if p[19][2] != 0 || len(o.Textures) != 0 {
		t.Errorf("a header without a strip: %v, %d textures", p[19], len(o.Textures))
	}
}

// With a strip the header is the GPU's: its numbers and its texture are in the overlay, and they say where
// the layout drew the strip.
func TestJarvisGPUOverlayGivesTheHeader(t *testing.T) {
	useTurnStyle(t, "jarvis")
	jarvisVoice.set = false
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("listening", 0.3)
	jarvisNow(jarvisFor("listening", false), "listening", now, 3)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, 1280, 800)))
	in := jarvisTestIn(v, now)
	in.strip = r.jarvisStripFor("LISTENING", true)
	o := jarvisGPUOverlay(in)
	p := o.Params
	s := in.strip
	if p[19][0] != 1280 || p[19][1] != float32(s.h) || p[19][2] != 1 {
		t.Errorf("the strip: %v", p[19])
	}
	if p[22][1] != 1 {
		t.Errorf("the lamp does not blink while it listens: %v", p[22])
	}
	if len(o.Textures) != 1 || o.Textures[0].Slot != 0 || o.Textures[0].W != 1280 || o.Textures[0].H != s.h ||
		len(o.Textures[0].Pix) != 1280*s.h*4 || o.Textures[0].Gen != s.gen {
		t.Errorf("textures: %d", len(o.Textures))
	}
	sd := jarvisSidesFor(190)
	if p[20][0] != float32(in.band.Min.X+sd.pad) || p[20][1] != float32(in.band.Max.X-sd.pad) || p[20][2] != float32(sd.step) ||
		p[21][0] != float32(sd.mark) || p[21][1] != float32(sd.end) || p[21][2] != 1.32 {
		t.Errorf("the rules: %v %v", p[20], p[21])
	}
	if p[20][3] != float32(jarvisSideLevel*in.gain) {
		t.Errorf("the rules' light: %v", p[20][3])
	}
	// The word moves to the ring in the corner: from the middle of where it stands to the corner's middle.
	h := s.hud
	if want := float32(1168.5 - float64(h.wordX) - float64(h.wordW)/2); p[21][3] != want {
		t.Errorf("how far the word moves: %v, want %v", p[21][3], want)
	}
	if p[28][0] == 0 || p[29][0] == 0 || p[30][0] == 0 {
		t.Errorf("the header's colors: %v %v %v", p[28], p[29], p[30])
	}
	// Not listening, it does not blink.
	in.v = jarvisGPUView("replying", 0.3)
	if jarvisGPUOverlay(in).Params[22][1] != 0 {
		t.Error("the lamp blinks while it answers")
	}
}

// The voice is eased on the GPU from where it was shown at the request to where it is going, with the same
// law on both sides: each frame the GPU draws between two requests has a level of its own, and a request
// starts from the level the frame before it showed.
func TestJarvisVoiceMovesInEveryFrame(t *testing.T) {
	jarvisVoice.set = false
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	jarvisNow(jarvisFor("replying", false), "replying", now, 3)
	shown := func(o *gpu.Overlay, sec float64) (e, level float64) {
		p := o.Params
		vs := 1 - math.Exp(-sec/float64(p[22][2]))
		return float64(p[22][0]) + (float64(p[2][2])-float64(p[22][0]))*vs, float64(p[23][0]) + (float64(p[9][0])-float64(p[23][0]))*vs
	}
	frame := func(at time.Duration, level float64) *gpu.Overlay {
		return jarvisGPUOverlay(jarvisTestIn(jarvisGPUView("replying", level), now.Add(at)))
	}

	a := frame(0, 0.1)
	if e, _ := shown(a, 0); e != float64(a.Params[2][2]) {
		t.Errorf("a first request is not eased: %v", e)
	}
	// 55 ms on (the request rate of 18 a second), a louder voice.
	b := frame(55*time.Millisecond, 0.8)
	e0, l0 := shown(a, 0.055)
	e1, l1 := shown(b, 0)
	if math.Abs(e0-e1) > 1e-5 || math.Abs(l0-l1) > 1e-5 {
		t.Errorf("a request starts from %v, %v; the frame before it showed %v, %v", e1, l1, e0, l0)
	}
	// The frames between the requests: 60 a second, each louder than the one before, up to the target.
	var last float64
	for i, at := range []float64{0, 1.0 / 60, 2.0 / 60, 3.0 / 60} {
		_, l := shown(b, at)
		if i > 0 && l <= last {
			t.Errorf("frame %d shows %v after %v: the voice stood still between two requests", i, l, last)
		}
		last = l
	}
	if _, l := shown(b, 0.5); math.Abs(l-float64(b.Params[9][0])) > 1e-4 {
		t.Errorf("half a second on the voice is at %v, not at its target %v", l, b.Params[9][0])
	}
	// A pause longer than the ring's own ease starts again from where it goes.
	c := frame(5*time.Second, 0.2)
	if c.Params[23][0] != c.Params[9][0] || c.Params[22][0] != c.Params[2][2] {
		t.Errorf("after a pause: from %v to %v", c.Params[23][0], c.Params[9][0])
	}
}

// With the GPU the page is the layer or the ground, and the screen is asked of the GPU; without it, or over
// a light ground, the caller draws it on the cores.
func TestJarvisComposeNeedsTheGPU(t *testing.T) {
	useTurnStyle(t, "jarvis")
	t.Cleanup(func() { fxOverlayBegin(false) })
	ground := color.RGBA{5, 8, 12, 255}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("listening", 0.4)
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = ground.R, ground.G, ground.B, 255
	}
	r := newRenderer(img)
	band := r.jarvisBand("")
	s := scene{now: now, phase: "listening", eq: v}
	c := composeIn{springs: settledSprings()}

	fxOverlayBegin(false)
	if r.jarvisCompose(s, v, band, ground, c) {
		t.Error("the GPU was said to draw the screen with no GPU")
	}
	if fxOverlayTake() != nil {
		t.Error("an overlay was given with no GPU")
	}

	fxOverlayBegin(true)
	if !r.jarvisCompose(s, v, band, ground, c) {
		t.Fatal("the screen was not left to the GPU")
	}
	o := fxOverlayTake()
	if o == nil || len(o.Textures) != 1 {
		t.Fatalf("overlay %v: want one with the header's strip", o)
	}
	// The canvas is the ground alone: the header, the rules and the ring are the GPU's.
	for _, at := range []image.Point{{640, 400}, {640, 27}, {200, 400}} {
		if img.RGBAAt(at.X, at.Y) != ground {
			t.Errorf("%v of the canvas was drawn on the cores: %v", at, img.RGBAAt(at.X, at.Y))
		}
	}

	// Plan B: with the header and the rules not on the GPU the cores draw the rules and the GPU has no strip.
	jarvisHUDTexture = false
	t.Cleanup(func() { jarvisHUDTexture = true })
	fxOverlayBegin(true)
	if !r.jarvisCompose(s, v, band, ground, c) {
		t.Fatal("the ring was not left to the GPU")
	}
	if o := fxOverlayTake(); o == nil || len(o.Textures) != 0 || o.Params[19][2] != 0 {
		t.Errorf("a strip given where the header is the cores': %v", o)
	}
	rules := 0
	for x := 0; x < 1280; x++ {
		if img.RGBAAt(x, 400) != ground {
			rules++
		}
	}
	if rules == 0 {
		t.Error("the page's rules were not drawn on the cores")
	}
}

// A light ground has dark lines with no glow, which the program does not draw: the cores do.
func TestJarvisComposeLeavesALightGroundToTheCores(t *testing.T) {
	useTurnStyle(t, "jarvis")
	t.Cleanup(func() { fxOverlayBegin(false) })
	fxOverlayBegin(true)
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	r := newRenderer(img)
	v := jarvisGPUView("listening", 0.4)
	s := scene{now: time.Now(), phase: "listening", eq: v}
	if r.jarvisCompose(s, v, r.jarvisBand(""), color.RGBA{240, 240, 235, 255}, composeIn{springs: settledSprings()}) {
		t.Error("a light ground was left to the GPU")
	}
	if fxOverlayTake() != nil {
		t.Error("an overlay was given for a light ground")
	}
}

// An overlay given in a frame that was never presented does not show over the next page.
func TestAnOverlayNeverPresentedIsLetGo(t *testing.T) {
	t.Cleanup(func() { fxOverlayBegin(false) })
	fxOverlayBegin(true)
	fxOverlaySet(&gpu.Overlay{})
	fxOverlayBegin(true)
	if fxOverlayTake() != nil {
		t.Error("an overlay from an earlier frame was taken")
	}
}
