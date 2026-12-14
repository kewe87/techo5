// The loop variable is set by a shift assignment (GLSL ES 1.00 reserves the operator; the check says no first).
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    i <<= 1;
    s += 1.0;
  }
  return vec4(s);
}
