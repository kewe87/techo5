// No loop at all: each function calls the one before it eight times, so f4 does the work of 8 * 8 * 8 * 8
// calls of f0.
float f0(float x) {
  return x;
}

float f1(float x) {
  return f0(x) + f0(x) + f0(x) + f0(x) + f0(x) + f0(x) + f0(x) + f0(x);
}

float f2(float x) {
  return f1(x) + f1(x) + f1(x) + f1(x) + f1(x) + f1(x) + f1(x) + f1(x);
}

float f3(float x) {
  return f2(x) + f2(x) + f2(x) + f2(x) + f2(x) + f2(x) + f2(x) + f2(x);
}

float f4(float x) {
  return f3(x) + f3(x) + f3(x) + f3(x) + f3(x) + f3(x) + f3(x) + f3(x);
}

vec4 shade(vec2 p) {
  return vec4(f4(p.x));
}
