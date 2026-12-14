// glow: a slow rise and fall of light along the left edge of the place, for the calendar's next
// appointment. The page draws the appointment (and its edge) as a still and keeps drawing it; this lays
// only a soft light along the edge and a thin line on it, brighter and dimmer by turns, once in six seconds.
//
// prm0 = (0, start value, strength, night),  prm1 = the light's color,  prm2 = the line's color.
// Nothing flashes: the light takes three seconds to go up and three to come down, and never goes out.
// Six seconds divide the hour.

const float TAU = 6.28318530718;

float c01(float x) { return clamp(x, 0.0, 1.0); }

vec4 shade(vec2 p) {
  float k = 0.5 + 0.5 * sin(time * TAU / 6.0 + prm0.y * 0.001);
  float reach = max(0.18 * size.x, 8.0);
  float g = c01(1.0 - p.x / reach);
  g = g * g;
  float line = c01(1.0 - p.x / 3.0);
  float edge = c01(2.0 - abs(p.y - 0.5 * size.y) / (0.5 * size.y) * 2.0);
  float lit = 0.3 + 0.7 * k;
  float a = (0.5 * g + 0.4 * line * edge) * lit * prm0.z * (1.0 - 0.3 * prm0.w);
  vec3 col = mix(prm1.rgb, prm2.rgb, line);
  return vec4(col * a, a);
}
