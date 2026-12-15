//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/lib/picscale"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// A turn look of an add-on's that docks, or has a header (turn4, pkg/addonapi/turn.go TurnDock and TurnHeader).
// The screen is put together as the Jarvis screen is (jarvis_gpu.go), with the same dock (dock.go), but for the
// ring: the look's pictures are its own program's, a surface over the frame (addon_turn_shader.go) whose square
// goes from the middle to the corner with the dock's spring, a step a request. What is the device's is here: the
// page faded in, the shade behind the pictures, the header and the rules, and the still the look rests with,
// which comes as the program goes, stands in the corner after (drawn by the cores, page_ring.go) and turns once
// around now and then (ring_spin.go).

// dockFrameSource is the frame's program. Its numbers, four to a line:
//
//	p0  the middle of the pictures' square in the middle of the screen, half its side, the angle the still is at
//	p1  the corner's: middle, half side; how dark the shade behind the pictures goes
//	p2, p3, p4  the springs k, f and pv (jarvis_gpu.go)
//	p5  the ground, and 1 where the canvas is a page's layer to be faded in over it
//	p6  the header's strip: width, height, 1 when there is one; how much of the still is there
//	p7  the rules: their ends to either side, how far apart their marks are, their light (0 for none)
//	p8  the marks' and the ends' height, how far from the middle the rules begin in the middle, how far the word
//	    moves to the corner
//	p9  the line's color, and 1 where it glows on the ground, 0 where it is ink
//	p10 the title's color, the lamp's phase
//	p11 the word's, and 1 where the lamp blinks
//	p12 the word's at the beat, the beat
//	p13 the beat's decay a second, the angle the still turns by a second
//
// t0 is the header's strip (jarvisStrip), t1 the still, a square, its light premultiplied.
const dockParams = 14

const dockFrameSource = `
float c01(float x) { return clamp(x, 0.0, 1.0); }

float spring(vec4 s, float t) { return s.x + (s.y + s.z * t) * exp(-s.w * t); }

float ruleSide(float xi, float dy, float a, float b, float al, float stp, float mark, float endH) {
  if (b - a < stp) return 0.0;
  float v = 0.0;
  if (xi >= a && xi < b && dy < 0.5) v += al;
  if (xi >= a && xi <= b && dy <= mark && mod(xi - a, stp) < 0.5) v += al * 0.8;
  if ((abs(xi - a) < 0.5 || abs(xi - b) < 0.5) && dy <= endH) v += al * 1.3;
  return v;
}

vec3 lay(vec3 base, vec3 col, float a) {
  return p[9].w > 0.5 ? min(base + col * a, vec3(1.0)) : mix(base, col, c01(a));
}

vec3 fx(vec2 c) {
  float t = since;
  float kk = spring(p[2], t);
  float ff = c01(spring(p[3], t));
  float pv = c01(spring(p[4], t));
  vec2 ctr = mix(p[0].xy, p[1].xy, kk);
  float hs = exp(mix(log(p[0].z), log(p[1].z), kk));

  float reveal = smoothstep(0.30, 0.90, kk) * pv;
  vec3 base;
  if (p[5].w > 0.5) {
    base = p[5].xyz;
    if (reveal > 0.001) base = mix(base, page(c), reveal);
  } else {
    base = page(c);
  }

  vec2 d = c - ctr;
  float scrim = smoothstep(0.35, 0.90, kk) * ff * p[1].w;
  if (scrim > 0.0) base *= 1.0 - scrim * (1.0 - smoothstep(0.93, 1.17, length(d) / hs));

  float hud = (1.0 - smoothstep(0.0, 0.5, kk)) * ff;
  if (hud > 0.001) {
    if (p[6].z > 0.5 && c.y < p[6].y) {
      float beat = max(0.0, p[12].w - t * p[13].x);
      vec3 wcol = mix(p[11].xyz, p[12].xyz, min(beat, 1.0));
      float u = c.y / p[6].y;
      vec4 m = texture2D(t0, vec2(c.x / p[6].x, u));
      float wx = (c.x - kk * p[8].w) / p[6].x;
      float wm = 0.0;
      if (wx >= 0.0 && wx < 1.0) wm = texture2D(t0, vec2(wx, u)).g;
      base = mix(base, p[10].xyz, m.r * hud);
      base = mix(base, wcol, wm * hud);
      float lamp = p[11].w > 0.5 ? 0.55 + 0.45 * sin(p[10].w + t / 0.16) : 1.0;
      base = lay(base, wcol, m.a * lamp * hud);
      base = lay(base, p[9].xyz, m.b * hud);
    }
    float yi = floor(ctr.y + 0.5);
    float dy = abs(floor(c.y) - yi);
    if (p[7].w > 0.0 && dy <= p[8].y) {
      float xi = floor(c.x);
      float gap = floor(p[8].z * hs / p[0].z + 0.01);
      float cxi = floor(ctr.x + 0.5);
      float outL = floor(mix(p[7].x, ctr.x, kk) + 0.5);
      float outR = floor(mix(p[7].y, ctr.x, kk) + 0.5);
      float v = ruleSide(xi, dy, outL, cxi - gap, p[7].w, p[7].z, p[8].x, p[8].y) +
                ruleSide(xi, dy, cxi + gap, outR, p[7].w, p[7].z, p[8].x, p[8].y);
      base = lay(base, p[9].xyz, v * hud);
    }
  }

  if (p[6].w > 0.0) {
    float a = p[0].w + t * p[13].y;
    float cs = cos(a);
    float sn = sin(a);
    vec2 q = vec2(cs * d.x + sn * d.y, cs * d.y - sn * d.x) / (2.0 * hs) + 0.5;
    if (q.x >= 0.0 && q.x < 1.0 && q.y >= 0.0 && q.y < 1.0) {
      vec4 s = texture2D(t1, q) * p[6].w;
      base = base * (1.0 - s.a) + s.rgb;
    }
  }
  return min(base, vec3(1.0));
}
`

