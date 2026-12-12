//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// The Jarvis ring (turn_jarvis.go) drawn by the GPU, where the helper takes effects: the page is drawn
// on the cores as before, without the ring, and the ring is a frame program the GPU runs for every pixel
// of the panel over it. It is the same arithmetic as prepare and shade, a pixel's distance and angle
// from the middle, so the ring looks as it does there; what changes is who does it, and that the GPU
// goes on turning the ring between two requests from here (`since`), at the panel's own pace.
//
// The numbers it is given (p[]), four to a line:
//
//	p0  middle x and y in canvas pixels, R, bright
//	p1  the segments' turn, the coils' turn, the arcs' turn, the sweep's edge (turns, at the request)
//	p2  sweep, the breath's depth, the voice e, the ripple's flash
//	p3  voice, the beat, think, ear
//	p4  mouth, the gain, 1 (the fixed scale)
//	p5  how fast each of p1 turns, in turns a second
//	p6  the breath's phase and rate, the beat's decay a second, the flash's time constant
//	p7  the line's color, p8 the hot core's
//	p9 to p13  the 18 levels the ticks rise with
const jarvisParams = 14

const jarvisFrameSource = `
const float TAU = 6.28318530718;

float c01(float x) { return clamp(x, 0.0, 1.0); }

vec2 ringAdd(float rr, float rc, float hw, float gw, float s, float g, float px) {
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

float tickLevel(float f) {
  float lvl = 0.0;
  for (int k = 0; k < 18; k++) {
    if (float(k) == f) {
      vec4 v = p[9 + k / 4];
      int m = k - 4 * (k / 4);
      lvl = m == 0 ? v.x : (m == 1 ? v.y : (m == 2 ? v.z : v.w));
    }
  }
  return lvl;
}

vec3 fx(vec2 c) {
  vec3 base = page(c);
  vec2 d = c - p[0].xy;
  float R = p[0].z;
  float rr = length(d) / R;
  if (rr > 1.24) return base;
  float px = 1.0 / R;
  float a = fract(atan(d.y, d.x) / TAU + 0.25);
  float b = p[0].w;
  float t = since;
  float rotO = p[1].x + t * p[5].x;
  float rotI = p[1].y + t * p[5].y;
  float rotT = p[1].z + t * p[5].z;
  float sweepAt = fract(p[1].w + t * p[5].w);
  float sweep = p[2].x;
  float breath = p[2].y * sin(p[6].x + t * p[6].y);
  float e = p[2].z;
  float flash = p[2].w * exp(-t / p[6].w);
  float beat = max(0.0, p[3].y - t * p[6].z);
  float think = p[3].z;
  float ear = p[3].w;
  float mouth = p[4].x;
  float gain = p[4].y;

  float hear = e * ear;
  float say = e * mouth;
  float inner = 0.44 + 0.08 * hear + 0.01 * breath - 0.05 * beat * beat;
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
  {
    vec2 v = ringAdd(rr, 1.07, 0.005, 0.0, 0.6 * b, 0.0, px);
    acc.x += v.x * c01(0.5 + arcDashes(a, -0.6 * rotO) * circ);
  }
  if (p[4].z > 0.5) acc += ringAdd(rr, 1.21, 0.0, 0.0, 0.25, 0.0, px);

  // The ticks, rising with the voice, in the sweep's wake and all at the beat.
  if (rr > 0.885 - px && rr < 0.995) {
    float i = mod(floor(a * 72.0), 36.0);
    if (i >= 18.0) i = 35.0 - i;
    float lvl = tickLevel(i);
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
  if (p[4].z > 0.5 && rr > 1.15 - 0.05 && rr < 1.15 + 0.03) {
    float inn = 1.15 - 0.02;
    if (mod(floor(a * 120.0 + 0.5), 10.0) < 0.5) inn = 1.15 - 0.045;
    float cov = c01(0.5 - (inn - rr) / px) * c01(0.5 - (rr - 1.15 - 0.02) / px);
    if (cov > 0.0) acc.x += 0.35 * cov * c01(0.5 + inRepeat(a, -0.175 / 120.0, 120.0, 0.35) * circ);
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

  float l = (acc.x + 0.55 * acc.y) * gain;
  float h = hot * gain;
  return min(base + p[7].xyz * l + p[8].xyz * h, vec3(1.0));
}
`

// jarvisGPUOverlay is the ring at the moment st holds, for the GPU to draw: R and the middle are the
// ring's size and place on the canvas, v the turn's levels, line and hot its colors and gain how strong
// its light is (jarvisColors). The state is what jarvisNow has just worked out for now.
func jarvisGPUOverlay(cx, cy int, R float64, v *eqView, line, hot color.RGBA, gain float64, now time.Time) *gpu.Overlay {
	st := &jarvisState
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
	rgb := func(c color.RGBA) [4]float32 {
		return [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, 0}
	}
	p := make([][4]float32, jarvisParams)
	p[0] = [4]float32{float32(cx), float32(cy), float32(R), float32(look.bright)}
	p[1] = [4]float32{float32(st.rotO), float32(st.rotI), float32(st.rotT), float32(frac(t * 0.3))}
	p[2] = [4]float32{float32(look.sweep), float32(look.breathe), float32(e), float32(st.flash)}
	p[3] = [4]float32{float32(look.voice), float32(st.beat), float32(look.think), float32(look.ear)}
	p[4] = [4]float32{float32(look.mouth), float32(gain), 1, 0}
	p[5] = [4]float32{float32(spin), float32(-1.8 * spin), jarvisArcSpeed, 0.3}
	p[6] = [4]float32{float32(math.Mod(t*2.1, 2*math.Pi)), 2.1, float32(1 / jarvisBeat.Seconds()), jarvisFlash}
	p[7], p[8] = rgb(line), rgb(hot)
	for k := range 5 {
		copy(p[9+k][:], lv[k*4:k*4+4])
	}
	return &gpu.Overlay{
		Frame:  gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: jarvisFrameSource},
		Params: p,
		Every:  16 * time.Millisecond,
		For:    1500 * time.Millisecond,
		Tag:    fxStatsTag(fxStateRing, v.phase),
	}
}

// drawJarvisGPU is drawJarvis with the ring left to the GPU: the rules on the page are drawn here, the
// ring is asked of the GPU for this frame's present. False where the GPU cannot, or the ground is light
// (the lines are ink there, with no glow), and the caller draws the ring on the cores.
func drawJarvisGPU(dst *image.RGBA, band image.Rectangle, v *eqView, failed bool, now time.Time, ground color.RGBA) bool {
	line, hot, glows, gain := jarvisColors(v.night, jarvisState.look.warn, ground)
	if !glows || !fxOverlayReady() {
		return false
	}
	t := float64(now.UnixMilli()%(1<<40)) / 1000
	jarvisNow(jarvisFor(v.phase, failed), v.phase, now, t)
	st := &jarvisState
	line, hot, glows, gain = jarvisColors(v.night, st.look.warn, ground)
	R := max(math.Round(float64(keptBand(band).Dy())*jarvisBandOf), 8)
	cx, cy := (band.Min.X+band.Max.X)/2, (band.Min.Y+band.Max.Y)/2
	jarvisRules(dst, band, cx, cy, R, line, glows, gain)
	fxOverlaySet(jarvisGPUOverlay(cx, cy, R, v, line, hot, gain, now))
	return true
}
