package addonapi

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ringShade is a ring in the manner of the Jarvis look, written as a shade(): its circle, its turning
// dashes, and ticks that rise with the voice's bands. It keeps every rule.
const ringShade = `// A ring that turns while it listens.
const float TAU = 6.28318530718;
const int TICKS = 16;

float c01(float x) { return clamp(x, 0.0, 1.0); }

vec4 shade(vec2 p) {
  vec2 d = p - 0.5 * size;
  float R = 0.5 * min(size.x, size.y) / 1.24;
  float rr = length(d) / R;
  if (rr > 1.24) return vec4(0.0);
  float px = 1.0 / R;
  float a = fract(atan(d.y, d.x) / TAU + 0.25);
  float turn = time * prm0.x;
  float line = c01(0.5 - (abs(rr - 0.84) - 0.02) / px);
  float dashes = c01(0.5 + (0.35 - abs(fract((a - turn) * 10.0) - 0.5)) * TAU * rr / px);
  float ticks = 0.0;
  for (int i = 0; i < TICKS; i++) {
    float u = (float(i) + 0.5) / float(TICKS);
    float top = 0.885 + 0.085 * bands[i];
    float cov = c01(0.5 - (0.885 - rr) / px) * c01(0.5 - (rr - top) / px);
    ticks += cov * c01(1.0 - abs(a - u) * float(TICKS));
  }
  float lit = (0.6 * line + 0.4 * line * dashes + 0.7 * ticks) * prm0.y;
  vec4 tint = texture2D(t0, vec2(a, 0.5));
  return vec4(tint.rgb * lit, lit * (0.5 + 0.5 * level));
}
`

// shaderAt puts want on line n of a small valid shader: n-1 lines of the preamble come first.
func shaderAt(n int, line string) string {
	return strings.Repeat("// pad\n", n-1) + line + "\nvec4 shade(vec2 p) { return vec4(0.0); }\n"
}

const tiny = "vec4 shade(vec2 p) { return vec4(0.0); }\n"

func wantIssue(t *testing.T, src string, want ...string) {
	t.Helper()
	_, err := ValidTurnShader(src)
	if err == nil {
		t.Errorf("taken, but it should be refused for %q:\n%s", want, src)
		return
	}
	if CodeOf(err) != CodeBadRequest {
		t.Errorf("refused with %v, want a bad_request", err)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the refusal %q does not say %q:\n%s", err.Error(), w, src)
		}
	}
}

func wantOK(t *testing.T, src string) Cost {
	t.Helper()
	c, err := ValidTurnShader(src)
	if err != nil {
		t.Errorf("refused: %v\n%s", err, src)
	}
	return c
}

// The ring of the Jarvis kind is taken, with a cost that is in range and reads one picture.
func TestRingShadeIsTaken(t *testing.T) {
	c := wantOK(t, ringShade)
	if c.Total <= 0 || c.Total > MaxShaderCost {
		t.Errorf("the ring's cost %d, want 1 to %d", c.Total, MaxShaderCost)
	}
	if c.Samplers != 1 || c.Functions != 2 || c.Loops != 16 {
		t.Errorf("the ring reads %d pictures, defines %d functions, loops weigh %d", c.Samplers, c.Functions, c.Loops)
	}
	if len(ringShade) > MaxShaderSource {
		t.Errorf("the ring is %d bytes", len(ringShade))
	}
}

// The program the docs show is one the rules take, and what the docs say of it is so.
func TestDocExampleShader(t *testing.T) {
	const doc = "const int N = 8;\nvec4 shade(vec2 p) {\n  vec2 q = (p - 0.5 * size) / (0.5 * size.x);\n  float a = atan(q.y, q.x) + time * prm0.x;\n  float r = length(q);\n  float w = 0.04 + 0.06 * level;\n  float ring = smoothstep(w, 0.0, abs(r - 0.7));\n  vec4 t = texture2D(t0, vec2(a / 6.2832 + 0.5, 0.5));\n  return vec4(t.rgb * ring, ring) * prm0.y;\n}\n"
	if _, err := ValidTurnShaderPut(TurnShader{Name: "ring", Source: doc, Textures: []string{"ring_a"}}); err != nil {
		t.Error(err)
	}
	if _, err := ValidTurnShaderPut(TurnShader{Name: "ring", Source: doc}); err == nil {
		t.Error("the doc's program reads t0 and names no picture")
	}
}