// dockSlot is the helper's slot the program goes in: 0 is the Jarvis screen's, 1 the one that shows the canvas as
// it is (hardware/screen).
const dockSlot = 2

// packDocks is whether the look goes into the corner when the answer is a page.
func packDocks(v *turnPackView) bool { return v != nil && v.pack.Dock != nil }

// packCentered is whether the look has the screen as the Jarvis one has: a header or a dock, and no words of the
// turn's. Its pictures are in the middle of the screen, what was heard is the owner's choice (jarvisHeardWords),
// and a finished turn is over as soon as the look has come to rest (jarvisOver).
func packCentered(v *turnPackView) bool {
	return v != nil && (v.pack.Dock != nil || v.pack.Header != nil) && v.pack.WordsNone()
}

// packSquare is the square in the middle of band a look's pictures take, with no shape of their own.
func packSquare(band image.Rectangle) image.Rectangle {
	side := min(band.Dx(), band.Dy(), gpu.AddonSideMax)
	at := image.Pt(band.Min.X+(band.Dx()-side)/2, band.Min.Y+(band.Dy()-side)/2)
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}
}

// turnPlace is where a look's pictures are in a frame: their square in the middle of the screen (mid) and on its
// way to the corner (at), how far that is, how much of them is there and how far they are to their still.
type turnPlace struct {
	mid, at          image.Rectangle
	dock, fade, rest float64
}

// weight is how much of the pictures is drawn: on the way to their still they give way to it, which is as dim as
// they were to become, and without one they go out.
func (p turnPlace) weight() float64 {
	if p.rest > 0 {
		return 1 - p.rest
	}
	return p.fade
}

