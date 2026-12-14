// A ring that turns while it listens.
const float TAU = 6.28318530718;
const int TICKS = 16;

float c01(float x) { return clamp(x, 0.0, 1.0); }

vec4 shade(vec2 p) {
  vec2 d = p - 0.5 * size;
  float R = 0.5 * min(size.x, size.y) / 1.24;
  float rr = length(d) / R;
  if (rr > 1.24) return vec4(0.0);
  float px = 1.0 / R;
  float a = fract(atan(d.y, d.x) / TAU + 0.25);
  float turn = time * prm0.x;
  float line = c01(0.5 - (abs(rr - 0.84) - 0.02) / px);
  float dashes = c01(0.5 + (0.35 - abs(fract((a - turn) * 10.0) - 0.5)) * TAU * rr / px);
  float ticks = 0.0;
  for (int i = 0; i < TICKS; i++) {
    float u = (float(i) + 0.5) / float(TICKS);
    float top = 0.885 + 0.085 * bands[i];
    float cov = c01(0.5 - (0.885 - rr) / px) * c01(0.5 - (rr - top) / px);
    ticks += cov * c01(1.0 - abs(a - u) * float(TICKS));
  }
  float lit = (0.6 * line + 0.4 * line * dashes + 0.7 * ticks) * prm0.y;
  vec4 tint = texture2D(t0, vec2(a, 0.5));
  return vec4(tint.rgb * lit, lit * (0.5 + 0.5 * level));
}
