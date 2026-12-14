// A global const bounds three loops, once with <= and once with a step, and is read in an expression.
const int N = 8;

float f(float a) {
  for (int k = 0; k < N; k += 2) {
    a += 0.01;
  }
  return a;
}

vec4 shade(vec2 p) {
  float x = 0.0;
  for (int i = 0; i <= N; i++) {
    x += f(1.0);
  }
  for (int i = 0; i < N; i++) {
    x += float(N) * 0.001;
  }
  return vec4(x * 0.01);
}
