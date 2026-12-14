//go:build !dot && !spot

package display

import (
	"hash/crc32"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// refSpring is the spring of a request's numbers, t seconds on.
func refSpring(p [4]float32, t float64) float64 {
	return float64(p[0]) + (float64(p[1])+float64(p[2])*t)*math.Exp(-float64(p[3])*t)
}

func refSmooth(e0, e1, x float64) float64 {
	t := math.Min(math.Max((x-e0)/(e1-e0), 0), 1)
	return t * t * (3 - 2*t)
}

// refShown is where the dock is t seconds into a request: k, f, pv, as the program works them out.
func refShown(o *gpu.Overlay, t float64) (k, f, pv float64) {
	c := func(x float64) float64 { return math.Min(math.Max(x, 0), 1) }
	return refSpring(o.Params[14], t), c(refSpring(o.Params[15], t)), c(refSpring(o.Params[16], t))
}

// refPlace is the ring's middle and scale at k, as the program works them out: the middle on a straight
// way, the scale by the ratio.
func refPlace(o *gpu.Overlay, k float64) (cx, cy, R float64) {
	p := o.Params
	cx = float64(p[0][0]) + (float64(p[18][0])-float64(p[0][0]))*k
	cy = float64(p[0][1]) + (float64(p[18][1])-float64(p[0][1]))*k
	R = math.Exp(math.Log(float64(p[0][2])) + (math.Log(float64(p[18][2]))-math.Log(float64(p[0][2])))*k)
	return
}

// refReveal is how much of the page's layer shows at k and pv.
func refReveal(k, pv float64) float64 { return refSmooth(0.30, 0.90, k) * pv }

// refCompose is what the program makes of one pixel at (x, y), t seconds into the request o, over the
// canvas (the page's layer): the layer faded in by the springs, the shade behind the ring, the header and
// the rules from the strip and the numbers, and, of the ring, its steady thin line at 0.56 R, which
// nothing else of the ring's crosses while it is not thinking. It is the program's arithmetic written
// again on the cores, so that the numbers can be checked without a GPU; the program itself is checked
// where there is one (tools/gpu/test_fxshader.c).
func refCompose(o *gpu.Overlay, t float64, x, y int, canvas *image.RGBA) [3]float64 {
	p := o.Params
	k, f, pv := refShown(o, t)
	cx, cy, R := refPlace(o, k)
	cc := func(c [4]float32) [3]float64 { return [3]float64{float64(c[0]), float64(c[1]), float64(c[2])} }
	px, py := float64(x)+0.5, float64(y)+0.5
	pageAt := func() [3]float64 {
		c := canvas.RGBAAt(x, y)
		return [3]float64{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255}
	}
	ground := cc(p[17])
	var base [3]float64
	if p[17][3] > 0.5 {
		base = ground
		if rv := refReveal(k, pv); rv > 0.001 {
			pg := pageAt()
			for i := range base {
				base[i] = ground[i] + (pg[i]-ground[i])*rv
			}
		}
	} else {
		base = pageAt()
	}
	rr := math.Hypot(px-cx, py-cy) / R
	if sc := refSmooth(0.35, 0.90, k) * f * float64(p[18][3]); sc > 0 {
		shade := 1 - sc*(1-refSmooth(1.15, 1.45, rr))
		for i := range base {
			base[i] *= shade
		}
	}
	var add [3]float64
	hud := (1 - refSmooth(0, 0.5, k)) * f
	beat := math.Max(0, float64(p[3][1])-t*float64(p[6][2]))
	if hud > 0.001 && p[19][2] > 0.5 && len(o.Textures) == 1 {
		tx := o.Textures[0]
		at := func(x, y, ch int) float64 {
			if x < 0 || x >= tx.W || y < 0 || y >= tx.H {
				return 0
			}
			return float64(tx.Pix[(y*tx.W+x)*4+ch]) / 255
		}
		wcol := cc(p[29])
		hot := cc(p[30])
		for i := range wcol {
			wcol[i] += (hot[i] - wcol[i]) * math.Min(beat, 1)
		}
		if y < tx.H {
			name := cc(p[28])
			wm := at(int(math.Floor(px-k*float64(p[21][3]))), y, 1)
			lamp := 1.0
			if p[22][1] > 0.5 {
				lamp = 0.55 + 0.45*math.Sin(float64(p[19][3])+t/0.16)
			}
			for i := range base {
				base[i] += (name[i] - base[i]) * at(x, y, 0) * hud
				base[i] += (wcol[i] - base[i]) * wm * hud
				add[i] += wcol[i] * at(x, y, 3) * lamp * hud
				add[i] += cc(p[7])[i] * at(x, y, 2) * hud
			}
		}
		al, stp, mark, endH := float64(p[20][3]), float64(p[20][2]), float64(p[21][0]), float64(p[21][1])
		yi := math.Floor(cy + 0.5)
		dy := math.Abs(float64(y) - yi)
		if dy <= endH {
			xi := float64(x)
			gap := math.Floor(float64(p[21][2]) * R)
			cxi := math.Floor(cx + 0.5)
			inL, inR := cxi-gap, cxi+gap
			outL := math.Floor(float64(p[20][0]) + (cx-float64(p[20][0]))*k + 0.5)
			outR := math.Floor(float64(p[20][1]) + (cx-float64(p[20][1]))*k + 0.5)
			side := func(a, b float64) float64 {
				if b-a < stp {
					return 0
				}
				v := 0.0
				if xi >= a && xi < b && dy < 0.5 {
					v += al
				}
				if xi >= a && xi <= b && dy <= mark && math.Mod(xi-a, stp) < 0.5 {
					v += al * 0.8
				}
				if (math.Abs(xi-a) < 0.5 || math.Abs(xi-b) < 0.5) && dy <= endH {
					v += al * 1.3
				}
				return v
			}
			v := side(outL, inL) + side(inR, outR)
			for i := range add {
				add[i] += cc(p[7])[i] * v * hud
			}
		}
	}
	out := base
	if rr <= 1.24 && f > 0.001 {
		b, gain := float64(p[0][3]), float64(p[4][1])
		boost := 1 + (math.Max(1, 0.8/math.Max(b*gain, 0.05))-1)*k
		pxr := 1 / R
		hw := 0.6 * pxr
		d := (math.Abs(rr-0.56) - hw) / pxr
		cov := math.Min(math.Max(0.5-d, 0), 1)
		l := 0.45 * b * cov * gain * boost * f
		for i := range out {
			out[i] += cc(p[7])[i] * l
		}
	}
	for i := range out {
		out[i] = math.Min(out[i]+add[i], 1)
	}
	return out
}

// composeFrames plays a talk through the display with a renderer, and keeps what the GPU is asked for with
// each frame: the list of requests the helper would get.
type composeFrames struct {
	*dockFrames
	img  *image.RGBA
	reqs []composeReq
	last uint32 // the canvas as the last request left it
}

type composeReq struct {
	at      time.Time
	o       *gpu.Overlay
	changed bool   // the canvas was written since the last present
	page    string // what the canvas holds, as the compositor recorded it
	s       scene
}

func newComposeFrames(t *testing.T) *composeFrames {
	t.Helper()
	h := &composeFrames{dockFrames: newDockFrames(t, "jarvis", true), img: image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))}
	h.d.r = newRenderer(h.img)
	h.last = crc32.ChecksumIEEE(h.img.Pix)
	return h
}