// Each rule of the tokenizer has a source that breaks it and one that keeps to it.
func TestShaderRules(t *testing.T) {
	loop := func(header string) string {
		return "const int N = 8;\nvec4 shade(vec2 p) {\n  float s = 0.0;\n  " + header + " { s += 1.0; }\n  return vec4(s);\n}\n"
	}
	nest := func(levels int) string {
		return "vec4 shade(vec2 p) {\n  float s = 0.0;\n" + strings.Repeat("{ ", levels) + "s += 1.0;" + strings.Repeat(" }", levels) + "\n  return vec4(s);\n}\n"
	}
	cases := []struct {
		name string
		src  string
		want []string // substrings of the refusal; none: taken
	}{
		// The preprocessor.
		{"define", "#define N 8\n" + tiny, []string{`line 1: "#" is not allowed`}},
		{"extension", tiny + "#extension GL_OES_standard_derivatives : enable\n", []string{`line 2: "#" is not allowed`}},
		{"hash in a comment", "// see #12\n/* #pragma once */\n" + tiny, nil},

		// Declarations of its own.
		{"uniform", "uniform float k;\n" + tiny, []string{`"uniform" is not allowed`}},
		{"attribute", "attribute vec2 a;\n" + tiny, []string{`"attribute" is not allowed`}},
		{"varying", "varying vec2 v;\n" + tiny, []string{`"varying" is not allowed`}},
		{"precision", "precision highp float;\n" + tiny, []string{`"precision" is not allowed`}},
		{"gl_ name", "vec4 shade(vec2 p) { return gl_FragColor; }\n", []string{`"gl_FragColor" is not allowed`}},
		{"gl_FragCoord", "vec4 shade(vec2 p) { return vec4(gl_FragCoord.xy, 0.0, 1.0); }\n", []string{`"gl_FragCoord" is not allowed`}},
		{"a name that only starts with gl", "vec4 shade(vec2 p) { float gloss = 1.0; return vec4(gloss); }\n", nil},
		{"the page", "vec4 shade(vec2 p) { return vec4(page(p), 1.0); }\n", []string{`"page" is not allowed`}},
		{"the canvas", "vec4 shade(vec2 p) { return texture2D(canvas, p / csize); }\n", []string{`"canvas" is not allowed`, `"csize" is not allowed`, "texture2D reads one of t0 to t3"}},
		{"out parameter", "void f(out float x) { x = 1.0; }\n" + tiny, []string{`"out" is not allowed`}},
		{"inout parameter", "void f(inout float x) { x = 1.0; }\n" + tiny, []string{`"inout" is not allowed`}},
		{"dock declared", "vec4 shade(vec2 p) { float dock = 1.0; return vec4(dock); }\n", []string{`"dock" is a number the device gives`}},
		{"fade a parameter", "float f(float fade) { return 1.0; }\nvec4 shade(vec2 p) { return vec4(f(0.0)); }\n", []string{`"fade" is a number the device gives`}},
		{"fade set", "vec4 shade(vec2 p) { fade *= 2.0; return vec4(0.0); }\n", []string{`"fade" is a number the device gives`}},
		{"dock counted", "vec4 shade(vec2 p) { return vec4(dock++); }\n", []string{`"dock" is a number the device gives`}},
		{"a name like fade", "vec4 shade(vec2 p) { float faded = 1.0; return vec4(faded); }\n", nil},

		// Loops.
		{"while", "vec4 shade(vec2 p) {\n  while (true) { }\n  return vec4(0.0);\n}\n", []string{`line 2: "while" is not allowed`}},
		{"do", "vec4 shade(vec2 p) {\n  do { } while (false);\n  return vec4(0.0);\n}\n", []string{`"do" is not allowed`, `"while" is not allowed`}},
		{"for with a literal bound", loop("for (int i = 0; i < 8; i++)"), nil},
		{"for with a const bound", loop("for (int i = 0; i < N; i++)"), nil},
		{"for with <=", loop("for (int i = 1; i <= 8; i++)"), nil},
		{"for with a step", loop("for (int i = 0; i < 8; i += 2)"), nil},
		{"for at the limit", loop("for (int i = 0; i < 32; i++)"), nil},
		{"for past the limit", loop("for (int i = 0; i < 33; i++)"), []string{"runs 33 times"}},
		{"for <= past the limit", loop("for (int i = 0; i <= 32; i++)"), []string{"runs 33 times"}},
		{"for with a step reaching the limit", loop("for (int i = 0; i < 64; i += 2)"), nil},
		{"for with an unknown bound", loop("for (int i = 0; i < n; i++)"), []string{"a for loop is for (int i = 0; i < 8; i++)"}},
		{"for with a float bound", loop("for (int i = 0; i < 8.0; i++)"), []string{"a for loop is for"}},
		{"for counting down", loop("for (int i = 8; i > 0; i--)"), []string{"a for loop is for"}},
		{"for with ++i", loop("for (int i = 0; i < 8; ++i)"), []string{"a for loop is for"}},
		{"for with a start that is not a number", loop("for (int i = N; i < 8; i++)"), []string{"a for loop is for"}},
		{"for over two variables", loop("for (int i = 0; j < 8; i++)"), []string{"a for loop is for"}},
		{"for with no parts", loop("for (;;)"), []string{"a for loop is for"}},
		{"for with a step of nothing", loop("for (int i = 0; i < 8; i += 0)"), []string{"a for loop is for"}},
		{"for with no braces", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 4; i++) s += 1.0;\n  return vec4(s);\n}\n", []string{"line 3:", "body in braces"}},
		{"for with a float variable", loop("for (float i = 0.0; i < 8.0; i++)"), []string{"a for loop is for"}},
		{"for changing its variable", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) {\n    i = 0;\n  }\n  return vec4(s);\n}\n", []string{`line 4: the loop variable "i" is changed`}},
		{"for counting its variable up", "vec4 shade(vec2 p) {\n  for (int i = 0; i < 8; i++) {\n    i++;\n  }\n  return vec4(0.0);\n}\n", []string{`the loop variable "i" is changed`}},
		{"for adding to its variable", "vec4 shade(vec2 p) {\n  for (int i = 0; i < 8; i++) {\n    i += 2;\n  }\n  return vec4(0.0);\n}\n", []string{`the loop variable "i" is changed`}},
		{"for reading its variable", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) {\n    s += float(i) + float(i == 3);\n  }\n  return vec4(s);\n}\n", nil},
		{"two loops with one name", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) { s += 1.0; }\n  for (int i = 0; i < 8; i++) { s += 1.0; }\n  return vec4(s);\n}\n", nil},
		{"a const that is not a whole number", "const float N = 8.0;\nvec4 shade(vec2 p) {\n  for (int i = 0; i < N; i++) { }\n  return vec4(0.0);\n}\n", []string{"a for loop is for"}},
		{"nested loops of 8 and 8", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) { for (int j = 0; j < 8; j++) { s += 1.0; } }\n  return vec4(s);\n}\n", nil},
		{"nested loops of 8, 8 and 8", "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) { for (int j = 0; j < 8; j++) { for (int k = 0; k < 8; k++) { s += 1.0; } } }\n  return vec4(s);\n}\n", []string{"the loops weigh 584"}},
		{"eight loops of 32 in a row", "vec4 shade(vec2 p) {\n  float s = 0.0;\n" + strings.Repeat("  for (int i = 0; i < 32; i++) { s += 1.0; }\n", 8) + "  return vec4(s);\n}\n", nil},
		{"nine loops of 32 in a row", "vec4 shade(vec2 p) {\n  float s = 0.0;\n" + strings.Repeat("  for (int i = 0; i < 32; i++) { s += 1.0; }\n", 9) + "  return vec4(s);\n}\n", []string{"the loops weigh 288"}},
		{"a loop in a function the loop calls", "float f(float x) { float s = 0.0; for (int j = 0; j < 8; j++) { s += x; } return s; }\nvec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 8; i++) { s += f(1.0); }\n  return vec4(s);\n}\n", nil},

		// Pictures.
		{"texture2D of t0", "vec4 shade(vec2 p) { return texture2D(t0, p / size); }\n", nil},
		{"texture2D of t3", "vec4 shade(vec2 p) { return texture2D(t3, p / size); }\n", nil},
		{"texture2D of t4", "vec4 shade(vec2 p) { return texture2D(t4, p / size); }\n", []string{"texture2D reads one of t0 to t3 only"}},
		{"texture2D of another name", "vec4 shade(vec2 p) { return texture2D(map, p / size); }\n", []string{"texture2D reads one of t0 to t3 only"}},
		{"texture2D of a computed sampler", "vec4 shade(vec2 p) { return texture2D(t0 + 1, p / size); }\n", []string{"texture2D reads one of t0 to t3 only"}},
		{"texture2DLod", "vec4 shade(vec2 p) { return texture2DLod(t0, p, 0.0); }\n", []string{`"texture2DLod" is not allowed`}},
		{"texture2DProj", "vec4 shade(vec2 p) { return texture2DProj(t0, vec3(p, 1.0)); }\n", []string{`"texture2DProj" is not allowed`}},
		{"textureCube", "vec4 shade(vec2 p) { return textureCube(t0, vec3(p, 1.0)); }\n", []string{`"textureCube" is not allowed`}},
		{"texture", "vec4 shade(vec2 p) { return texture(t0, p); }\n", []string{`"texture" is not allowed`}},
		{"a name like texture", "vec4 shade(vec2 p) { float textureful = 1.0; return vec4(textureful); }\n", nil},
		{"dFdx", "vec4 shade(vec2 p) { return vec4(dFdx(p.x)); }\n", []string{`"dFdx" is not allowed`}},
		{"dFdy", "vec4 shade(vec2 p) { return vec4(dFdy(p.x)); }\n", []string{`"dFdy" is not allowed`}},
		{"fwidth", "vec4 shade(vec2 p) { return vec4(fwidth(p.x)); }\n", []string{`"fwidth" is not allowed`}},

		// The one function.
		{"no shade", "float f(float x) { return x; }\n", []string{"no function vec4 shade(vec2 p) is defined"}},
		{"nothing but a constant", "const int N = 8;\n", []string{"no function vec4 shade"}},
		{"shade twice", tiny + tiny, []string{"line 2: shade is defined twice"}},
		{"shade declared only", "vec4 shade(vec2 p);\n", []string{"shade is only declared"}},
		{"shade declared and defined", "vec4 shade(vec2 p);\n" + tiny, nil},
		{"shade of another kind", "vec4 shade(vec3 p) { return vec4(0.0); }\n", []string{"shade is vec4 shade(vec2 p)"}},
		{"shade returning a float", "float shade(vec2 p) { return 0.0; }\n", []string{"shade is vec4 shade(vec2 p)"}},
		{"shade with no pixel", "vec4 shade() { return vec4(0.0); }\n", []string{"shade is vec4 shade(vec2 p)"}},
		{"shade with two parameters", "vec4 shade(vec2 p, float t) { return vec4(0.0); }\n", []string{"shade is vec4 shade(vec2 p)"}},
		{"shade with another name for the pixel", "vec4 shade(vec2 pixel) { return vec4(pixel, 0.0, 1.0); }\n", nil},
		{"shade overloaded", tiny + "vec4 shade(float x) { return vec4(x); }\n", []string{"shade is defined twice"}},
		{"a main", tiny + "void main() { }\n", []string{`"main" is not allowed`}},
		{"recursion", "float f(float x) { return f(x - 1.0); }\nvec4 shade(vec2 p) { return vec4(f(1.0)); }\n", []string{"f calls itself"}},
		{"calls through two functions", "float g(float x);\nfloat f(float x) { return g(x); }\nfloat g(float x) { return f(x); }\nvec4 shade(vec2 p) { return vec4(f(1.0)); }\n", []string{"calls itself"}},
		{"sixteen functions", manyFuncs(15), nil},
		{"seventeen functions", manyFuncs(16), []string{"more than 16 functions"}},

		// Sizes.
		{"a name of 32 characters", "vec4 shade(vec2 p) { float " + strings.Repeat("a", 32) + " = 1.0; return vec4(0.0); }\n", nil},
		{"a name of 33 characters", "vec4 shade(vec2 p) { float " + strings.Repeat("a", 33) + " = 1.0; return vec4(0.0); }\n", []string{"is longer than 32 characters"}},
		{"parentheses 16 deep", "vec4 shade(vec2 p) { return vec4" + strings.Repeat("(", 16) + "0.0" + strings.Repeat(")", 16) + "; }\n", nil},
		{"parentheses 17 deep", "vec4 shade(vec2 p) { return vec4" + strings.Repeat("(", 17) + "0.0" + strings.Repeat(")", 17) + "; }\n", []string{"nested more than 16 deep"}},
		{"brackets count with parentheses", "vec4 shade(vec2 p) { float a[2]; return vec4" + strings.Repeat("(", 8) + "a" + strings.Repeat("[", 8) + "0" + strings.Repeat("]", 8) + strings.Repeat(")", 8) + "; }\n", nil},
		{"blocks 8 deep", nest(7), nil},
		{"blocks 9 deep", nest(8), []string{"nested more than 8 deep"}},
		{"3000 tokens", "vec4 shade(vec2 p) { float s = 0.0;" + strings.Repeat(" s;", 1490) + "; return vec4(s); }\n", nil},
		{"3001 tokens", "vec4 shade(vec2 p) { float s = 0.0;" + strings.Repeat(" s;", 1491) + " return vec4(s); }\n", []string{"more than 3000 tokens"}},

		// Bytes and comments.
		{"a backslash", "vec4 shade(vec2 p) { return vec4(0.0); } \\\n", []string{"a backslash is not allowed"}},
		{"a backslash in a comment", "// go on \\\n" + tiny, []string{"line 1: a backslash is not allowed"}},
		{"a NUL", "vec4 shade(vec2 p) { return vec4(0.0); }\x00\n", []string{"a NUL byte is not allowed"}},
		{"a byte past 0x7F", "// caf\xc3\xa9\n" + tiny, []string{"the byte 0xc3 is not allowed"}},
		{"a control character", "vec4 shade(vec2 p) {\x01 return vec4(0.0); }\n", []string{"the control character 0x01 is not allowed"}},
		{"a form feed", "\f" + tiny, []string{"the control character 0x0c is not allowed"}},
		{"a lone carriage return", "// a\r" + tiny, []string{"a carriage return that is not before a line feed"}},
		{"a delete", "\x7f" + tiny, []string{"the control character 0x7f is not allowed"}},
		{"tabs and CRLF", strings.ReplaceAll("vec4\tshade(vec2 p)\n{\n\treturn vec4(0.0);\n}\n", "\n", "\r\n"), nil},
		{"a comment never closed", tiny + "/* oops\n", []string{"line 2: a comment is never closed"}},
		{"/*/ does not close itself", tiny + "/*/\n", []string{"a comment is never closed"}},
		{"a block comment hides a while", "/* while (true) { } */\n" + tiny, nil},
		{"a line comment hides a block comment", "// /*\n" + tiny + "// */\n", nil},
		{"a block comment hides a line comment", "/* // */ " + tiny, nil},
		{"a line is counted past a block comment", "/* one\ntwo\nthree */ while (x) { }\n" + tiny, []string{`line 3: "while" is not allowed`}},
		{"nothing but a comment", "// nothing\n", []string{"the source is empty"}},
		{"nothing at all", "", []string{"the source is empty"}},

		// Tokens.
		{"1.0f", "vec4 shade(vec2 p) { return vec4(1.0f); }\n", []string{`"1.0f" is not a number`}},
		{"1x", "vec4 shade(vec2 p) { return vec4(1x); }\n", []string{`"1x" is not a number`}},
		{"an octal with an 8", "vec4 shade(vec2 p) { return vec4(float(08)); }\n", []string{`"08" is not a number`}},
		{"0x with nothing", "vec4 shade(vec2 p) { return vec4(float(0x)); }\n", []string{`"0x" is not a number`}},
		{"numbers", "vec4 shade(vec2 p) { return vec4(.5, 1., 1e3, 1.5e-2 + 0x1F + float(010 + 0)); }\n", nil},
		{"a dollar", "vec4 shade(vec2 p) { return vec4($); }\n", []string{`"$" is not part of the language`}},
		{"a quote", "vec4 shade(vec2 p) { return vec4(\"x\"); }\n", []string{`"\"" is not part of the language`}},
		{"an at sign", "vec4 shade(vec2 p) { return vec4(@); }\n", []string{`"@" is not part of the language`}},
		{"an unclosed bracket", "vec4 shade(vec2 p) {\n  return vec4(0.0;\n}\n", []string{`does not close the "(" of line 2`}},
		{"an unclosed block", "vec4 shade(vec2 p) {\n  return vec4(0.0);\n", []string{`"{" is never closed`}},
		{"a stray bracket", tiny + "}\n", []string{`"}" closes nothing`}},
		{"operators", "vec4 shade(vec2 p) {\n  float a = 1.0; a += 2.0; a -= 1.0; a *= 2.0; a /= 2.0;\n  bool b = a >= 1.0 && a <= 2.0 || a != 3.0 ^^ a == 4.0;\n  return vec4(b ? a : -a, !b ? 1.0 : 0.0, 0.0, 1.0);\n}\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.want == nil {
				wantOK(t, c.src)
				return
			}
			wantIssue(t, c.src, c.want...)
		})
	}
}

