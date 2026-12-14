package addonapi

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The corpus of tools/gpu/shader-corpus is the one set of sources that this checker and the C one of the
// GPU helper (addon_source_ok, run by tools/gpu/test_addon.c against the real helper) are both held to: every
// ok-*.glsl is taken by both and every bad-*.glsl refused by both. The sources are written to be valid
// GLSL ES 1.00 that the compiler takes, so that it is the checks that stand between a source and the chip.
const shaderCorpusDir = "../../../tools/gpu/shader-corpus"

// shaderCorpusWhy says what a refusal of each bad source names, so that one is not refused for a reason
// of the test's making (a typo) while the rule it is there for lets it through.
var shaderCorpusWhy = map[string]string{
	"bad-paren-assign":         `the loop variable "i" is changed or declared again`,
	"bad-paren2-assign":        `the loop variable "i" is changed or declared again`,
	"bad-paren-add":            `the loop variable "i" is changed or declared again`,
	"bad-paren-incr":           `the loop variable "i" is changed or declared again`,
	"bad-pre-incr":             `the loop variable "i" is changed or declared again`,
	"bad-shift-assign":         `the loop variable "i" is changed or declared again`,
	"bad-comma-assign":         `the loop variable "i" is changed or declared again`,
	"bad-loopvar-assign":       `the loop variable "i" is changed or declared again`,
	"bad-loopvar-incr":         `the loop variable "i" is changed or declared again`,
	"bad-loopvar-redeclared":   `the loop variable "i" is changed or declared again`,
	"bad-nested-same-name":     `the loop variable "i" is changed or declared again`,
	"bad-bound-shadowed-local": `the constant "N" bounds a loop`,
	"bad-bound-shadowed-param": `the constant "N" bounds a loop`,
	"bad-bound-local-const":    `the constant "N" bounds a loop`,
	"bad-bound-const-twice":    `the constant "N" bounds a loop`,
	"bad-bound-decl-list":      `the constant "N" bounds a loop`,
	"bad-bound-float-list":     `the constant "N" bounds a loop`,
	"bad-bound-struct-field":   `the constant "N" bounds a loop`,
	"bad-bound-function":       `the constant "N" bounds a loop`,
	"bad-bound-assigned":       `the constant "N" bounds a loop`,
	"bad-bound-too-big":        "this loop runs 100000 times",
	"bad-chain-loops":          "the estimated cost is",
	"bad-fan-out":              "the estimated cost is",
	"bad-cost-dear":            "the estimated cost is",
	"bad-builtin-overload":     "the estimated cost is",
	"bad-struct-return-cost":   "the estimated cost is",
	"bad-recursion":            "f calls itself",
	"bad-recursion-mutual":     "calls itself",
	"bad-inout-loopvar":        `"inout" is not allowed`,
	"bad-out-loopvar":          `"out" is not allowed`,
	"bad-while":                `"while" is not allowed`,
	"bad-variable-bound":       "a for loop is for",
	"bad-no-braces":            "body in braces",
	"bad-loop-33":              "this loop runs 33 times",
	"bad-weight-nine-loops":    "the loops weigh 288",
	"bad-weight-nested":        "the loops weigh 584",
	"bad-define":               `"#" is not allowed`,
	"bad-uniform":              `"uniform" is not allowed`,
}

