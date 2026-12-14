const int N = 8;
vec4 shade(vec2 p) {
  vec2 q = (p - 0.5 * size) / (0.5 * size.x);
  float a = atan(q.y, q.x) + time * prm0.x;
  float r = length(q);
  float w = 0.04 + 0.06 * level;
  float ring = smoothstep(w, 0.0, abs(r - 0.7));
  vec4 t = texture2D(t0, vec2(a / 6.2832 + 0.5, 0.5));
  return vec4(t.rgb * ring, ring) * prm0.y;
}