// manyFuncs is a source with n small functions beside shade.
func manyFuncs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "float f%d(float x) { return x; }\n", i)
	}
	return b.String() + tiny
}

// A source past 8 KiB is too_large; one of exactly 8 KiB is read.
func TestShaderSourceSize(t *testing.T) {
	pad := func(n int) string {
		src := tiny + "// "
		return src + strings.Repeat("x", n-len(src)-1) + "\n"
	}
	if len(pad(MaxShaderSource)) != MaxShaderSource {
		t.Fatalf("the test's own source is %d bytes", len(pad(MaxShaderSource)))
	}
	wantOK(t, pad(MaxShaderSource))
	_, err := ValidTurnShader(pad(MaxShaderSource + 1))
	if CodeOf(err) != CodeTooLarge {
		t.Errorf("a source of %d bytes: %v", MaxShaderSource+1, err)
	}
	// Not read at all: no bytes of it are scanned.
	_, err = ValidTurnShader(strings.Repeat("(", 1<<20))
	if CodeOf(err) != CodeTooLarge {
		t.Errorf("a source of a million brackets: %v", err)
	}
}

// Lines are named as the author counts them, every reason is given, and a refusal that has more than it
// shows says how many it left out.
func TestShaderIssuesAreByLine(t *testing.T) {
	src := "vec4 shade(vec2 p) {\n  while (true) { }\n  float k = 1.0f;\n  do { } while (true);\n  return vec4(0.0);\n}\n"
	_, err := ValidTurnShader(src)
	if err == nil {
		t.Fatal("taken")
	}
	// A reason of the tokenizer stops the checks of the rules: the line of each of the first kind.
	if got := err.Error(); !strings.Contains(got, `line 3: "1.0f" is not a number`) {
		t.Errorf("%s", got)
	}
	_, err = ValidTurnShader(strings.Replace(src, "1.0f", "1.0", 1))
	want := `bad_request: the shader is refused: line 2: "while" is not allowed; line 4: "do" is not allowed; line 4: "while" is not allowed`
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
	// The example of the design.
	_, err = ValidTurnShader(shaderAt(7, `void f() { while (true) {} }`))
	if err == nil || !strings.Contains(err.Error(), `line 7: "while" is not allowed`) {
		t.Errorf("line 7: %v", err)
	}
	// More than it names.
	_, err = ValidTurnShader(strings.Repeat("uniform float k;\n", 20) + tiny)
	if err == nil || !strings.Contains(err.Error(), "and 8 more") {
		t.Errorf("twenty reasons: %v", err)
	}
}