func TestShaderCorpus(t *testing.T) {
	entries, err := os.ReadDir(shaderCorpusDir)
	if err != nil {
		t.Fatalf("the corpus: %v", err)
	}
	var oks, bads int
	for _, e := range entries {
		name := e.Name()
		base, isGLSL := strings.CutSuffix(name, ".glsl")
		okSrc, badSrc := strings.HasPrefix(base, "ok-"), strings.HasPrefix(base, "bad-")
		if !isGLSL || okSrc == badSrc {
			t.Errorf("%s is neither ok-*.glsl nor bad-*.glsl", name)
			continue
		}
		b, err := os.ReadFile(filepath.Join(shaderCorpusDir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		src := string(b)
		t.Run(base, func(t *testing.T) {
			_, err := ValidTurnShader(src)
			switch {
			case okSrc && err != nil:
				t.Errorf("refused: %v", err)
			case badSrc && err == nil:
				t.Error("taken")
			case badSrc:
				why, named := shaderCorpusWhy[base]
				if !named {
					t.Errorf("no reason is named for it in shaderCorpusWhy; refused with %v", err)
				} else if CodeOf(err) != CodeBadRequest || !strings.Contains(err.Error(), why) {
					t.Errorf("refused with %v, want a bad_request that says %q", err, why)
				}
			}
		})
		if okSrc {
			oks++
		} else {
			bads++
		}
	}
	if oks < 10 || bads < 30 {
		t.Errorf("the corpus has %d ok and %d bad sources, which is less than it did", oks, bads)
	}
	for name := range shaderCorpusWhy {
		if _, err := os.Stat(filepath.Join(shaderCorpusDir, name+".glsl")); err != nil {
			t.Errorf("shaderCorpusWhy names %s, which is not in the corpus", name)
		}
	}
}

// The fuzz test holds a taken source to a second opinion that is made the other way round: not a list of
// where a loop's names may stand but a list of the ways to write to or declare them, as regular expressions
// on the text with its comments cut out. It is not complete, and it does not have to be: whatever it finds
// in a source the checker took is a hole in the checker.
var (
	oracleFor    = regexp.MustCompile(`\bfor\s*\(\s*int\s+([A-Za-z_]\w*)\s*=\s*\d+\s*;\s*[A-Za-z_]\w*\s*<=?\s*([A-Za-z_]\w*)?`)
	oracleType   = `(?:int|float|bool|vec[234]|ivec[234]|bvec[234]|mat[234]|const)`
	oracleAssign = `(?:\+\+|--|=[^=]|[-+*/%&|^]=|<<=|>>=)`
)

// oracleStrip cuts the comments out of a source that has no byte the tokenizer refuses.
func oracleStrip(src string) string {
	var b strings.Builder
	for i := 0; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i += 2 + end + 1
		default:
			b.WriteByte(src[i])
		}
	}
	return b.String()
}

// oracleWrites says what it finds in the text that writes to or declares name: "" for nothing.
func oracleWrites(text, name string) string {
	n := regexp.QuoteMeta(name)
	// "f(i)++" is the call of a function and nothing to assign to, as is any other name before the
	// parentheses that is not one of the words that may stand before an expression in them.
	for _, m := range regexp.MustCompile(`\(\s*`+n+`\s*\)\s*`+oracleAssign).FindAllStringIndex(text, -1) {
		before := strings.TrimRight(text[:m[0]], " \t\r\n")
		word := regexp.MustCompile(`[A-Za-z_]\w*$`).FindString(before)
		if word == "" || word == "return" || word == "else" || word == "if" || word == "for" {
			return "an assignment through parentheses in " + strconv.Quote(text[m[0]:m[1]])
		}
	}
	for _, p := range []struct{ re, what string }{
		{`\b` + n + `\s*` + oracleAssign, "an assignment"},
		{`(?:^|[^+])\+\+\s*` + n + `\b`, "a count before"}, // not "+++i", which is "++" "+" i
		{`(?:^|[^-])--\s*` + n + `\b`, "a count before"},
		{`\b` + oracleType + `\s+` + n + `\b`, "a declaration"},
		{`\b[A-Za-z_]\w*\s+` + n + `\s*\(`, "a function"},
		{`,\s*` + n + `\s*(?:=[^=]|;)`, "a declaration beside another"},
		{`\.\s*` + n + `\b`, "a field"},
	} {
		if m := regexp.MustCompile(p.re).FindString(text); m != "" {
			return p.what + " in " + strconv.Quote(m)
		}
	}
	return ""
}

// oracleLoops finds in a source that was taken what the checker was there to keep out: a loop's variable
// written to or declared in its body, and a const that bounds a loop declared more than once or written to.
func oracleLoops(src string) string {
	text := oracleStrip(src)
	for _, m := range oracleFor.FindAllStringSubmatchIndex(text, -1) {
		v := text[m[2]:m[3]]
		open := strings.Index(text[m[1]:], "{")
		if open < 0 {
			continue
		}
		open += m[1]
		depth, end := 0, -1
		for i := open; i < len(text) && end < 0; i++ {
			switch text[i] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			continue
		}
		if w := oracleWrites(text[open+1:end], v); w != "" {
			return "the variable " + v + " of a loop: " + w
		}
		if m[4] >= 0 {
			b := text[m[4]:m[5]]
			if b == "" || b[0] >= '0' && b[0] <= '9' {
				continue
			}
			// Its first declaration is the one place it may be declared.
			loc := regexp.MustCompile(`\bconst\s+int\s+` + regexp.QuoteMeta(b) + `\s*=\s*\d+\s*;`).FindStringIndex(text)
			if loc == nil {
				continue
			}
			if w := oracleWrites(text[:loc[0]]+" "+text[loc[1]:], b); w != "" {
				return "the const " + b + " that bounds a loop: " + w
			}
		}
	}
	return ""
}

