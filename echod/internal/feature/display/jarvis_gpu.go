//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The Jarvis screen drawn by the GPU, where the helper takes effects: the compositor. The page is drawn on
// the cores as before, but only the page's layer (the ground, or the page an answer brought), and a frame
// program the GPU runs for every pixel of the panel puts the screen together over it: the page's layer
// faded in by `reveal`, the header and the rules either side of the ring, a shade behind the ring, and the
// ring, which goes from the middle of the screen to the corner as the dock's spring goes from 0 to 1. The
// ring itself is the same arithmetic as prepare and shade, a pixel's distance and angle from the middle, so
// it looks as it does there; what changes is who does it, and that the GPU goes on turning it between two
// requests from here (`since`), at the panel's own pace.
//
// Everything that moves does so from `since` on the GPU and is worked out there from numbers that are given
// at the request and hold until the next: the springs (a critically damped spring has a closed form,
// dock_spring.go), the voice (the levels are eased from where they were shown to where they are going, so
// that each frame the GPU draws between two requests has a level of its own and the ring answers the voice
// at the panel's rate and not at the request's), the turns, the breath, the beat and the ripple.
//
// The numbers it is given (p[]), four to a line:
//
//	p0  the full ring's middle x and y in canvas pixels, its R, bright
//	p1  the segments' turn, the coils' turn, the arcs' turn, the sweep's edge (turns, at the request)
//	p2  sweep, the breath's depth, the voice's energy it is going to, the ripple's flash
//	p3  voice, the beat, think, ear
//	p4  mouth, the gain, 1 (the fixed scale), how far it is the ring at rest (jarvisRestMix)
//	p5  how fast each of p1 turns, in turns a second
//	p6  the breath's phase and rate, the beat's decay a second, the flash's time constant
//	p7  the line's color, p8 the hot core's
//	p9 to p13  the 18 levels the voice is going to
//	p14 the dock's spring k, p15 f (how much of the ring is there), p16 pv (the page's dip): target, a, b, w,
//	    x(t) = target + (a + b t) e^(-w t)
//	p17 the ground's color, and 1 where the canvas is a page's layer to be faded in over it, 0 where the
//	    canvas is the screen as it is (the ground drawn on the cores, the failed line)
//	p18 the small ring's middle x and y, its R, how dark the shade behind it goes
//	p19 the header's strip: its width and height in pixels, 1 when the GPU draws the header, the lamp's
//	    phase at the request
//	p20 the rules: where they run out to either side (x), how far apart their marks are, their light
//	p21 the rules' marks' and ends' height, how far from the ring's middle they begin (in R), how far the
//	    word moves to the corner
//	p22 the energy it came from, 1 where the lamp blinks, how fast the levels are eased (seconds), 0
//	p23 to p27  the 18 levels it came from
//	p28 the name's color, p29 the word's, p30 the word's at the beat
//
// t0 is the header's strip (jarvisStrip). That is 31 lines of numbers, and the helper takes 32.
//
// The film's details (design 3.5) need no other change than what is free here: a scan line on the way in, the
// page sliding up, the word flying into the ring, the frame's brackets and the core blinking out are all
// functions of k, f and pv, which the program has; the one that is not, the pulse as the ring arrives, needs
// when that was, and has p31, the last line the helper takes, and p4.w, p22.w and the two free numbers of the
// last line of each set of levels (p13, p27) for the details' strengths.
const jarvisParams = 31