// The cost is counted as the design says: operators and calls 1, the dear built-ins 4, texture2D 8, a
// function's call what its body costs, all times the runs of the loops round it.
func TestShaderCost(t *testing.T) {
	for _, c := range []struct {
		name string
		src  string
		want int
	}{
		{"a constructor", "vec4 shade(vec2 p) { return vec4(0.0); }", 1},
		{"a dear call", "vec4 shade(vec2 p) { return vec4(sin(p.x)); }", 1 + 4},
		{"a picture", "vec4 shade(vec2 p) { return texture2D(t0, p); }", 8},
		{"operators", "vec4 shade(vec2 p) { float a = p.x * 2.0 + 1.0; return vec4(a); }", 3 + 1},
		{"a function", "float f(float x) { return x * 2.0; }\nvec4 shade(vec2 p) { return vec4(f(p.x)); }", 1 + 1},
		{"a function called twice", "float f(float x) { return x * 2.0; }\nvec4 shade(vec2 p) { return vec4(f(p.x) + f(p.y)); }", 1 + 1 + 1 + 1},
		{"a loop", "vec4 shade(vec2 p) {\n float s = 0.0;\n for (int i = 0; i < 4; i++) { s += sin(float(i)); }\n return vec4(s);\n}", 1 + 3 + 4*(1+4+1) + 1},
		{"a loop that calls a function", "float f(float x) { return x * 2.0; }\nvec4 shade(vec2 p) {\n float s = 0.0;\n for (int i = 0; i < 4; i++) { s += f(1.0); }\n return vec4(s);\n}", 1 + 3 + 4*(1+1) + 1},
		{"a function with a loop", "float f(float x) { float s = 0.0; for (int i = 0; i < 4; i++) { s += x; } return s; }\nvec4 shade(vec2 p) { return vec4(f(p.x)); }", (1 + 3 + 4) + 1},
		{"if is not a call", "vec4 shade(vec2 p) { if (p.x > 1.0) { return vec4(1.0); } return vec4(0.0); }", 1 + 1 + 1},
		{"a dear overload counts as its dearest", "float f(float x) { return x; }\nfloat f(vec2 x) { return sin(x.x); }\nvec4 shade(vec2 p) { return vec4(f(p.x)); }", 1 + 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := wantOK(t, c.src).Total; got != c.want {
				t.Errorf("cost %d, want %d", got, c.want)
			}
		})
	}

	// Past the budget: loops of 32 and 8 of the dear calls, weighed at 4 each.
	dear := "vec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < 32; i++) {\n" + strings.Repeat("    s += sin(s) + cos(s) + tan(s) + pow(s, s);\n", 5) + "  }\n  return vec4(s);\n}\n"
	wantIssue(t, dear, "the estimated cost is", "at most 2000 is allowed")
	// The dear function's cost is counted at each call, not once.
	chain := "float a(float x) { return " + strings.Repeat("sin(", 10) + "x" + strings.Repeat(")", 10) + "; }\n"
	for i, from := range []string{"a", "b", "c"} {
		next := string(rune('b' + i))
		chain += "float " + next + "(float x) { return " + strings.Repeat(from+"(x) + ", 9) + from + "(x); }\n"
	}
	wantIssue(t, chain+"vec4 shade(vec2 p) { return vec4(d(p.x)); }\n", "the estimated cost is")
	// Piles of calls do not overflow it.
	huge := "float f0(float x) { return x; }\n"
	for i := 1; i <= 14; i++ {
		huge += fmt.Sprintf("float f%d(float x) { return %sx; }\n", i, strings.Repeat(fmt.Sprintf("f%d(x) + ", i-1), 8))
	}
	wantIssue(t, huge+"vec4 shade(vec2 p) { return vec4(f14(p.x)); }\n", "the estimated cost is 1099511627776")
}