// compose is one frame: the scene, drawn, and the overlay it asks the GPU for.
func (h *composeFrames) compose(dt time.Duration) scene {
	h.t.Helper()
	fxOverlayBegin(true)
	s := h.dockFrames.frame(dt)
	h.d.r.draw(s)
	// Whatever is drawn is copied to the helper by the present that shows it, with or without effects.
	sum := crc32.ChecksumIEEE(h.img.Pix)
	if o := fxOverlayTake(); o != nil {
		page, _, _ := dockCanvasWas(h.now)
		h.reqs = append(h.reqs, composeReq{at: h.now, o: o, changed: sum != h.last, page: page, s: s})
	}
	h.last = sum
	return s
}

func (h *composeFrames) runCompose(n int, dt time.Duration) {
	h.t.Helper()
	for range n {
		h.compose(dt)
	}
}

// k0 is where the ring is at the start of a request.
func (c composeReq) k() (k, f, pv float64) { return refShown(c.o, 0) }

// A2b, I1 to I4, on the requests of a weather talk: the canvas is not written while the page shows and the
// ring is on its way, never swapped while more than 0.03 of the page shows, kept only when it was not
// written, and every frame of the talk asks the GPU for the screen.
func TestCompositorRequestsNeverSwapAShowingPage(t *testing.T) {
	for _, kind := range dockKinds {
		t.Run(kind.name, func(t *testing.T) {
			t.Setenv(gpu.StatsEnv, "1")
			h := newComposeFrames(t)
			talk := func() {
				h.voice(voice.State{Phase: "listening"})
				h.runCompose(25, frameDt)
				kind.ask(h.dockFrames)
				h.runCompose(30, frameDt)
				h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
				h.runCompose(100, frameDt)
				h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
				h.runCompose(120, frameDt)
				// A second talk uses the page up: the ring grows out of the corner.
				h.voice(voice.State{Phase: "listening"})
				h.runCompose(60, frameDt)
				h.voice(voice.State{Phase: "idle", Heard: "thanks", Reply: "Welcome."})
				h.runCompose(80, frameDt)
			}
			talk()

			var prev *composeReq
			var kept, swaps, drawnFrames int
			for i := range h.reqs {
				c := &h.reqs[i]
				k, _, pv := c.k()
				// I4: kept only when nothing was written, and a written canvas is not kept.
				if c.o.Kept && c.changed {
					t.Fatalf("%v: a canvas kept and written", c.at.Sub(h.reqs[0].at))
				}
				if c.o.Kept {
					kept++
				}
				if c.changed {
					drawnFrames++
				}
				// I1: a canvas that now holds another page than the request before it did, with the page
				// showing, is a wrong page.
				if prev != nil && c.page != prev.page {
					swaps++
					if rv := refReveal(k, pv); rv > dockSwapAt+1e-9 {
						t.Fatalf("%v: the canvas went from %q to %q with %.3f of the page showing", c.at.Sub(h.reqs[0].at), prev.page, c.page, rv)
					}
				}
				// Every request is the same program with the same numbers, and the helper takes them.
				if len(c.o.Params) != jarvisParams || c.o.Frame.Src != jarvisFrameSource {
					t.Fatalf("a request of %d numbers", len(c.o.Params))
				}
				prev = c
			}
			// The frames are counted under the machine's state: the ring's five, from full to undocking.
			var tags [8]int
			for _, c := range h.reqs {
				tags[c.o.Tag&7]++
			}
			for state := 1; state <= 5; state++ {
				if tags[state] == 0 {
					t.Errorf("no request was counted under state %d: %v", state, tags)
				}
			}
			if swaps < 2 {
				t.Errorf("%d swaps of the canvas's page (to the page, and away from it)", swaps)
			}
			if kept < 20 {
				t.Errorf("%d requests kept the canvas: the page is drawn again as the ring goes", kept)
			}
			// While the ring is on its way the canvas is written only where none of the page shows.
			for _, c := range h.reqs {
				k, _, pv := c.k()
				if c.s.dock.out.Moving && c.changed && refReveal(k, pv) > dockSwapAt+1e-9 {
					t.Errorf("%v: the canvas was written with %.3f of the page showing (k %.2f)", c.at.Sub(h.reqs[0].at), refReveal(k, pv), k)
				}
			}
			t.Logf("%d requests, %d kept, %d writes of the canvas, %d swaps", len(h.reqs), kept, drawnFrames, swaps)
		})
	}
}

