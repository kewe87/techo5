// Loops of 8 in 8 weigh 8 + 64, and a loop of 16 after them 16 more.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    for (int j = 0; j < 8; j++) {
      s += float(i * j) * 0.01;
    }
  }
  for (int i = 0; i < 16; i++) {
    s += bands[i];
  }
  return vec4(s * 0.01);
}
