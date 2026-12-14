// pulse: a calm ring round a point, for the rain map's home point. The page draws the point (a dot) as a
// still and keeps drawing it; this lays only rings round it, two at a time, each born at the dot, widening
// and fading in six seconds, the second half a period behind the first. The picture's middle is the point.
//
// prm0 = (0, start value, strength, night),  prm1 = the rings' color,  prm2 = the halo's color.
// Nothing flashes: a ring appears and goes out over seconds, and two of them are always on their way, so the
// brightness of the whole stays about the same. Six seconds divide the hour.

const float TAU = 6.28318530718;

float c01(float x) { return clamp(x, 0.0, 1.0); }

vec4 shade(vec2 p) {
  float side = min(size.x, size.y);
  vec2 d = (p - 0.5 * size) / side;
  float r = length(d);
  float w = max(1.5 / side, 0.012);
  float ring = 0.0;
  float halo = 0.0;
  for (int i = 0; i < 2; i++) {
    float t = fract(time / 6.0 + 0.5 * float(i) + prm0.y * 0.001);
    float rr = 0.12 + 0.36 * (1.0 - (1.0 - t) * (1.0 - t));
    float life = (1.0 - t) * (1.0 - t) * c01(t * 10.0);
    float off = abs(r - rr);
    ring += c01(1.0 - off / w) * life;
    halo += c01(1.0 - off / (5.0 * w)) * life;
  }
  float a = (0.75 * ring + 0.22 * halo) * prm0.z * (1.0 - 0.3 * prm0.w);
  a = min(a, 1.0);
  return vec4(prm1.rgb * a, a);
}
