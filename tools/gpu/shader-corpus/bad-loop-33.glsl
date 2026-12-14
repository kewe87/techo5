// A loop of 33 runs: one more than one may have.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 33; i++) {
    s += 1.0;
  }
  return vec4(s);
}
