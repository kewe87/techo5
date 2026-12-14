// The loop is bounded by N, a global const 8, but the function takes a parameter of that name, and is
// called with a number that comes from the pixel.
const int N = 8;

float f(int N) {
  float s = 0.0;
  for (int i = 0; i < N; i++) {
    s += 1.0;
  }
  return s;
}

vec4 shade(vec2 p) {
  return vec4(f(int(p.x) * 100000));
}