// A source that reads t2 names three pictures at least; the names are names of frames, at most four.
func TestValidTurnShaderPut(t *testing.T) {
	read := func(n int) string {
		return fmt.Sprintf("vec4 shade(vec2 p) { return texture2D(t%d, p / size); }\n", n)
	}
	ok := func(name, src string, textures ...string) {
		t.Helper()
		if _, err := ValidTurnShaderPut(TurnShader{Name: name, Source: src, Textures: textures}); err != nil {
			t.Errorf("%s %v: %v", name, textures, err)
		}
	}
	refused := func(code, name, src string, textures ...string) {
		t.Helper()
		_, err := ValidTurnShaderPut(TurnShader{Name: name, Source: src, Textures: textures})
		if err == nil || CodeOf(err) != code {
			t.Errorf("%s %v: %v, want %s", name, textures, err, code)
		}
	}
	ok("ring", tiny)
	ok("ring", read(0), "a")
	ok("ring", read(2), "a", "b", "c")
	ok("ring", read(1), "a", "b", "c", "d")
	ok("ring", tiny, "a", "b") // more than it reads is not an error
	refused(CodeBadRequest, "ring", read(0))
	refused(CodeBadRequest, "ring", read(2), "a", "b")
	refused(CodeBadRequest, "Ring", tiny)
	refused(CodeBadRequest, "", tiny)
	refused(CodeBadRequest, "1ring", tiny)
	refused(CodeBadRequest, "ring", tiny, "A")
	refused(CodeBadRequest, "ring", tiny, "a", "a")
	refused(CodeTooLarge, "ring", tiny, "a", "b", "c", "d", "e")
	refused(CodeTooLarge, "ring", strings.Repeat("//\n", MaxShaderSource))
	refused(CodeBadRequest, "ring", "vec4 shade(vec2 p) { while (true) {} }")
}

