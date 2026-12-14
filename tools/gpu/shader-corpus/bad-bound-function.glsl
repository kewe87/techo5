// A function has the bound's name.
const int N = 8;

float N(float x) {
  return x;
}

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < N; i++) {
    s += 1.0;
  }
  return vec4(s);
}
