// The loop is bounded by N, a global const 8, but N is declared again in the function as a number that
// comes from the pixel: the compiler takes the loop to that.
const int N = 8;

vec4 shade(vec2 p) {
  float s = 0.0;
  int N = int(p.x) * 100000;
  for (int i = 0; i < N; i++) {
    s += 1.0;
  }
  return vec4(s);
}