// A phase names the shader the add-on put, and gives it up to eight numbers within range; the frames stay.
func TestTurnPackShaders(t *testing.T) {
	pack := func(s *TurnShaderRef) *TurnPack {
		return &TurnPack{Place: TurnAbove, Phases: map[string]TurnPhase{
			TurnListening: {Frames: []string{"a"}, FPS: 8, Shader: s},
		}}
	}
	hasFrame := func(n string) bool { return n == "a" }
	hasShader := func(n string) bool { return n == "ring" }
	ok := func(s *TurnShaderRef) {
		t.Helper()
		if err := ValidTurnPackShaders(pack(s), hasFrame, hasShader); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	refused := func(s *TurnShaderRef, want string) {
		t.Helper()
		err := ValidTurnPackShaders(pack(s), hasFrame, hasShader)
		if err == nil || CodeOf(err) != CodeBadRequest || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", s, err, want)
		}
	}
	ok(nil)
	ok(&TurnShaderRef{Name: "ring"})
	ok(&TurnShaderRef{Name: "ring", Params: []float64{0.15, 0.9}})
	ok(&TurnShaderRef{Name: "ring", Params: []float64{1, 2, 3, 4, 5, 6, 7, 8}})
	ok(&TurnShaderRef{Name: "ring", Params: make([]float64, MaxTurnShaderParams)})
	ok(&TurnShaderRef{Name: "ring", Params: []float64{-1000, 1000}})
	refused(&TurnShaderRef{Name: "glow"}, "which the add-on has not put (turn.shader)")
	refused(&TurnShaderRef{Name: "Ring"}, "not a shader's name")
	refused(&TurnShaderRef{Name: "ring", Params: make([]float64, MaxTurnShaderParams+1)}, "at most 16 params")
	refused(&TurnShaderRef{Name: "ring", Params: []float64{1000.5}}, "params from -1000 to 1000")
	refused(&TurnShaderRef{Name: "ring", Params: []float64{math.NaN()}}, "params from -1000 to 1000")
	refused(&TurnShaderRef{Name: "ring", Params: []float64{math.Inf(1)}}, "params from -1000 to 1000")
	// Without a list of what was put, any valid name goes, as with frames.
	if err := ValidTurnPack(pack(&TurnShaderRef{Name: "glow"}), nil); err != nil {
		t.Errorf("a name with nothing to check it against: %v", err)
	}
	// The frames stay needed: a phase with only a shader has nothing to fall back to.
	p := &TurnPack{Place: TurnAbove, Phases: map[string]TurnPhase{TurnListening: {Shader: &TurnShaderRef{Name: "ring"}}}}
	if err := ValidTurnPackShaders(p, hasFrame, hasShader); err == nil || !strings.Contains(err.Error(), "has no frames") {
		t.Errorf("a phase of a shader alone: %v", err)
	}
	if got := pack(&TurnShaderRef{Name: "ring"}).ShaderNames(); len(got) != 1 || got[0] != "ring" {
		t.Errorf("shader names %v", got)
	}
}