// A page that follows another in the same talk: the first dips out, the canvas is swapped while none of it
// shows, and the second comes in, with the ring not moving.
func TestCompositorAPageForAPageIsSwappedUnseen(t *testing.T) {
	h := newComposeFrames(t)
	k := dockKinds[0]
	h.voice(voice.State{Phase: "listening"})
	h.runCompose(25, frameDt)
	k.ask(h.dockFrames)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
	h.runCompose(80, frameDt)
	if h.state() != dockDocked {
		t.Fatalf("%s", h.state())
	}
	from := len(h.reqs)
	// A follow-up asks for the calendar: the forecast's time is gone with the calendar's opening.
	h.d.mu.Lock()
	h.d.weatherUntil, h.d.weatherArmed = time.Time{}, false
	h.d.calUntil, h.d.calMonth = h.now.Add(calendarShow), firstOfMonth(h.now)
	h.d.mu.Unlock()
	h.d.dockAsked("calendar", true)
	h.runCompose(80, frameDt)

	var swapped bool
	var ringMoved bool
	for i := from; i < len(h.reqs); i++ {
		c := h.reqs[i]
		kk, _, pv := c.k()
		if kk != 1 {
			ringMoved = true
		}
		if i > from && c.page != h.reqs[i-1].page {
			swapped = true
			if c.page != "calendar" || refReveal(kk, pv) > dockSwapAt {
				t.Errorf("swapped to %q with %.3f of the page showing", c.page, refReveal(kk, pv))
			}
		}
		if c.changed && refReveal(kk, pv) > dockSwapAt && c.page != h.reqs[i-1].page {
			t.Errorf("a page written over a showing one")
		}
	}
	if !swapped || ringMoved {
		t.Errorf("swapped %v, the ring moved %v", swapped, ringMoved)
	}
	if last := h.reqs[len(h.reqs)-1]; last.page != "calendar" || last.s.dock.out.Reveal != 1 {
		t.Errorf("at the end: %q, reveal %v", last.page, last.s.dock.out.Reveal)
	}
}

