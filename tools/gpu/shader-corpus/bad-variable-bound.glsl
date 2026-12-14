// A loop bounded by a number that comes from the pixel.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < int(p.x); i++) {
    s += 1.0;
  }
  return vec4(s);
}
