// A while loop.
vec4 shade(vec2 p) {
  float s = 0.0;
  while (s < 3.0) {
    s += 1.0;
  }
  return vec4(s);
}