// loopBody is a shader whose loop has body inside it, with what a body wants to use declared round it.
func loopBody(body string) string {
	return "float pick(int a, int b) { return float(a + b); }\n" +
		"vec4 shade(vec2 p) {\n  float s = 0.0;\n  int k = 0;\n  for (int i = 0; i < 8; i++) {\n    " + body + "\n  }\n  return vec4(s);\n}\n"
}

// Every way to set, count or declare again the variable of a loop in its body is refused, and every way to
// read it is taken: the rule is a list of the places it may stand, so a way to write that nobody thought of
// is refused with the rest.
func TestShaderLoopVariableIsReadOnly(t *testing.T) {
	changes := []string{
		"i = 0;", "(i) = 0;", "((i)) = 0;", "(i) += 1;", "(i)++;", "(((i)))++;", "i++;", "++i;", "i--;", "--i;",
		"i += 1;", "i -= 1;", "i *= 2;", "i /= 2;", "i %= 2;", "i <<= 1;", "i >>= 1;", "i &= 1;", "i |= 1;", "i ^= 1;",
		"k = (0, i = 0);", "k = (i = 1);", "k = i = 1;", "k = i++;", "k = ++i;", "k = i-- + 1;", "s += float(i++);", "s += float(++i);",
		"s = 1.0, i = 3;", "if (s > 0.0) i = 0;", "if (s > 0.0) { } else i = 0;", "if (s > 0.0) i++;",
		"int i = 0;", "int a = 1, i = 2;", "int a, i;", "float i = 0.0;", "ivec2 i = ivec2(0);", "const int i = 3;",
		"for (int i = 0; i < 2; i++) { }", "k = pick(1, 2), i = 4;", "i.x = 1;",
	}
	for _, c := range changes {
		t.Run("refuses "+c, func(t *testing.T) {
			src := loopBody(c)
			_, err := ValidTurnShader(src)
			if err == nil || !strings.Contains(err.Error(), `the loop variable "i"`) && !strings.Contains(err.Error(), "is not part of the language") {
				t.Errorf("%v\n%s", err, src)
			}
		})
	}
	reads := []string{
		"s += float(i);", "k = i;", "k = i + 1;", "k = -i;", "k = 2 * i - 1;", "k = i * i;", "s += bands[i];", "s += bands[i + 1];",
		"if (i == 3) { s = 1.0; }", "if (i != 3 && i < 6 || i >= 7) { s = 1.0; }", "s += pick(i, 2);", "s += pick(2, i);", "s += pick(i, i);",
		"s = i < 4 ? 1.0 : 2.0;", "s = s > 0.0 ? float(i) : float(-i);", "k += i;",
		"for (int j = 0; j < 2; j++) { k += i + j; }",
	}
	for _, r := range reads {
		t.Run("takes "+r, func(t *testing.T) { wantOK(t, loopBody(r)) })
	}
	// A parenthesized loop variable is refused unless it is a call's argument, where nothing can be assigned
	// to it: "(i)" as an operand is not told from "(i) = 0" by looking at the name, so it is not taken.
	wantIssue(t, loopBody("k = k + (i);"), `the loop variable "i"`)
	wantOK(t, loopBody("s += float((float(i)));"))
}