// turnPlaceIn is the place in the frame of s of pictures whose square in the middle is mid.
func (r *renderer) turnPlaceIn(s scene, v *turnPackView, mid image.Rectangle) turnPlace {
	p := turnPlace{mid: mid, at: mid, fade: 1}
	o := s.dock.out
	if !packDocks(v) || !o.Overlay {
		return p
	}
	p.dock, p.fade = clamp01(o.K), clamp01(o.F)
	if v.pack.Dock.Rest != "" {
		p.rest = o.Rest
	}
	if !s.dock.layer && !packCentered(v) {
		p.fade = 1 // the turn's words stay on the page after the talk, and the pictures with them
	}
	p.at = dockSquare(mid, r.dockCorner(), p.dock)
	return p
}

// dockSquare is the square k of the way from mid to corner: its middle on a straight way, its side by the ratio,
// as dockFrameSource has it.
func dockSquare(mid, corner image.Rectangle, k float64) image.Rectangle {
	switch {
	case k <= 0 || mid.Empty():
		return mid
	case k >= 1 || corner.Empty():
		return corner
	}
	mix := func(a, b float64) float64 { return a + (b-a)*k }
	side := int(math.Round(math.Exp(mix(math.Log(float64(mid.Dx())), math.Log(float64(corner.Dx()))))))
	x := mix(float64(mid.Min.X+mid.Max.X)/2, float64(corner.Min.X+corner.Max.X)/2)
	y := mix(float64(mid.Min.Y+mid.Max.Y)/2, float64(corner.Min.Y+corner.Max.Y)/2)
	at := image.Pt(int(math.Round(x-float64(side)/2)), int(math.Round(y-float64(side)/2)))
	return image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}
}

// packHUD is the header of a look in one frame: what it says and in what.
type packHUD struct {
	layout          jarvisHUD
	line, hot       color.RGBA
	glows, rules    bool
	gain            float64
	ground          color.RGBA
	night, blinking bool
}

// packHUDFor is the look's header in the frame of s, nil for a look with none. It follows the turn for the word
// and the beat as it has heard enough, as the Jarvis screen does.
func (r *renderer) packHUDFor(s scene, v *turnPackView, ev *eqView, ground color.RGBA) *packHUD {
	h := v.pack.Header
	if h == nil {
		return nil
	}
	failed := s.failed != ""
	jarvisNow(jarvisFor(ev.phase, failed), ev.phase, s.now, float64(s.now.UnixMilli()%(1<<40))/1000)
	u := &packHUD{rules: h.Rules, ground: ground, night: ev.night, blinking: ev.phase == "listening"}
	said := ""
	if h.Phase {
		said = jarvisWord(ev.phase, failed, s.now)
	}
	u.line, u.hot, u.glows, u.gain = hudColors(ev.night, jarvisState.look.warn, ground)
	face, name := r.hudFace(&v.pack, r.s(17))
	u.layout = r.hudLayout(h.Title, said, face, name)
	return u
}

// strip is whether the header has its line across the top.
func (u *packHUD) strip() bool { return u.layout.title != "" || u.layout.said != "" }

// hudColors are jarvisColors for a look that is not the Jarvis ring: the line in the accent of the skin in force.
func hudColors(night bool, warn float64, ground color.RGBA) (line, hot color.RGBA, glows bool, gain float64) {
	line, hot, glows, gain = jarvisColors(night, warn, ground)
	if night || !glows {
		return
	}
	accent := color.RGBA{120, 220, 140, 255}
	if skin() != skinNone {
		accent = amber
	}
	white := color.RGBA{255, 255, 255, 255}
	return mix(accent, jarvisAmber, warn), mix(mix(accent, white, 0.78), jarvisAmberHot, warn), true, gain
}

// hudFaces keeps the headers' faces; made again when the owner's fonts change.
var hudFaces struct {
	mu  sync.Mutex
	gen uint64
	by  map[hudFaceKey]font.Face
}

type hudFaceKey struct {
	fk   fontKey
	font string
	px   int
}

