// Loops one after another that use the same variable name, and a loop that reads its variable.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    s += 1.0;
  }
  for (int i = 0; i < 8; i++) {
    s += float(i);
  }
  for (int i = 1; i <= 4; i += 2) {
    s += float(i) * 0.5;
  }
  return vec4(s * 0.01);
}
