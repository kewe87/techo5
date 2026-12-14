// Names that look like the ones the rules watch but are not a loop's: a parameter and a local of the
// loop variable's name in other functions, a const that no loop is bounded by declared again, names that
// only start like words that are not allowed, and loop and picture words in comments:
// while (x) { } for (int z = 0; z < 99; z++) texture2DLod(t0, p, 0.0)
const int N = 8;

float lerp3(int i, float a) {
  float gloss = a * float(i);
  return gloss;
}

float use(float x) {
  int N = 3;
  return x * float(N);
}

vec4 shade(vec2 p) {
  float textureful = 0.0, faded = 1.0;
  for (int i = 0; i < 4; i++) {
    textureful += lerp3(i, faded) + use(float(i));
  }
  /* for (int i = 0; i < 100000; i++) { i = 0; } */
  return vec4(textureful * 0.01);
}