// The request that opens a new talk with a page standing grows the ring from the corner over the page as it
// stands: its first numbers are the corner's with the page all there, and the canvas is not written.
func TestCompositorANewTalkStartsInTheCorner(t *testing.T) {
	h := newComposeFrames(t)
	k := dockKinds[0]
	h.voice(voice.State{Phase: "listening"})
	h.runCompose(25, frameDt)
	k.ask(h.dockFrames)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain tonight.", Audio: true})
	h.runCompose(80, frameDt)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain tonight."})
	h.runCompose(150, frameDt)
	if h.state() != dockStanding {
		t.Fatalf("%s", h.state())
	}
	n := len(h.reqs)
	h.voice(voice.State{Phase: "listening"})
	h.runCompose(40, frameDt)
	first := h.reqs[n]
	kk, f, pv := first.k()
	if first.o.Params[14][0] != 0 || kk < 0.99 || f != 1 || pv != 1 || first.changed || !first.o.Kept {
		t.Errorf("the first request of the new talk: k %v (to %v), f %v, pv %v, written %v, kept %v",
			kk, first.o.Params[14][0], f, pv, first.changed, first.o.Kept)
	}
	// It grows: k falls, the page goes, and the canvas is swapped to the ground when none of it shows.
	var last = 2.0
	for _, c := range h.reqs[n:] {
		k, _, _ := refShown(c.o, 0)
		if k > last+1e-9 {
			t.Fatalf("the ring went back toward the corner at %v", c.at.Sub(h.reqs[n].at))
		}
		last = k
	}
	if end := h.reqs[len(h.reqs)-1]; end.page != "" || end.s.dock.out.K != 0 {
		t.Errorf("at the end: page %q, k %v", end.page, end.s.dock.out.K)
	}
}