// The wire forms read strictly and round-trip, and a field of a later level is refused by this one.
func TestTurnShaderWire(t *testing.T) {
	in := TurnShader{Name: "ring", Source: ringShade, Textures: []string{"ring_a"}}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out TurnShader
	if err := Unmarshal(b, &out); err != nil || out.Name != in.Name || out.Source != in.Source || len(out.Textures) != 1 {
		t.Fatalf("round trip: %v %+v", err, out)
	}
	if err := Unmarshal([]byte(`{"name":"ring","source":"x","rect":[0,0,1,1]}`), &out); err == nil {
		t.Error("a field of a later level was taken")
	}
	var ph TurnPhase
	if err := Unmarshal([]byte(`{"frames":["a"],"fps":8,"shader":{"name":"ring","params":[0.15,0.9]}}`), &ph); err != nil ||
		ph.Shader == nil || ph.Shader.Name != "ring" || len(ph.Shader.Params) != 2 {
		t.Errorf("a phase with a shader: %v %+v", err, ph)
	}
	if err := Unmarshal([]byte(`{"frames":["a"],"fps":8,"shader":{"name":"ring","dock":1}}`), &ph); err == nil {
		t.Error("a dock field before there is one was taken")
	}
	b, _ = json.Marshal(TurnPhase{Frames: []string{"a"}, FPS: 1})
	if strings.Contains(string(b), "shader") {
		t.Errorf("a phase without a shader says %s", b)
	}
	// The answer is read by a client that leaves fields it does not know alone.
	var res TurnShaderResult
	if err := json.Unmarshal([]byte(`{"cost":143,"budget":2000,"draws":"frames","later":true}`), &res); err != nil || res.Cost != 143 || res.Draws != TurnDrawsFrames {
		t.Errorf("%v %+v", err, res)
	}
}

