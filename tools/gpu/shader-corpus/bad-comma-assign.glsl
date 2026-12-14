// The loop variable is set inside a comma expression.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    int k = (0, i = 0);
    s += float(k) + 1.0;
  }
  return vec4(s);
}