// A2c: the compositor's pictures at k from 0 to 1, with a page whose layer has a mark in it: the mark shows
// as much as reveal says, and the ring is where the springs put it. Pixel probes, on the cores' version of
// the program's arithmetic.
func TestCompositorReferenceAtFixedK(t *testing.T) {
	useTurnStyle(t, "jarvis")
	const w, hgt = show8Wide, show8High
	page := image.NewRGBA(image.Rect(0, 0, w, hgt))
	pageColor := color.RGBA{200, 120, 40, 255}
	for i := 0; i < len(page.Pix); i += 4 {
		page.Pix[i], page.Pix[i+1], page.Pix[i+2], page.Pix[i+3] = pageColor.R, pageColor.G, pageColor.B, 255
	}
	ground := color.RGBA{8, 10, 16, 255}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	v := jarvisGPUView("replying", 0.0)
	jarvisVoice.set = false
	jarvisNow(jarvisFor("replying", false), "replying", now, 3)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, w, hgt)))
	in := jarvisTestIn(v, now)
	in.ground, in.corner, in.layer = ground, r.dockCorner(), true
	in.band = r.jarvisBand("")
	in.cx, in.cy = (in.band.Min.X+in.band.Max.X)/2, (in.band.Min.Y+in.band.Max.Y)/2
	in.R = math.Round(float64(keptBand(in.band).Dy()) * jarvisBandOf)
	in.strip = r.jarvisStripFor("RESPONDING", true)

	for _, k := range []float64{0, 0.25, 0.5, 0.75, 1} {
		in.springs = [3]dockSpringParams{{Target: k, Omega: dockOmega}, {Target: 1, Omega: dockOmega}, {Target: 1, Omega: dockOmegaPage}}
		o := jarvisGPUOverlay(in)
		g := [3]float64{float64(ground.R) / 255, float64(ground.G) / 255, float64(ground.B) / 255}
		pc := [3]float64{float64(pageColor.R) / 255, float64(pageColor.G) / 255, float64(pageColor.B) / 255}

		// The page's mark, far from the ring and the header: ground at 0, the page at 1, between by reveal.
		got := refCompose(o, 0, 40, 600, page)
		rv := refReveal(k, 1)
		for i := range got {
			if want := g[i] + (pc[i]-g[i])*rv; math.Abs(got[i]-want) > 1e-5 {
				t.Errorf("k %.2f: the mark's channel %d is %.4f, want %.4f (reveal %.3f)", k, i, got[i], want, rv)
			}
		}
		// The ring: its thin line is lit at the springs' place and scale, and the middle of the other end of
		// the way is not on it.
		cx, cy, R := refPlace(o, k)
		wantCx := float64(in.cx) + (float64(in.corner.Min.X+in.corner.Max.X)/2-float64(in.cx))*k
		wantR := math.Pow(in.R, 1-k) * math.Pow(float64(in.corner.Dx())/2/jarvisReach, k)
		if math.Abs(cx-wantCx) > 1e-3 || math.Abs(R-wantR) > 1e-3 {
			t.Errorf("k %.2f: the ring's middle %.2f and scale %.2f, want %.2f and %.2f", k, cx, R, wantCx, wantR)
		}
		onRing := refCompose(o, 0, int(cx+0.56*R), int(cy), page)
		off := refCompose(o, 0, int(cx+0.56*R)-int(0.25*R)-2, int(cy), page)
		base := refCompose(o, 0, int(cx+0.56*R), int(cy+1.5*R), page)
		if lum(onRing) <= lum(base)+0.05 || lum(off) >= lum(onRing)-0.05 {
			t.Errorf("k %.2f: the ring's line %.3f, beside it %.3f, away %.3f", k, lum(onRing), lum(off), lum(base))
		}
		// In the corner the middle of the screen has no ring in it.
		if k == 1 {
			mid := refCompose(o, 0, int(float64(in.cx)+0.56*in.R), in.cy, page)
			if math.Abs(lum(mid)-lum(pc)) > 1e-6 {
				t.Errorf("a ring is left in the middle at k = 1: %.3f, the page is %.3f", lum(mid), lum(pc))
			}
		}
	}
}

