// A struct has a field of the bound's name.
const int N = 8;

struct S {
  int N;
};

vec4 shade(vec2 p) {
  float s = 0.0;
  S a;
  a.N = 3;
  for (int i = 0; i < N; i++) {
    s += float(a.N);
  }
  return vec4(s);
}
