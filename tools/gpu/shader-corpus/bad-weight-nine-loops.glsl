// Nine loops of 32 in a row weigh 288, 32 more than the loops of a program may.
vec4 shade(vec2 p) {
  float s = 0.0;
  for (int a = 0; a < 32; a++) { s += 1.0; }
  for (int b = 0; b < 32; b++) { s += 1.0; }
  for (int c = 0; c < 32; c++) { s += 1.0; }
  for (int d = 0; d < 32; d++) { s += 1.0; }
  for (int e = 0; e < 32; e++) { s += 1.0; }
  for (int f = 0; f < 32; f++) { s += 1.0; }
  for (int g = 0; g < 32; g++) { s += 1.0; }
  for (int h = 0; h < 32; h++) { s += 1.0; }
  for (int k = 0; k < 32; k++) { s += 1.0; }
  return vec4(s);
}
