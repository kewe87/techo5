// sky: what the weather does over the weather's own picture. The page draws the picture (the sun, the
// cloud) as a still and keeps drawing it; this lays only a little over it: streaks and flakes under the
// cloud, rays round the sun, veils drifting across, fog, and a seldom, weak glow of lightning far off.
//
// It is given nothing but numbers:  prm0 = (state, start value, strength, night),  prm1 = the ink of rain,
// snow, veils and fog,  prm2 = the sun's warm color,  prm3 = the accent (the glow of lightning).
// state: 0 clear, 1 cloudy, 2 rain, 3 pour, 4 snow, 5 sleet, 6 fog, 7 storm, 8 wind.
//
// Nothing flashes: every change of brightness takes a second or more, and a drop or a flake moves, it does
// not blink. Every period divides the hour (time begins again at 3600 s), so the turn of the hour shows
// nothing either.

const float TAU = 6.28318530718;

float c01(float x) { return clamp(x, 0.0, 1.0); }

float hash(float n) { return fract(sin(n * 12.9898 + 4.1414) * 43758.5453); }

// A layer of falling streaks: n columns over the picture's middle, one streak in each, which falls once
// in 1/speed seconds, from the cloud's foot to the picture's.
float streaks(vec2 u, float seed, float n, float speed, float len, float width) {
  float x = (u.x - 0.12) / 0.76 * n;
  float col = floor(x);
  if (col < 0.0 || col >= n) return 0.0;
  float h = hash(col * 3.0 + seed);
  float cx = col + 0.25 + 0.5 * hash(col * 7.0 + seed + 1.0);
  float dx = abs(x - cx) * 0.76 * size.x / n;
  float head = 0.50 + fract(time * speed + h) * (0.58 + len);
  float k = (head - u.y) / len;
  float tail = c01(1.0 - k) * c01(k * 10.0 + 1.0);
  float zone = c01((u.y - 0.52) * 14.0) * c01((1.0 - u.y) * 16.0);
  return c01(1.4 - dx / width) * tail * zone;
}

// A layer of snowflakes: two in each of n columns, falling once in `period` seconds and swaying.
float flakes(vec2 u, float seed, float n, float period, float r) {
  float x = (u.x - 0.12) / 0.76 * n;
  float col = floor(x);
  if (col < 0.0 || col >= n) return 0.0;
  float a = 0.0;
  for (int k = 0; k < 2; k++) {
    float h = hash(col * 5.0 + float(k) * 11.0 + seed);
    float cy = 0.50 + fract(time / period + h) * 0.56;
    float cx = col + 0.5 + sin(time * TAU / 6.0 + h * TAU) * 0.28;
    vec2 d = vec2((x - cx) * 0.76 * size.x / n, (u.y - cy) * size.y);
    float f = c01(1.0 - length(d) / r);
    a += f * f * c01((cy - 0.5) * 12.0) * c01((1.02 - cy) * 12.0);
  }
  return a;
}

// Twelve rays round the middle, turning one step in twenty seconds; every other one a little longer.
float rays(vec2 p) {
  vec2 d = (p - 0.5 * size) / min(size.x, size.y);
  float r = length(d);
  float k = atan(d.y, d.x) / TAU * 12.0 + time / 20.0;
  float w = abs(fract(k) - 0.5);
  float par = mod(floor(k), 2.0);
  float ray = 1.0 - smoothstep(0.05, 0.22, w);
  float reach = 0.38 + 0.05 * par;
  return ray * smoothstep(0.31, 0.35, r) * (1.0 - smoothstep(reach - 0.03, reach, r));
}

// Soft bands that drift across the upper part of the picture: three slow waves laid over one another.
float veil(vec2 u, float speed) {
  float t = time * TAU / 60.0 * speed;
  float f = sin(u.x * 5.0 + u.y * 2.0 + t) + sin(u.x * 9.0 - u.y * 4.0 - 2.0 * t) + sin(u.y * 8.0 + u.x * 3.0 + 3.0 * t);
  float edge = smoothstep(0.0, 0.22, u.x) * (1.0 - smoothstep(0.78, 1.0, u.x));
  return smoothstep(0.2, 1.8, f) * edge * smoothstep(0.0, 0.25, u.y) * (1.0 - smoothstep(0.55, 0.95, u.y));
}

// Fog lying in the lower part, in bands that move up and down slowly.
float fog(vec2 u) {
  float t = time * TAU / 30.0;
  float f = 0.5 + 0.5 * sin(u.y * 16.0 + 1.5 * sin(u.x * 5.0 + t) + 2.0 * t);
  float edge = smoothstep(0.0, 0.22, u.x) * (1.0 - smoothstep(0.78, 1.0, u.x));
  return f * edge * smoothstep(0.5, 0.64, u.y) * (1.0 - smoothstep(0.76, 0.98, u.y));
}

// A glow high in the picture, once in thirty seconds: it rises for a second, falls for two, and a weaker
// one follows it. Far lightning, no flash.
float glow(vec2 u, float seed) {
  float w = mod(time + seed, 30.0);
  float e = smoothstep(0.0, 1.0, w) * (1.0 - smoothstep(1.0, 3.0, w));
  float e2 = 0.5 * smoothstep(4.0, 5.0, w) * (1.0 - smoothstep(5.0, 7.0, w));
  vec2 d = (u - vec2(0.45, 0.30)) * vec2(1.0, 1.5);
  return (e + e2) * c01(1.0 - length(d) / 0.6);
}

vec4 shade(vec2 p) {
  vec2 u = p / size;
  float s = prm0.x;
  float seed = prm0.y;
  float sc = max(min(size.x, size.y) / 120.0, 0.6);
  float a = 0.0;
  float fl = 0.0;
  vec3 col = prm1.rgb;
  if (s < 0.5) {
    a = 0.7 * rays(p);
    col = prm2.rgb;
  } else if (s < 1.5) {
    a = 0.26 * veil(u, 1.0);
  } else if (s < 2.5) {
    a = 0.8 * max(streaks(u, seed, 7.0, 1.0 / 1.2, 0.22, 1.1 * sc), streaks(u, seed + 40.0, 5.0, 1.0 / 1.5, 0.18, 0.9 * sc));
  } else if (s < 3.5) {
    a = 0.85 * max(streaks(u, seed, 10.0, 1.0 / 0.8, 0.28, 1.2 * sc), streaks(u, seed + 40.0, 8.0, 1.0 / 1.0, 0.24, 1.0 * sc));
  } else if (s < 4.5) {
    a = 0.9 * min(flakes(u, seed, 8.0, 5.0, 2.2 * sc) + flakes(u, seed + 30.0, 6.0, 4.0, 1.7 * sc), 1.0);
  } else if (s < 5.5) {
    a = 0.8 * max(streaks(u, seed, 6.0, 1.0 / 1.5, 0.2, 1.0 * sc), min(flakes(u, seed + 30.0, 6.0, 5.0, 2.0 * sc), 1.0));
  } else if (s < 6.5) {
    a = 0.3 * fog(u);
  } else if (s < 7.5) {
    a = 0.85 * max(streaks(u, seed, 10.0, 1.0 / 0.8, 0.28, 1.2 * sc), streaks(u, seed + 40.0, 8.0, 1.0 / 1.0, 0.24, 1.0 * sc));
    fl = 0.18 * glow(u, seed);
  } else {
    a = 0.26 * veil(u, 3.0);
  }
  a = a * prm0.z * (1.0 - 0.3 * prm0.w);
  return vec4(col * a + prm3.rgb * fl, a + fl);
}