// hudFace is the header's face at px pixels, bold, and its name: the look's font where the owner has it, else the
// screen's.
func (r *renderer) hudFace(p *addonapi.TurnPack, px int) (font.Face, string) {
	base := r.faceKey()
	name, gen := resolveTurnFont(p.Font, base.gen)
	base.gen = gen
	k := hudFaceKey{base, name, px}
	hudFaces.mu.Lock()
	defer hudFaces.mu.Unlock()
	if hudFaces.by == nil || hudFaces.gen != gen || len(hudFaces.by) > 8 {
		hudFaces.gen, hudFaces.by = gen, map[hudFaceKey]font.Face{}
	}
	fk := base
	if name != "" {
		fk.name = name
	}
	f, ok := hudFaces.by[k]
	if !ok {
		f = turnFace(fk, base, true, float64(px))
		hudFaces.by[k] = f
	}
	return f, fk.name
}

// packHeader draws a look's header and rules on the cores, where the GPU does not.
func (r *renderer) packHeader(u *packHUD, mid, band image.Rectangle, now time.Time) {
	if u == nil {
		return
	}
	if u.rules {
		cx, cy := (mid.Min.X+mid.Max.X)/2, (mid.Min.Y+mid.Max.Y)/2
		jarvisRules(r.dst, band, cx, cy, float64(mid.Dx())/2/jarvisReach, u.line, u.glows, u.gain)
	}
	if u.strip() {
		name, word, rule, _ := hudInks(u.line, u.hot, u.glows, u.gain, u.night, u.ground)
		r.hudBar(u.layout, now, u.blinking, name, word, rule, u.glows)
	}
}

// packTurnCentered draws the turn page of a look with none of the turn's words: its pictures in the middle of the
// screen, as the Jarvis ring is drawn (jarvisTurn), with what was heard where the owner wants to read it and why
// a request failed.
func (r *renderer) packTurnCentered(s scene, v *turnPackView, ground color.RGBA) {
	line := failedLine(s.failed)
	r.turnPackIn(s, r.jarvisBand(line), v, s.failed != "")
	r.packOver(s, v, ground)
	_, hot, _, _ := hudColors(s.eq.night, 0, ground)
	r.jarvisHeardWords(s, ground, hot, line != "")
	r.turnFailedUnder(s, line)
}

// packOver draws what a look has over the turn's page beside its pictures: the header, and on the way to the
// corner or from it what the dock has.
func (r *renderer) packOver(s scene, v *turnPackView, ground color.RGBA) {
	if v.pack.Header == nil && v.pack.Dock == nil {
		return
	}
	at := r.turnPlaceIn(s, v, r.packMid(v))
	u := r.packHUDFor(s, v, s.eq, ground)
	if u != nil && !packCentered(v) {
		u.rules = false // the words are there
	}
	c := composeIn{springs: s.dock.springs(), tag: dockTag(s.dock.out.State, s.eq.phase)}
	if !packCentered(v) {
		c.springs[1] = settledSprings()[1] // as turnPlaceIn has it
	}
	if !r.packCompose(s, v, u, at, ground, c) {
		r.packHeader(u, at.mid, r.jarvisBand(""), s.now)
	}
}