const jarvisFrameSource = `
const float TAU = 6.28318530718;

float c01(float x) { return clamp(x, 0.0, 1.0); }

float spring(vec4 s, float t) { return s.x + (s.y + s.z * t) * exp(-s.w * t); }

vec2 ringAdd(float rr, float rc, float hw, float gw, float s, float g, float px) {
  if (gw > 0.0) gw = max(gw, 1.5 * px);
  if (abs(rr - rc) > hw + max(gw * 3.0, 2.0 * px)) return vec2(0.0);
  float h = max(hw, 0.6 * px);
  float d = (abs(rr - rc) - h) / px;
  float cov = c01(0.5 - d);
  float glow = 0.0;
  if (gw > 0.0) {
    float q = d > 0.0 ? d * px / gw : 0.0;
    if (q < 3.0) {
      float fall = 1.0 - q / 3.0;
      glow = fall * fall / (1.0 + q * q);
    }
  }
  return vec2(s * cov, g * glow);
}

float inRepeat(float a, float rot, float n, float duty) {
  float u = fract((a - rot) * n);
  float inn = min(u, duty - u);
  if (u > duty) inn = -min(u - duty, 1.0 - u);
  return inn / n;
}

float dashIn(float u, float a, float b) { return min(u - a, b - u); }

float outerDashes(float a, float rot) {
  float u = fract(a - rot);
  float best = dashIn(u, 0.0, 0.17);
  best = max(best, dashIn(u, 0.2, 0.25));
  best = max(best, dashIn(u, 0.28, 0.45));
  best = max(best, dashIn(u, 0.5, 0.53));
  best = max(best, dashIn(u, 0.56, 0.74));
  best = max(best, dashIn(u, 0.78, 0.92));
  best = max(best, dashIn(u, 0.95, 0.97));
  return best;
}

float arcDashes(float a, float rot) {
  float u = fract(a - rot);
  return max(dashIn(u, 0.05, 0.2), dashIn(u, 0.55, 0.7));
}

float tickLevel(float f, float vs) {
  float lvl = 0.0;
  for (int k = 0; k < 18; k++) {
    if (float(k) == f) {
      vec4 a = p[23 + k / 4];
      vec4 b = p[9 + k / 4];
      int m = k - 4 * (k / 4);
      float x = m == 0 ? a.x : (m == 1 ? a.y : (m == 2 ? a.z : a.w));
      float y = m == 0 ? b.x : (m == 1 ? b.y : (m == 2 ? b.z : b.w));
      lvl = mix(x, y, vs);
    }
  }
  return lvl;
}

// One side of the rules: the line from a to b along the ring's middle row, a mark every stp from a, and a
// taller one at each end.
float ruleSide(float xi, float dy, float a, float b, float al, float stp, float mark, float endH) {
  if (b - a < stp) return 0.0;
  float v = 0.0;
  if (xi >= a && xi < b && dy < 0.5) v += al;
  if (xi >= a && xi <= b && dy <= mark && mod(xi - a, stp) < 0.5) v += al * 0.8;
  if ((abs(xi - a) < 0.5 || abs(xi - b) < 0.5) && dy <= endH) v += al * 1.3;
  return v;
}

vec3 fx(vec2 c) {
  float t = since;
  float kk = spring(p[14], t);
  float ff = c01(spring(p[15], t));
  float pv = c01(spring(p[16], t));

  // Where the ring is and how big: a straight way for its middle, and its size as the ratio of the two,
  // so it shrinks evenly.
  vec2 ctr = mix(p[0].xy, p[18].xy, kk);
  float R = exp(mix(log(p[0].z), log(p[18].z), kk));

  // The page's layer, or the screen as drawn.
  float reveal = smoothstep(0.30, 0.90, kk) * pv;
  vec3 ground = p[17].xyz;
  vec3 base;
  if (p[17].w > 0.5) {
    base = ground;
    if (reveal > 0.001) base = mix(ground, page(c), reveal);
  } else {
    base = page(c);
  }

  vec2 d = c - ctr;
  float rr = length(d) / R;
  float px = 1.0 / R;
  float b = p[0].w;
  float beat = max(0.0, p[3].y - t * p[6].z);

  // A shade behind the ring, or its glow is lost on a light page.
  float scrim = smoothstep(0.35, 0.90, kk) * ff * p[18].w;
  if (scrim > 0.0) base *= 1.0 - scrim * (1.0 - smoothstep(1.15, 1.45, rr));

  // The header and the rules: the first thing the ring takes with it, gone by half the way.
  vec3 hudAdd = vec3(0.0);
  float hud = (1.0 - smoothstep(0.0, 0.5, kk)) * ff;
  if (hud > 0.001 && p[19].z > 0.5) {
    vec3 wcol = mix(p[29].xyz, p[30].xyz, min(beat, 1.0));
    if (c.y < p[19].y) {
      float u = c.y / p[19].y;
      vec4 m = texture2D(t0, vec2(c.x / p[19].x, u));
      float wx = (c.x - kk * p[21].w) / p[19].x;
      float wm = 0.0;
      if (wx >= 0.0 && wx < 1.0) wm = texture2D(t0, vec2(wx, u)).g;
      base = mix(base, p[28].xyz, m.r * hud);
      base = mix(base, wcol, wm * hud);
      float lamp = p[22].y > 0.5 ? 0.55 + 0.45 * sin(p[19].w + t / 0.16) : 1.0;
      hudAdd += wcol * (m.a * lamp * hud);
      hudAdd += p[7].xyz * (m.b * hud);
    }
    float yi = floor(ctr.y + 0.5);
    float dy = abs(floor(c.y) - yi);
    if (dy <= p[21].y) {
      float xi = floor(c.x);
      float gap = floor(p[21].z * R);
      float cxi = floor(ctr.x + 0.5);
      float inL = cxi - gap;
      float inR = cxi + gap;
      float outL = floor(mix(p[20].x, ctr.x, kk) + 0.5);
      float outR = floor(mix(p[20].y, ctr.x, kk) + 0.5);
      float v = ruleSide(xi, dy, outL, inL, p[20].w, p[20].z, p[21].x, p[21].y) +
                ruleSide(xi, dy, inR, outR, p[20].w, p[20].z, p[21].x, p[21].y);
      hudAdd += p[7].xyz * (v * hud);
    }
  }

  vec3 outc = base;
  if (rr <= 1.24 && ff > 0.001) {
    float a = fract(atan(d.y, d.x) / TAU + 0.25);
    float rotO = p[1].x + t * p[5].x;
    float rotI = p[1].y + t * p[5].y;
    float rotT = p[1].z + t * p[5].z;
    float sweepAt = fract(p[1].w + t * p[5].w);
    float sweep = p[2].x;
    float breath = p[2].y * sin(p[6].x + t * p[6].y);
    float flash = p[2].w * exp(-t / p[6].w);
    float think = p[3].z;
    float ear = p[3].w;
    float mouth = p[4].x;
    float gain = p[4].y;

    // The voice, eased from where it was shown at the request to where it is going, so that each frame
    // the GPU draws between two requests has a voice of its own; louder in the corner, where the ring is
    // small.
    float vs = 1.0 - exp(-t / max(p[22].z, 0.001));
    float e = mix(p[22].x, p[2].z, vs);
    float vk = 1.0 + 0.8 * kk;
    float hear = e * ear * vk;
    float say = e * mouth * vk;
    float amp = max(0.08 * hear, min(hear, 1.0) * 2.5 * px);
    // A small ring leaves out its finest parts, but not the ring at rest: the CPU's has them.
    float lodScale = mix(smoothstep(50.0, 70.0, R), 1.0, p[4].w);
    float lodArc = mix(smoothstep(40.0, 55.0, R), 1.0, p[4].w);

    float inner = 0.44 + amp + 0.01 * breath - 0.05 * beat * beat;
    float mainR = 0.84 * (1.0 + 0.018 * breath) + 0.015 * hear + 0.03 * say;
    float ripple = 0.84 + 0.34 * (1.0 - flash);
    float outR = 1.0 - beat;
    float heardR = 0.44 + 0.76 * (1.0 - (1.0 - outR) * (1.0 - outR));
    float circ = TAU * rr / px;
    float soft = circ * px / 0.05;

    vec2 acc = vec2(0.0);
    float hot = 0.0;

    float q = rr / (0.30 * (1.0 + 0.1 * hear + 0.3 * say + 0.15 * beat));
    if (q < 1.0) {
      float f = 1.0 - q;
      hot += f * f * (0.55 + 0.2 * hear + 0.6 * say + 0.9 * beat) * b;
      acc.y += f * (0.4 + 0.4 * say + 0.6 * beat) * b;
    }
    acc += ringAdd(rr, 0.30, 0.006, 0.03, 0.55 * b, 0.2 * b, px);
    acc += ringAdd(rr, inner, 0.012 + 0.028 * hear + 0.012 * beat, 0.06 + 0.06 * beat,
                   (0.5 + 0.5 * hear + 0.8 * beat) * b, (0.25 + 0.5 * hear + 1.4 * beat) * b, px);
    acc += ringAdd(rr, 0.56, 0.0, 0.0, 0.45 * b, 0.0, px);
    if (think > 0.01) {
      vec2 v = ringAdd(rr, 0.56, 0.016, 0.06, think * b, think * b, px);
      float inA = inRepeat(a, rotT, 3.0, 0.2);
      acc += vec2(v.x * c01(0.5 + inA * circ), v.y * c01(0.5 + inA * soft));
    }
    acc += ringAdd(rr, 0.68 - 0.058, 0.0, 0.0, 0.3 * b, 0.0, px);
    acc += ringAdd(rr, 0.68 + 0.058, 0.0, 0.0, 0.3 * b, 0.0, px);
    {
      vec2 v = ringAdd(rr, 0.68, 0.04, 0.025, 0.5 * b, 0.15 * b, px);
      float inC = inRepeat(a, rotI, 10.0, 0.7);
      acc += vec2(v.x * c01(0.5 + inC * circ), v.y * c01(0.5 + inC * soft));
    }
    acc += ringAdd(rr, mainR, 0.02 + 0.006 * hear + 0.02 * say, 0.07 + 0.09 * say, b, (0.36 + 0.12 * hear + 0.9 * say) * b, px);
    if (flash > 0.01) acc += ringAdd(rr, ripple, 0.008, 0.05, 0.6 * flash, 0.5 * flash, px);
    if (beat > 0.01) acc += ringAdd(rr, heardR, 0.012, 0.08, beat, 1.2 * beat, px);
    {
      vec2 v = ringAdd(rr, 1.0, 0.016, 0.025, 0.85 * b, 0.3 * b, px);
      float inO = outerDashes(a, rotO);
      acc += vec2(v.x * c01(0.5 + inO * circ), v.y * c01(0.5 + inO * soft));
    }
    if (lodArc > 0.0) {
      vec2 v = ringAdd(rr, 1.07, 0.005, 0.0, 0.6 * b, 0.0, px);
      acc.x += v.x * c01(0.5 + arcDashes(a, -0.6 * rotO) * circ) * lodArc;
    }
    if (p[4].z > 0.5 && lodScale > 0.0) acc += ringAdd(rr, 1.21, 0.0, 0.0, 0.25 * lodScale, 0.0, px);

    // The ticks, rising with the voice, in the sweep's wake and all at the beat.
    if (rr > 0.885 - px && rr < 0.995) {
      float i = mod(floor(a * 72.0), 36.0);
      if (i >= 18.0) i = 35.0 - i;
      float lvl = tickLevel(i, vs);
      if (think > 0.01) {
        float dd = fract(sweepAt - a);
        if (dd < 0.3) {
          float f = 1.0 - dd / 0.3;
          lvl = max(lvl, think * f * f);
        }
      }
      lvl = max(lvl, beat);
      float top = 0.885 + 0.012 + 0.085 * lvl;
      float cov = c01(0.5 - (0.885 - rr) / px) * c01(0.5 - (rr - top) / px);
      if (cov > 0.0) {
        cov *= c01(0.5 + inRepeat(a, 0.0, 72.0, 0.45) * circ);
        acc.x += 0.7 * cov * b;
        acc.y += 0.2 * cov * b;
      }
    }
    // The fixed scale: a mark every 3 degrees and a long one every 30.
    if (p[4].z > 0.5 && lodScale > 0.0 && rr > 1.15 - 0.05 && rr < 1.15 + 0.03) {
      float inn = 1.15 - 0.02;
      if (mod(floor(a * 120.0 + 0.5), 10.0) < 0.5) inn = 1.15 - 0.045;
      float cov = c01(0.5 - (inn - rr) / px) * c01(0.5 - (rr - 1.15 - 0.02) / px);
      if (cov > 0.0) acc.x += 0.35 * cov * lodScale * c01(0.5 + inRepeat(a, -0.175 / 120.0, 120.0, 0.35) * circ);
    }
    // The sweep, scanning around while it thinks: a bright edge and a fading wake behind it.
    if (sweep > 0.01 && rr > 0.3 && rr < 1.05) {
      float dd = fract(sweepAt - a);
      if (dd < 0.2) {
        float f = 1.0 - dd / 0.2;
        acc.y += sweep * 0.75 * f * f;
        float dp = dd * circ;
        if (dp < 1.5) acc.x += sweep * 0.7 * (1.5 - dp) / 1.5;
      }
    }

    // In the corner the ring is as bright as it is at its best, whatever it was in the middle.
    float boost = mix(1.0, max(1.0, 0.8 / max(b * gain, 0.05)), kk);
    float l = (acc.x + 0.55 * acc.y) * gain * boost * ff;
    float h = hot * gain * boost * ff;
    outc = base + p[7].xyz * l + p[8].xyz * h;
  }
  return min(outc + hudAdd, vec3(1.0));
}
`

