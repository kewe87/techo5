// N is declared again as a float beside another name, in another function than the loop (a name of the
// bound is read only wherever it stands in the source, whatever it would be there).
const int N = 8;

float g(float x) {
  float a, N;
  a = x;
  N = x;
  return a + N;
}

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < N; i++) {
    s += g(1.0);
  }
  return vec4(s);
}
