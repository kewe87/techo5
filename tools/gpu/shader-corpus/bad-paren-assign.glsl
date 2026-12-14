// The loop variable is set through parentheses, so every pass starts over.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    (i) = 0;
    s += 1.0;
  }
  return vec4(s);
}
