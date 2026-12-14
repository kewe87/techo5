// An overload of a built-in's name with a body that costs nothing: a call of sin(s) still costs what the
// built-in does, so this is three statements of dear calls in a loop of 32.
float sin(float a, float b) {
  return a;
}

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 32; i++) {
    s += sin(s) + sin(s) + sin(s) + sin(s) + sin(s) + sin(s);
    s += sin(s) + sin(s) + sin(s) + sin(s) + sin(s) + sin(s);
    s += sin(s) + sin(s) + sin(s) + sin(s) + sin(s) + sin(s);
  }
  return vec4(s);
}
