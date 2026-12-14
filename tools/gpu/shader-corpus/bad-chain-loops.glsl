// a calls b in a loop of 32, and b calls c in a loop of 32: the loops weigh 64, but c runs 1024 times.
float c(float x) {
  return x * x + x;
}

float b(float x) {
  float s = 0.0;
  for (int j = 0; j < 32; j++) {
    s += c(x);
  }
  return s;
}

float a(float x) {
  float s = 0.0;
  for (int k = 0; k < 32; k++) {
    s += b(x);
  }
  return s;
}

vec4 shade(vec2 p) {
  return vec4(a(p.x));
}