// jarvisOverlayIn is everything the compositor's numbers are made of.
type jarvisOverlayIn struct {
	// The full ring's middle and scale, and the corner's (the middle of its square and its scale).
	cx, cy int
	R      float64
	corner image.Rectangle
	v      *eqView
	// The ring's colors by what the ground is, the ground, and the header's.
	line, hot color.RGBA
	gain      float64
	ground    color.RGBA
	failed    bool
	now       time.Time

	// The dock's springs k, f and pv at the request, and whether the canvas is a page's layer to be faded in,
	// or is kept as it is (not drawn again, nor copied).
	springs [3]dockSpringParams
	layer   bool
	keep    bool

	// The header: its strip, and the layout of what is drawn from it; nil where the cores draw it.
	strip *jarvisStrip
	band  image.Rectangle
	// tag is what the GPU counts the frames under (fxStatsTag).
	tag uint32

	// rest is how far the ring is on its way to the ring at rest, or from it (page_ring.go): 0 for a ring
	// that is not, 1 for the CPU's ring at its stand. cornerR, where it is not 0, is the scale of the
	// ring in the corner, which the corner's size says otherwise.
	rest    float64
	cornerR float64
}

// jarvisScrim is how dark the shade behind the ring in the corner goes over a page.
const jarvisScrim = 0.55

