// A block in the body declares a variable of the loop variable's name.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    if (s >= 0.0) {
      int i = 100;
      s += float(i);
    }
  }
  return vec4(s);
}