func lum(c [3]float64) float64 { return c[0] + c[1] + c[2] }

// The header the program draws from the strip and the numbers is what the cores draw into the canvas: at
// k = 0 the same light in every pixel of the header, the rule, the brackets, the marks and the lamp
// included (the program's arithmetic as the cores' reference has it, to the rounding of an 8-bit pixel).
func TestCompositorHeaderIsTheCoresHeader(t *testing.T) {
	useTurnStyle(t, "jarvis")
	const w, hgt = show8Wide, show8High
	ground := eqGround
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	for _, phase := range []string{"listening", "thinking", "replying"} {
		jarvisVoice.set = false
		v := jarvisGPUView(phase, 0)
		jarvisNow(jarvisFor(phase, false), phase, now, 3)
		img := image.NewRGBA(image.Rect(0, 0, w, hgt))
		fill := func() {
			for i := 0; i < len(img.Pix); i += 4 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = ground.R, ground.G, ground.B, 255
			}
		}
		fill()
		r := newRenderer(img)
		s := scene{now: now, phase: phase, eq: v}
		r.jarvisBar(s, ground)
		cpuLine, _, _, cpuGain := jarvisColors(false, jarvisState.look.warn, ground)
		bandRules := r.jarvisBand("")
		rulesR := math.Round(float64(keptBand(bandRules).Dy()) * jarvisBandOf)
		jarvisRules(img, bandRules, (bandRules.Min.X+bandRules.Max.X)/2, (bandRules.Min.Y+bandRules.Max.Y)/2, rulesR, cpuLine, true, cpuGain)
		cpu := image.NewRGBA(img.Rect)
		copy(cpu.Pix, img.Pix)

		in := jarvisTestIn(v, now)
		in.ground = ground
		in.corner = r.dockCorner()
		line, hot, _, gain := jarvisColors(false, jarvisState.look.warn, ground)
		in.line, in.hot, in.gain = line, hot, gain
		in.strip = r.jarvisStripFor(jarvisWord(phase, false, now), true)
		in.band = r.jarvisBand("")
		in.R = math.Round(float64(keptBand(in.band).Dy()) * jarvisBandOf)
		in.cx, in.cy = (in.band.Min.X+in.band.Max.X)/2, (in.band.Min.Y+in.band.Max.Y)/2
		in.layer = false
		fill()
		o := jarvisGPUOverlay(in)
		o.Params[0][3] = 0 // no ring: only what the header and the rules are
		var worst float64
		var at image.Point
		rows := []int{}
		for y := 0; y < in.strip.h; y++ {
			rows = append(rows, y)
		}
		for y := in.cy - 12; y <= in.cy+12; y++ {
			rows = append(rows, y)
		}
		for _, y := range rows {
			for x := 0; x < w; x++ {
				ref := refCompose(o, 0, x, y, img)
				c := cpu.RGBAAt(x, y)
				for i, want := range []float64{float64(c.R), float64(c.G), float64(c.B)} {
					if d := math.Abs(ref[i]*255 - want); d > worst {
						worst, at = d, image.Pt(x, y)
					}
				}
			}
		}
		// A lamp that blinks is drawn at the lamp of the moment on the cores, the program's at the request's.
		if worst > 3 {
			t.Errorf("%s: the program's header differs from the cores' by %.1f of 255 at %v", phase, worst, at)
		}
	}
}
