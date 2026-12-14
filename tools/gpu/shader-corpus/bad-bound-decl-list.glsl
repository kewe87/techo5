// N is declared again beside another name in one declaration.
const int N = 8;

vec4 shade(vec2 p) {
  float s = 0.0;
  int a = 1, N = int(p.x) * 100000;
  for (int i = 0; i < N; i++) {
    s += float(a);
  }
  return vec4(s);
}
