// The loop variable is moved by a compound assignment through parentheses.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    (i) += 1;
    s += 1.0;
  }
  return vec4(s);
}
