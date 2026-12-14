// The bound's const is declared twice at the top, the second time with a large value.
const int N = 8;
const int N = 100000;

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < N; i++) {
    s += 1.0;
  }
  return vec4(s);
}