// packCompose gives the GPU the frame a look's program is drawn over: the header, and what the dock has of a page
// and the look's still. False where it cannot, and the caller draws the header on the cores.
func (r *renderer) packCompose(s scene, v *turnPackView, u *packHUD, at turnPlace, ground color.RGBA, c composeIn) bool {
	if !fxOverlayReady() {
		return false
	}
	rgb := func(c color.RGBA, w float64) [4]float32 {
		return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(w)}
	}
	half := func(b image.Rectangle, w float64) [4]float32 {
		return [4]float32{float32(b.Min.X+b.Max.X) / 2, float32(b.Min.Y+b.Max.Y) / 2, float32(max(b.Dx(), 2)) / 2, float32(w)}
	}
	corner := r.dockCorner()
	p := make([][4]float32, dockParams)
	p[0] = half(at.mid, 0)
	p[1] = half(corner, jarvisScrim*(1-at.rest))
	for i, sp := range c.springs {
		p[2+i] = [4]float32{float32(sp.Target), float32(sp.A), float32(sp.B), float32(sp.Omega)}
	}
	p[5] = rgb(ground, b2f(c.layer))
	p[13] = [4]float32{float32(1 / jarvisBeat.Seconds())}
	o := &gpu.Overlay{
		Frame: gpu.FxProgram{Slot: dockSlot, Kind: gpu.FxFrame, Src: dockFrameSource}, Params: p,
		Every: 8 * time.Millisecond, For: 1500 * time.Millisecond, Kept: c.keep, Tag: c.tag,
	}
	if u != nil {
		name, word, wordHot := jarvisHUDColors(u.night, ground, u.line, u.hot, u.gain)
		p[9], p[10] = rgb(u.line, b2f(u.glows)), rgb(name, math.Mod(float64(s.now.UnixMilli())/160, 2*math.Pi))
		p[11], p[12] = rgb(word, b2f(u.blinking)), rgb(wordHot, jarvisState.beat)
		if !u.glows {
			p[10] = rgb(mix(ground, u.line, 0.75), float64(p[10][3]))
			p[11], p[12] = rgb(u.line, b2f(u.blinking)), rgb(u.line, 0)
		}
		if u.strip() {
			st := r.hudStripFor(u.layout, u.glows)
			p[6] = [4]float32{float32(st.w), float32(st.h), 1}
			p[8][3] = float32(float64(corner.Min.X+corner.Max.X)/2 - float64(st.hud.wordX) - float64(st.hud.wordW)/2)
			o.Textures = append(o.Textures, gpu.FxTexture{Slot: 0, W: st.w, H: st.h, Pix: st.pix, Gen: st.gen})
		}
		if u.rules {
			sides := jarvisSidesFor(float64(at.mid.Dx()) / 2 / jarvisReach)
			p[7] = [4]float32{float32(r.s(40) + sides.pad), float32(r.w - r.s(40) - sides.pad), float32(sides.step), float32(jarvisSideLevel * u.gain)}
			p[8][0], p[8][1], p[8][2] = float32(sides.mark), float32(sides.end), float32(sides.gapR)
		}
	}
	if at.rest > 0 {
		if st := packStillFor(v, corner.Dx(), nightNow(s.now)); st != nil {
			p[6][3] = float32(at.rest)
			o.Textures = append(o.Textures, st.texture())
		}
	}
	fxOverlaySet(o)
	dockCanvasSet(c.canvas, s.now, !c.keep)
	return true
}

// packDockCompose is dockCompose for a look of an add-on's: its program over the page the dock holds, or, in a
// frame that comes to it with the program not to be drawn, its frames.
func (r *renderer) packDockCompose(s scene, v *turnPackView, c composeIn) {
	ev := s.dock.ring
	ground := dockGround(ev)
	at := r.turnPlaceIn(s, v, r.packMid(v))
	u := r.packHUDFor(s, v, ev, ground)
	if at.rest < 1 {
		g := turnShadersNow.Load()
		if g == nil || !g.claim(r.dst, at, ev, v, s.failed != "", s.now) {
			drawTurnPackFaded(r.dst, at.at, v, ev.phase, s.failed != "", ev, s.now, at.weight())
			c.keep = false
		}
	}
	r.packCompose(s, v, u, at, ground, c)
}

// packMid is the square a look's pictures had in the middle of the screen when they were last there, for the way
// out of it and back: the turn's page has them where its words leave room.
func (r *renderer) packMid(v *turnPackView) image.Rectangle {
	if !r.packMidAt.Empty() && r.packMidGen == v.gen {
		return r.packMidAt
	}
	return packSquare(r.jarvisBand(""))
}

// packMayDock is whether an add-on's look may go into the corner at now: every phase of it is drawn by a program
// that may run. Frames are not slid.
func packMayDock(style string, now time.Time) bool {
	v := addonTurnPack(style)
	g := turnShadersNow.Load()
	if !packDocks(v) || g == nil || nightNow(now) {
		return false
	}
	id, _ := addonStyleID(style)
	return g.ready(id, v, now)
}