// jarvisVoiceTau is how long, in seconds, the voice takes to come most of the way to a new level on the
// GPU: shorter than two requests' time, so it is not behind, longer than a frame, so it moves in each.
const jarvisVoiceTau = 0.04

// jarvisGPUOverlay is the screen at the moment st holds, for the GPU to draw. The state is what jarvisNow
// has just worked out for now.
func jarvisGPUOverlay(in jarvisOverlayIn) *gpu.Overlay {
	st := &jarvisState
	now, v := in.now, in.v
	t := float64(now.UnixMilli()%(1<<40)) / 1000
	look := st.look
	spin := look.spin
	e := turnEnergy(v) * look.voice
	var lv [20]float32
	if n := len(v.level); n > 0 {
		for i := range 18 {
			lv[i] = float32(v.level[min(i*n/18, n-1)] * look.voice)
		}
	}
	prev, ePrev := jarvisVoiceEase(now, lv, float32(e))
	rgb := func(c color.RGBA) [4]float32 {
		return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, 0}
	}
	p := make([][4]float32, jarvisParams)
	p[0] = [4]float32{float32(in.cx), float32(in.cy), float32(in.R), float32(look.bright)}
	p[1] = [4]float32{float32(st.rotO), float32(st.rotI), float32(st.rotT), float32(frac(t * 0.3))}
	p[2] = [4]float32{float32(look.sweep), float32(look.breathe), float32(e), float32(st.flash)}
	p[3] = [4]float32{float32(look.voice), float32(st.beat), float32(look.think), float32(look.ear)}
	p[4] = [4]float32{float32(look.mouth), float32(in.gain), 1, 0}
	p[5] = [4]float32{float32(spin), float32(-1.8 * spin), jarvisArcSpeed, 0.3}
	p[6] = [4]float32{float32(math.Mod(t*2.1, 2*math.Pi)), 2.1, float32(1 / jarvisBeat.Seconds()), jarvisFlash}
	p[7], p[8] = rgb(in.line), rgb(in.hot)
	for k := range 5 {
		copy(p[9+k][:], lv[k*4:k*4+4])
		copy(p[23+k][:], prev[k*4:k*4+4])
	}
	for i, s := range in.springs {
		p[14+i] = [4]float32{float32(s.Target), float32(s.A), float32(s.B), float32(s.Omega)}
	}
	layer := float32(0)
	if in.layer {
		layer = 1
	}
	p[17] = [4]float32{float32(in.ground.R) / 255, float32(in.ground.G) / 255, float32(in.ground.B) / 255, layer}
	cc := in.corner
	cornerR := float64(cc.Dx()) / 2 / jarvisReach
	if in.cornerR > 0 {
		cornerR = in.cornerR
	}
	p[18] = [4]float32{float32(cc.Min.X+cc.Max.X) / 2, float32(cc.Min.Y+cc.Max.Y) / 2, float32(cornerR), jarvisScrim}
	p[22] = [4]float32{ePrev, 0, jarvisVoiceTau, 0}

	o := &gpu.Overlay{
		Frame:  gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: jarvisFrameSource},
		Params: p,
		Every:  8 * time.Millisecond,
		For:    1500 * time.Millisecond,
		Kept:   in.keep,
		Tag:    in.tag,
	}
	if s := in.strip; s != nil {
		h := s.hud
		sides := jarvisSidesFor(in.R)
		name, word, wordHot := jarvisHUDColors(in.v.night, in.ground, in.line, in.hot, in.gain)
		blink := float32(0)
		if v.phase == "listening" {
			blink = 1
		}
		p[19] = [4]float32{float32(s.w), float32(s.h), 1, float32(math.Mod(float64(now.UnixMilli())/160, 2*math.Pi))}
		p[20] = [4]float32{float32(in.band.Min.X + sides.pad), float32(in.band.Max.X - sides.pad), float32(sides.step), float32(jarvisSideLevel * in.gain)}
		p[21] = [4]float32{float32(sides.mark), float32(sides.end), 1.32, float32(float64(cc.Min.X+cc.Max.X)/2 - float64(h.wordX) - float64(h.wordW)/2)}
		p[22][1] = blink
		p[28], p[29], p[30] = rgb(name), rgb(word), rgb(wordHot)
		o.Textures = []gpu.FxTexture{{Slot: 0, W: s.w, H: s.h, Pix: s.pix, Gen: s.gen}}
	}
	jarvisRestMix(p, in.rest, now)
	return o
}

