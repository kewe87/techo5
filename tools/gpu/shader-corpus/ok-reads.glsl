// Every way a loop variable is read: converted, compared, indexed by, given to a call, in an
// arithmetic expression and a condition, and a nested loop bounded by a literal beside it.
float pick(int k, float a, float b) {
  return k > 2 ? a : b;
}

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 16; i++) {
    float u = (float(i) + 0.5) / 16.0;
    s += bands[i] * u;
    s += pick(i, 1.0, 2.0);
    if (i == 3 || i >= 12) {
      s -= 0.25;
    }
    int k = 2 * i + 1;
    s += float(k) * 0.5;
    for (int j = 0; j < 4; j++) {
      s += float(i + j) * 0.001;
    }
  }
  return vec4(s * 0.01);
}
