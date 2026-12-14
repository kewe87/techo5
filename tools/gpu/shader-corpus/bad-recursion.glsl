// A function that calls itself.
float f(float x) {
  return x > 0.0 ? f(x - 1.0) : 0.0;
}

vec4 shade(vec2 p) {
  return vec4(f(p.x));
}