// Every way to set or declare again a global const int that bounds a loop is refused, wherever in the source
// it stands, and every way to read it is taken. A const that bounds no loop is not held to anything.
func TestShaderBoundConstIsDeclaredOnce(t *testing.T) {
	const head = "const int N = 8;\n"
	loop := "for (int i = 0; i < N; i++) { s += 1.0; }"
	inShade := func(stmt string) string {
		return head + "vec4 shade(vec2 p) {\n  float s = 0.0;\n  int k = 0;\n  " + stmt + "\n  " + loop + "\n  return vec4(s);\n}\n"
	}
	changes := []string{
		"int N = int(p.x) * 100000;", "int a = 1, N = 5;", "int a = 1, b = 2, N = 5;", "float a, N;", "const int N = 100000;",
		"N = 5;", "N++;", "++N;", "N += 5;", "(N) = 5;", "k = (0, N = 5);", "k = N = 5;", "int[3] N;", "float N = 1.0;",
		"ivec2 N = ivec2(1);", "for (int N = 0; N < 3; N++) { }",
	}
	for _, c := range changes {
		t.Run("refuses "+c, func(t *testing.T) {
			src := inShade(c)
			_, err := ValidTurnShader(src)
			if err == nil || !strings.Contains(err.Error(), `the constant "N" bounds a loop`) && !strings.Contains(err.Error(), "a for loop is for") &&
				!strings.Contains(err.Error(), "is not part of the language") {
				t.Errorf("%v\n%s", err, src)
			}
		})
	}
	// Declared again outside any function body, or as a parameter, or a field, or a function: all of them
	// are a name beside a type.
	for _, c := range []string{
		"const int N = 100000;\n", "int N = 100000;\n", "float N;\n", "struct S { int N; };\n", "struct S { float a, N; };\n",
		"float N(float x) { return x; }\n", "float f(int N) { return 1.0; }\n", "float f(float a, int N) { return a; }\n",
		"float f(int N);\n", "float f(in int N) { return 1.0; }\n",
	} {
		t.Run("refuses "+strings.TrimSpace(c), func(t *testing.T) {
			src := head + c + "vec4 shade(vec2 p) {\n  float s = 0.0;\n  " + loop + "\n  return vec4(s);\n}\n"
			wantIssue(t, src, `the constant "N" bounds a loop`)
		})
	}
	for _, r := range []string{
		"k = N;", "k = N - 1;", "s += float(N);", "s += bands[N - 1];", "if (k < N) { s = 1.0; }", "for (int j = 0; j < N; j++) { s += 1.0; }",
		"k = N > 4 ? N : 4;",
	} {
		t.Run("takes "+r, func(t *testing.T) { wantOK(t, inShade(r)) })
	}
	// A const that bounds no loop may be declared again, as any other name.
	wantOK(t, head+"float f(int N) { return float(N); }\nvec4 shade(vec2 p) {\n  int N = 3;\n  for (int i = 0; i < 8; i++) { N += 1; }\n  return vec4(f(N));\n}\n")
	// And two loops with one const, or each with its own.
	wantOK(t, "const int N = 8;\nconst int M = 4;\nvec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < N; i++) { s += 1.0; }\n  for (int i = 0; i < M; i++) { s += 1.0; }\n  for (int i = 0; i <= N; i += 2) { s += 1.0; }\n  return vec4(s);\n}\n")
	// The second of two consts of a name is what is refused, and it is so whichever loop reads it.
	wantIssue(t, "const int M = 4;\nconst int M = 100000;\nvec4 shade(vec2 p) {\n  float s = 0.0;\n  for (int i = 0; i < M; i++) { s += 1.0; }\n  return vec4(s);\n}\n", `the constant "M" bounds a loop`)
}

// A chain of calls costs what its calls multiply to, whether the calls are in loops or not, and no loop
// that stays inside its limits is a way round the cost's.
func TestShaderCostThroughCalls(t *testing.T) {
	chain := func(levels, loop int) string {
		src := "float f0(float x) { return x * x + x; }\n"
		for i := 1; i <= levels; i++ {
			src += fmt.Sprintf("float f%d(float x) {\n  float s = 0.0;\n  for (int i = 0; i < %d; i++) { s += f%d(x); }\n  return s;\n}\n", i, loop, i-1)
		}
		return src + fmt.Sprintf("vec4 shade(vec2 p) { return vec4(f%d(p.x)); }\n", levels)
	}
	wantOK(t, chain(2, 4))
	wantOK(t, chain(1, 32))
	wantIssue(t, chain(2, 32), "the estimated cost is")
	wantIssue(t, chain(3, 16), "the estimated cost is")
	// The loops themselves weigh 3 * 16 only.
	if c, err := ValidTurnShader(chain(3, 16)); err == nil {
		t.Errorf("taken: %+v", c)
	} else if strings.Contains(err.Error(), "the loops weigh") {
		t.Errorf("the loops are within their weight, the cost is not: %v", err)
	}
}
