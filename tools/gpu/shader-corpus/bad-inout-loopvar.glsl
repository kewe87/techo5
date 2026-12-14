// A function takes the loop variable as an inout parameter and sets it.
void rewind(inout int k) {
  k = 0;
}

vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 8; i++) {
    rewind(i);
    s += 1.0;
  }
  return vec4(s);
}
