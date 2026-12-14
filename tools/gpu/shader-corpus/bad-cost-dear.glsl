// One loop of 32 with twenty dear calls in it: the loop is within its limits, the cost is not.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 32; i++) {
    s += sin(s) + cos(s) + tan(s) + pow(s, s);
    s += sin(s) + cos(s) + tan(s) + pow(s, s);
    s += sin(s) + cos(s) + tan(s) + pow(s, s);
    s += sin(s) + cos(s) + tan(s) + pow(s, s);
    s += sin(s) + cos(s) + tan(s) + pow(s, s);
  }
  return vec4(s);
}
