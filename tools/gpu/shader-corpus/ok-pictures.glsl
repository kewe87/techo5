// The pictures it may read, and a loop over them by a literal bound.
vec4 shade(vec2 p) {
  vec2 uv = p / size;
  vec4 c = texture2D(t0, uv) + texture2D(t1, uv) + texture2D(t2, uv) + texture2D(t3, uv);
  for (int i = 0; i < 4; i++) {
    c += texture2D(t0, uv + vec2(float(i) * 0.01, 0.0));
  }
  return c * 0.1;
}
