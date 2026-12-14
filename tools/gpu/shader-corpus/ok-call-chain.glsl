// Functions that call one another in loops, within the cost: the same chain as bad-chain-loops, with
// loops of 4 where that has loops of 32.
float c(float x) {
  return x * x + x;
}

float b(float x) {
  float s = 0.0;
  for (int j = 0; j < 4; j++) {
    s += c(x);
  }
  return s;
}

float a(float x) {
  float s = 0.0;
  for (int k = 0; k < 4; k++) {
    s += b(x);
  }
  return s;
}

vec4 shade(vec2 p) {
  return vec4(a(p.x) * 0.01);
}
