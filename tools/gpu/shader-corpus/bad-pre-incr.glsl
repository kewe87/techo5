// The loop variable is counted before it is used.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    ++i;
    s += 1.0;
  }
  return vec4(s);
}
