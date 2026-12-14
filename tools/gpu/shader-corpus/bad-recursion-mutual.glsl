// Two functions that call one another.
float g(float x);

float f(float x) {
  return x > 0.0 ? g(x - 1.0) : 0.0;
}

float g(float x) {
  return x > 0.0 ? f(x - 1.0) : 0.0;
}

vec4 shade(vec2 p) {
  return vec4(f(p.x));
}
