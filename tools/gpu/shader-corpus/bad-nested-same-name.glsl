// An inner loop reuses the outer loop's variable name.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    for (int i = 0; i < 8; i++) {
      s += 1.0;
    }
  }
  return vec4(s);
}
