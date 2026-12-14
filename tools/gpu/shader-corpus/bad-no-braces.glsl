// A loop with no braces round its body.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int i = 0; i < 4; i++) s += 1.0;
  return vec4(s);
}
