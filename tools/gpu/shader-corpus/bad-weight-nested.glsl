// Loops of 8 in 8 in 8 weigh 8 + 64 + 512.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    for (int j = 0; j < 8; j++) {
      for (int k = 0; k < 8; k++) {
        s += 1.0;
      }
    }
  }
  return vec4(s);
}