// Every name the device gives a shader is one the source may use.
func TestShaderUniformsAreUsable(t *testing.T) {
	for _, u := range TurnShaderUniforms {
		if u.Type == "sampler2D" {
			continue
		}
		wantOK(t, "vec4 shade(vec2 p) { return vec4("+u.Name+"); }\n")
	}
}

// dock and fade reach the helper as the two params they arrive in, and nothing else of a source changes.
func TestDeviceShader(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{tiny, tiny},
		{"// dock\nvec4 shade(vec2 p) { /* fade */ return vec4(dockx, fade_, 0.0, 0.0); }\n", ""},
		{"vec4 shade(vec2 p) { return vec4(mix(1.0, 0.5, dock))*fade; } // fade", "vec4 shade(vec2 p) { return vec4(mix(1.0, 0.5, prm3.z))*prm3.w; } // fade"},
		{"dock", "prm3.z"},
		{"a/*x*/dock/**/fade", "a/*x*/prm3.z/**/prm3.w"},
	} {
		if c.want == "" {
			c.want = c.src
		}
		if got := DeviceShader(c.src); got != c.want {
			t.Errorf("%q becomes %q, want %q", c.src, got, c.want)
		}
		if ShaderDocks(c.src) != (c.want != c.src) {
			t.Errorf("%q docks: %v", c.src, ShaderDocks(c.src))
		}
	}
	// What the checker takes it also takes as the helper is given it.
	src := "vec4 shade(vec2 p) { if (dock >= 0.5) return vec4(fade); return vec4(fade * (1.0 - dock)); }\n"
	wantOK(t, src)
	wantOK(t, DeviceShader(src))
	long := "vec4 shade(vec2 p) { return vec4(dock); }\n"
	long += "//" + strings.Repeat("x", MaxShaderSource-len(long)-2)
	if _, err := ValidTurnShader(long); CodeOf(err) != CodeTooLarge {
		t.Errorf("a source that is past the limit as the helper has it: %v", err)
	}
}

// Whatever a source is, checking it ends and gives a verdict of the two kinds there are.
func FuzzValidTurnShader(f *testing.F) {
	for _, s := range []string{
		ringShade, tiny, "", "{", ")", "/*", "//", "#", "for", "for (", "for (int i = 0; i < 8; i++) {",
		"vec4 shade(vec2 p) { for (int i = 0; i < 32; i++) { for (int j = 0; j < 32; j++) { } } return vec4(0.0); }",
		"float f(float x) { return f(x); } vec4 shade(vec2 p) { return vec4(f(1.0)); }",
		"1e 1.0f 0x .e5 08 1..2", "\\\n", "vec4 shade(vec2 p) { return texture2D(t0, p); }", "texture2D(", "const int N = ;",
	} {
		f.Add(s)
	}
	// The corpus the two checkers share is where the fuzzer begins: every way round the loops it knows.
	if files, err := filepath.Glob(shaderCorpusDir + "/*.glsl"); err == nil {
		for _, name := range files {
			if b, err := os.ReadFile(name); err == nil {
				f.Add(string(b))
			}
		}
	}
	f.Fuzz(func(t *testing.T, src string) {
		c, err := ValidTurnShader(src)
		if err != nil {
			if code := CodeOf(err); code != CodeBadRequest && code != CodeTooLarge {
				t.Fatalf("code %s: %v", code, err)
			}
			return
		}
		if len(src) > MaxShaderSource || c.Tokens > MaxShaderTokens || c.Total > MaxShaderCost || c.Loops > MaxShaderLoopWeight ||
			c.Functions > MaxShaderFuncs || c.Samplers > MaxShaderTextures || c.Total < 0 {
			t.Fatalf("taken, past a limit: %+v", c)
		}
		for i := 0; i < len(src); i++ {
			if b := src[i]; b == 0 || b == '\\' || b > 0x7f || b < 0x20 && b != '\n' && b != '\t' && b != '\r' {
				t.Fatalf("taken, with the byte 0x%02x", b)
			}
		}
		if again, err2 := ValidTurnShader(src); err2 != nil || again != c {
			t.Fatalf("a second check says %+v %v, the first %+v", again, err2, c)
		}
		if why := oracleLoops(src); why != "" {
			t.Fatalf("taken, with %s:\n%s", why, src)
		}
	})
}