// packStill is the picture a look rests with, scaled to its square in the corner and made as dark as the night
// asks for, as both the cores and the GPU draw it.
type packStill struct {
	src   *image.RGBA
	side  int
	night bool
	pix   *image.RGBA
	gen   uint64
}

var packStills struct {
	mu   sync.Mutex
	last *packStill
}

func (st *packStill) texture() gpu.FxTexture {
	return gpu.FxTexture{Slot: 1, W: st.side, H: st.side, Smooth: true, Pix: st.pix.Pix, Gen: st.gen}
}

// packStillFor is the look's still in a square of side, nil for a look that has none.
func packStillFor(v *turnPackView, side int, night bool) *packStill {
	if !packDocks(v) || v.pack.Dock.Rest == "" || side <= 0 {
		return nil
	}
	src := v.frames[v.pack.Dock.Rest]
	if src == nil {
		return nil
	}
	packStills.mu.Lock()
	defer packStills.mu.Unlock()
	if st := packStills.last; st != nil && st.src == src && st.side == side && st.night == night {
		return st
	}
	st := &packStill{src: src, side: side, night: night, pix: image.NewRGBA(image.Rect(0, 0, side, side)), gen: turnShaderGen.Add(1)}
	// Scaled with every pixel counted: thin lines made many times smaller would come and go otherwise.
	picscale.CatmullRom.Scale(st.pix, containPart(src.Rect, st.pix.Rect), src, src.Rect, draw.Src)
	if night {
		for i, c := range st.pix.Pix {
			st.pix.Pix[i] = uint8(int(c) * turnNightDim / 255)
		}
	}
	packStills.last = st
	return st
}

// stillAt lays a look's still over b, with weight of its light: behind a clock in the middle of the screen.
func (r *renderer) stillAt(v *turnPackView, b image.Rectangle, weight float64) {
	if st := packStillFor(v, b.Dx(), false); st != nil {
		mask := image.NewUniform(color.Alpha{uint8(clamp01(weight)*255 + 0.5)})
		draw.DrawMask(r.dst, b, st.pix, image.Point{}, mask, image.Point{}, draw.Over)
	}
}

// restLook is what rests in the corner in the layout "command": the still of the turn look chosen where it has one,
// the Jarvis ring where the skin or the turn screen is Jarvis, and nothing for any other look. A look that docks
// and has no still leaves the corner empty.
type restLook struct {
	ring bool
	pack *turnPackView
}

func (l restLook) none() bool { return !l.ring && l.pack == nil }

func restLookNow() restLook {
	style := turnStyleValue()
	if v := addonTurnPack(style); packDocks(v) {
		if v.pack.Dock.Rest == "" {
			return restLook{}
		}
		return restLook{pack: v}
	}
	return restLook{ring: style == "jarvis" || skinBackdropName() == "jarvis"}
}

// spinStill has the GPU draw a look's still in the field, as far around as the turn is, over the page in the canvas.
func (r *renderer) spinStill(v *turnPackView, field image.Rectangle, s spinView) {
	st := packStillFor(v, field.Dx(), false)
	if st == nil {
		return
	}
	turn, speed := ringSpinAt(s.t)
	p := make([][4]float32, dockParams)
	at := [4]float32{float32(field.Min.X+field.Max.X) / 2, float32(field.Min.Y+field.Max.Y) / 2, float32(field.Dx()) / 2}
	p[0], p[1] = at, at
	p[0][3] = float32(2 * math.Pi * turn)
	for i := range 3 {
		p[2+i] = [4]float32{1, 0, 0, dockOmega}
	}
	p[6][3] = 1
	p[13][1] = float32(2 * math.Pi * speed)
	fxOverlaySet(&gpu.Overlay{
		Frame: gpu.FxProgram{Slot: dockSlot, Kind: gpu.FxFrame, Src: dockFrameSource}, Params: p, Textures: []gpu.FxTexture{st.texture()},
		Every: 8 * time.Millisecond, For: 1500 * time.Millisecond, Kept: s.keep, Tag: dockTag(dockStanding, "lingering"),
	})
}
