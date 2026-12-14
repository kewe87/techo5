// The bound's const is assigned to.
const int N = 8;

vec4 shade(vec2 p) {
  float s = 0.0;
  N = 100000;
  for (int i = 0; i < N; i++) {
    s += 1.0;
  }
  return vec4(s);
}