// jarvisHUDColors are the header's: the name quieter than the word, and the word at the beat, as the
// cores draw them (jarvisInks); at night the word does not flare.
func jarvisHUDColors(night bool, ground, line, hot color.RGBA, gain float64) (name, word, wordHot color.RGBA) {
	name = mix(ground, line, 0.3+0.3*gain)
	word = mix(ground, line, 0.4+0.6*gain)
	wordHot = hot
	if night {
		wordHot = word
	}
	return
}

// The voice as the GPU eases it: the levels it was going to at the last request, and where they were
// shown when this one was made. Eased with the same time constant on both sides, so what the next request
// starts from is what the GPU was showing when it came.
var jarvisVoice struct {
	set        bool
	at         time.Time
	prev, tgt  [20]float32
	ePrev, eTg float32
}

// jarvisVoiceEase is the levels the GPU shows at now, which the request being made starts its easing from,
// and takes lv and e as the ones to ease to. The first, or after a pause, they are where they are going.
func jarvisVoiceEase(now time.Time, lv [20]float32, e float32) (prev [20]float32, ePrev float32) {
	st := &jarvisVoice
	dt := now.Sub(st.at).Seconds()
	if !st.set || dt <= 0 || dt > 1.5 {
		prev, ePrev = lv, e
	} else {
		vs := float32(1 - math.Exp(-dt/jarvisVoiceTau))
		for i := range prev {
			prev[i] = st.prev[i] + (st.tgt[i]-st.prev[i])*vs
		}
		ePrev = st.ePrev + (st.eTg-st.ePrev)*vs
	}
	st.prev, st.tgt, st.ePrev, st.eTg, st.at, st.set = prev, lv, ePrev, e, now, true
	return
}
