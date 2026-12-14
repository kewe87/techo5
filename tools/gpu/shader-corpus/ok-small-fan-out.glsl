// Calls that fan out, within the cost: g does what f does twice, shade what g does three times.
float f(float x) {
  return x * x + x;
}

float g(float x) {
  return f(x) + f(x);
}

vec4 shade(vec2 p) {
  return vec4(g(p.x) + g(p.y) + g(p.x + p.y));
}
