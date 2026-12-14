// A function whose definition is also that of its return type: its body is costed all the same, whatever
// stands before its name (Mesa does not take this form, another compiler may).
struct S {
  float a;
} heavy(float x) {
  float s = x;
  for (int i = 0; i < 32; i++) {
    s += sin(s) + cos(s) + tan(s) + pow(s, s) + sin(s) + cos(s) + tan(s) + pow(s, s);
  }
  for (int j = 0; j < 32; j++) {
    s += sin(s) + cos(s) + tan(s) + pow(s, s) + sin(s) + cos(s) + tan(s) + pow(s, s);
  }
  return S(s);
}

vec4 shade(vec2 p) {
  return vec4(heavy(p.x).a);
}
