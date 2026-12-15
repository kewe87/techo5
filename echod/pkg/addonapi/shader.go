package addonapi

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Drawing programs from add-ons (turn3, a fork extension: not part of the upstream API). An add-on with
// the turn.shader capability (and turn.style, which it needs) gives the device a shader: a small
// fragment program, in GLSL ES 1.00, that draws a phase of its turn look inside a square the device
// chooses, on the graphics chip. It puts the program (turn.shader), then names it in a phase of its pack
// (TurnPhase.Shader). The phase's frames stay in the pack: they are what is drawn where the program is
// not, which for now is everywhere (a device answers "draws": "frames" until its drawing helper takes
// the program in).
//
// The program is untrusted text, so it is held to a much smaller language than GLSL before it goes
// anywhere near a compiler (ValidTurnShader, a tokenizer and no regular expression): no preprocessor, no
// declarations of its own, loops with a constant bound only, reads of its own pictures only, and limits
// on its size, its nesting and its estimated cost. The same check runs in the daemon, the fake daemon
// and an add-on's own tests, as ValidSkinPack's does for skins. What it cannot say is whether the
// program compiles or how long it takes on the chip: feature/shaderguard finds that out on the device.
//
// What a program is given, and nothing else (TurnShaderUniforms; a program declares none of them):
// size, time, level, phase, sinceBeat, sinceFlash, bands (18 numbers), prm0 to prm3 and the pictures t0 to
// t3. It defines one function, vec4 shade(vec2 p), which returns the colour of the pixel p as premultiplied
// RGBA.
//
// With turn4 a program may also read dock and fade, the two numbers of a look that goes into the corner
// (TurnDock). The device hands them over in the last two of the params (DeviceShader), so a program that
// reads either has two params fewer (MaxDockShaderParams).

// The limits on a shader, the same on the device and in ValidTurnShader.
const (
	// MaxShaderSource is the most bytes a shader's source may have.
	MaxShaderSource = 8 << 10
	// MaxShaderTokens is the most tokens a source may have, its comments left out.
	MaxShaderTokens = 3000
	// MaxShaderParenDepth is how deeply ( and [ may nest, and MaxShaderBlockDepth how deeply { may.
	MaxShaderParenDepth = 16
	MaxShaderBlockDepth = 8
	// MaxShaderFuncs is how many functions a source may define, shade among them.
	MaxShaderFuncs = 16
	// MaxShaderIdent is the most characters a name may have.
	MaxShaderIdent = 32
	// MaxShaderLoop is how many times one loop may run, and MaxShaderLoopWeight what all the loops of a
	// source may weigh together: each loop counts as many runs as it has, times those of the loops round
	// it.
	MaxShaderLoop       = 32
	MaxShaderLoopWeight = 256
	// MaxShaderCost is the most a source may be estimated to cost (Cost.Total).
	MaxShaderCost = 2000
	// MaxTurnShaders is how many shaders an add-on may have put at once.
	MaxTurnShaders = 3
	// MaxShaderTextures is how many of the add-on's turn frames one shader may read.
	MaxShaderTextures = 4
	// MaxShaderTextureBudget is the most the pictures of all an add-on's shaders may take, each counted
	// as a turn frame is (four bytes a pixel): the chip keeps a copy beside the frames' own.
	MaxShaderTextureBudget = 6 << 20
	// MaxTurnShaderParams is how many numbers a phase gives its shader, and MaxTurnShaderParam the most
	// any may be, either way. Sixteen, in four vec4s, is what the built-in Jarvis ring takes that is
	// neither a time nor the voice: ten numbers (brightness, sweep, breath, voice gain, think, ear, mouth,
	// strength, spin, the fixed scale's on/off) and two colours of three.
	MaxTurnShaderParams = 16
	MaxTurnShaderParam  = 1000
	// MaxDockShaderParams is how many a phase gives a shader that reads dock or fade (turn4).
	MaxDockShaderParams = MaxTurnShaderParams - 2
	// TurnShaderBands is how many bands of the voice a shader is given, 0 to 1 each: the ring's 18 ticks,
	// each as high as its band, is what wants them.
	TurnShaderBands = 18
	// TurnShaderAgeMax is where the seconds of time, sinceBeat and sinceFlash stop: time begins again at
	// it, the two ages stay.
	TurnShaderAgeMax = 3600
)

// What a device says it would do with a shader (TurnShaderResult.Draws).
const (
	// TurnDrawsGPU is that it runs the program on its graphics chip.
	TurnDrawsGPU = "gpu"
	// TurnDrawsFrames is that it draws the phase's frames instead.
	TurnDrawsFrames = "frames"
)

// The states of turn.shader.state (TurnShaderState.State) and the reasons that go with refused and off.
// Neither list is closed: an add-on treats a word it does not know as a reason to expect frames.
const (
	TurnShaderChecking = "checking"
	TurnShaderReady    = "ready"
	TurnShaderRefused  = "refused"
	TurnShaderOff      = "off"

	TurnShaderSlow    = "slow"
	TurnShaderCompile = "compile"
	TurnShaderProbe   = "probe"
	TurnShaderDevice  = "device"
	TurnShaderNight   = "night"
	TurnShaderHeat    = "heat"
)

// TurnShader is a turn.shader: one drawing program of the add-on's, by a name of its own, kept in RAM
// until turn.clear, another put of the name, or the add-on's last connection closing. Textures are the
// names of turn frames the add-on has put, up to MaxShaderTextures, which the program reads as t0, t1 and
// so on, in this order.
type TurnShader struct {
	Name     string   `json:"name"`
	Source   string   `json:"source"`
	Textures []string `json:"textures,omitempty"`
}

// TurnShaderResult answers a turn.shader the device took: what the program is estimated to cost out of
// what it may, and what this device would draw with it (TurnDrawsGPU or TurnDrawsFrames). Draws says what
// the device would do; whether it does is told by turn.shader.state. More fields may come, and a client
// that reads this one leaves a field it does not know alone.
type TurnShaderResult struct {
	Cost   int    `json:"cost"`
	Budget int    `json:"budget"`
	Draws  string `json:"draws"`
}

// TurnShaderState is a turn.shader.state: what became of a program on this device, with a reason where
// there is one. Sent from the step that draws shaders on; a device that does not draw them sends none.
type TurnShaderState struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// TurnShaderRef is a phase's shader: the name of one the add-on put, and the numbers it is given as
// prm0 to prm3 (up to MaxTurnShaderParams, four to a vec4 in order, each within MaxTurnShaderParam either
// way; those not given are 0).
type TurnShaderRef struct {
	Name   string    `json:"name"`
	Params []float64 `json:"params,omitempty"`
}

// ShaderUniform is something the device gives a shader to read.
type ShaderUniform struct {
	Name, Type, Meaning string
}

// TurnShaderUniforms is everything a shader is given, besides the pixel its shade function is asked
// for. A program declares none of them; it uses the names.
var TurnShaderUniforms = []ShaderUniform{
	{"size", "vec2", "the size of the square in pixels"},
	{"time", "float", "seconds since the phase began, modulo 3600"},
	{"level", "float", "how loud the voice is, 0 to 1, as the loud frames follow it"},
	{"bands", "float[18]", "eighteen bands of the voice, 0 to 1, low to high; index them with a loop's variable"},
	{"phase", "float", "0 listening, 1 thinking, 2 replying, 3 done, 4 failed"},
	{"sinceBeat", "float", "seconds since the look's beat, the moment a turn has heard enough and goes on to think; 3600 when there has been none lately"},
	{"sinceFlash", "float", "seconds since its flash, the moment an answer is said and the turn ends; 3600 likewise"},
	{"prm0", "vec4", "the phase's first four params"},
	{"prm1", "vec4", "params 5 to 8"},
	{"prm2", "vec4", "params 9 to 12"},
	{"prm3", "vec4", "params 13 to 16"},
	{"t0", "sampler2D", "the first named picture, premultiplied RGBA; t1, t2 and t3 are the next ones"},
	{"dock", "float", "how far the look is on its way into the corner, 0 in the middle to 1 there; 0 for a look that does not dock (turn4)"},
	{"fade", "float", "how much of the look is there, 1 in full, less as it goes to rest or out; the device dims the colour by itself (turn4)"},
}

// The names of turn4, and what the device has in their place.
const (
	shaderDock, shaderDockIs = "dock", "prm3.z"
	shaderFade, shaderFadeIs = "fade", "prm3.w"
)

func isDockName(s string) bool { return s == shaderDock || s == shaderFade }

// ShaderDocks is whether a source reads dock or fade.
func ShaderDocks(src string) bool { return DeviceShader(src) != src }

// DeviceShader is a source that passed ValidTurnShader as the device gives it to its drawing helper: dock
// and fade, outside comments, as the two params they arrive in. A source that reads neither is as it was.
func DeviceShader(src string) string {
	var b strings.Builder
	last, n := 0, len(src)
	for i := 0; i < n; {
		switch c := src[i]; {
		case strings.HasPrefix(src[i:], "//"):
			for i < n && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				end = n - i - 4
			}
			i = max(i+2, i+2+end+2)
		case isShaderIdentChar(c):
			j := i + 1
			for j < n && isShaderIdentChar(src[j]) {
				j++
			}
			is := ""
			switch src[i:j] {
			case shaderDock:
				is = shaderDockIs
			case shaderFade:
				is = shaderFadeIs
			}
			if is != "" {
				b.WriteString(src[last:i])
				b.WriteString(is)
				last = j
			}
			i = j
		default:
			i++
		}
	}
	if last == 0 {
		return src
	}
	b.WriteString(src[last:])
	return b.String()
}

// Cost is what ValidTurnShader found out about a source that it takes.
type Cost struct {
	// Total is the estimated cost of drawing one pixel, in the units MaxShaderCost is: each operator and
	// each call counts 1, a call of sin, cos, tan, asin, acos, atan, pow, exp, exp2, log, log2, sqrt,
	// inversesqrt, normalize, length, distance or mod counts 4, texture2D 8, and a call of a function of
	// the source its own cost; all of it times the runs of the loops round it. A rough brake, no promise.
	Total int
	// Loops is the weight of the source's loops against MaxShaderLoopWeight.
	Loops int
	// Tokens and Functions are against MaxShaderTokens and MaxShaderFuncs.
	Tokens    int
	Functions int
	// Samplers is how many pictures the source reads: the highest of t0 to t3 it reads, plus one.
	Samplers int
}

// maxShaderIssues is how many reasons a refusal names; the rest are counted.
const maxShaderIssues = 12

type shaderIssue struct {
	line int
	text string
}

// shaderIssues collects the reasons a source is refused, each with its line.
type shaderIssues struct {
	list []shaderIssue
	more int
}

func (s *shaderIssues) add(line int, format string, a ...any) {
	if len(s.list) >= maxShaderIssues {
		s.more++
		return
	}
	s.list = append(s.list, shaderIssue{line, fmt.Sprintf(format, a...)})
}

func (s *shaderIssues) any() bool { return len(s.list) > 0 }

// err is the issues as a bad_request, by line: "line 7: "while" is not allowed; line 9: ...".
func (s *shaderIssues) err() error {
	sort.SliceStable(s.list, func(i, j int) bool { return s.list[i].line < s.list[j].line })
	parts := make([]string, 0, len(s.list)+1)
	for _, is := range s.list {
		parts = append(parts, fmt.Sprintf("line %d: %s", is.line, is.text))
	}
	if s.more > 0 {
		parts = append(parts, fmt.Sprintf("and %d more", s.more))
	}
	return bad("the shader is refused: %s", strings.Join(parts, "; "))
}

const (
	tkIdent = iota
	tkNum
	tkOp
	tkPunct
)

// shaderTok is a token with the line it is on. intVal is the value of a decimal integer literal, and -1
// for any other token.
type shaderTok struct {
	kind   int
	text   string
	line   int
	intVal int
}

func isShaderIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
func isShaderDigit(c byte) bool { return c >= '0' && c <= '9' }
func isShaderIdentChar(c byte) bool {
	return isShaderIdentStart(c) || isShaderDigit(c)
}

var (
	shaderOps3 = []string{"<<=", ">>="}
	shaderOps2 = []string{"++", "--", "+=", "-=", "*=", "/=", "%=", "==", "!=", "<=", ">=", "&&", "||", "^^", "<<", ">>", "&=", "|=", "^="}
)

const (
	shaderOps1   = "+-*/%<>=!&|^~?:"
	shaderPunct1 = "()[]{},;."
)

// shaderRaw refuses the bytes no shader needs, anywhere in the text, comments too: a backslash can
// continue a comment onto the next line in some compilers, a NUL or a byte past 0x7F may end or change
// a string the compiler reads, and a carriage return that is not part of a line break is a line break to
// some compilers and not to others. It says whether the text is clean.
func shaderRaw(src string, is *shaderIssues) bool {
	line, clean := 1, true
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '\n':
			line++
		case c == '\t':
		case c == '\r':
			if i+1 >= len(src) || src[i+1] != '\n' {
				is.add(line, "a carriage return that is not before a line feed is not allowed")
				clean = false
			}
		case c == 0:
			is.add(line, "a NUL byte is not allowed")
			clean = false
		case c == '\\':
			is.add(line, `a backslash is not allowed`)
			clean = false
		case c < 0x20 || c == 0x7f:
			is.add(line, "the control character 0x%02x is not allowed", c)
			clean = false
		case c > 0x7f:
			is.add(line, "the byte 0x%02x is not allowed: a shader is ASCII", c)
			clean = false
		}
	}
	return clean
}

// lexShader cuts a clean source into tokens, comments left out as a compiler leaves them out (// to the
// end of the line, /* to the next */, each as a space), and refuses what is not a token of the language.
func lexShader(src string, is *shaderIssues) []shaderTok {
	var toks []shaderTok
	line, n := 1, len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				is.add(line, "a comment is never closed")
				return toks
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
		case isShaderIdentStart(c):
			j := i + 1
			for j < n && isShaderIdentChar(src[j]) {
				j++
			}
			toks = append(toks, shaderTok{kind: tkIdent, text: src[i:j], line: line, intVal: -1})
			i = j
		case isShaderDigit(c) || c == '.' && i+1 < n && isShaderDigit(src[i+1]):
			j, tok, ok := lexShaderNumber(src, i, line)
			if !ok {
				is.add(line, "%q is not a number", src[i:j])
			} else {
				toks = append(toks, tok)
			}
			i = j
		case c == '#':
			is.add(line, `"#" is not allowed: there is no preprocessor`)
			i++
		default:
			if op := shaderOperator(src[i:]); op != "" {
				toks = append(toks, shaderTok{kind: tkOp, text: op, line: line, intVal: -1})
				i += len(op)
			} else if strings.IndexByte(shaderPunct1, c) >= 0 {
				toks = append(toks, shaderTok{kind: tkPunct, text: string(c), line: line, intVal: -1})
				i++
			} else {
				is.add(line, "%q is not part of the language", string(c))
				i++
			}
		}
		if len(toks) > MaxShaderTokens {
			is.add(line, "more than %d tokens", MaxShaderTokens)
			return toks
		}
	}
	return toks
}

// shaderOperator is the longest operator s begins with, or "".
func shaderOperator(s string) string {
	for _, list := range [][]string{shaderOps3, shaderOps2} {
		for _, op := range list {
			if strings.HasPrefix(s, op) {
				return op
			}
		}
	}
	if strings.IndexByte(shaderOps1, s[0]) >= 0 {
		return s[:1]
	}
	return ""
}

// lexShaderNumber reads the number at src[i]: decimal, octal or hex integers and floats as GLSL ES 1.00
// writes them, none with a suffix. It answers where the text it read ends, the token, and whether it was
// one: a number followed straight by a letter ("1x", "1.0f") or an octal with an 8 in it is not.
func lexShaderNumber(src string, i, line int) (int, shaderTok, bool) {
	n, j := len(src), i
	float, hex := false, false
	if src[j] == '0' && j+1 < n && (src[j+1] == 'x' || src[j+1] == 'X') {
		hex = true
		j += 2
		for j < n && (isShaderDigit(src[j]) || src[j] >= 'a' && src[j] <= 'f' || src[j] >= 'A' && src[j] <= 'F') {
			j++
		}
		if j == i+2 {
			return j, shaderTok{}, false
		}
	} else {
		for j < n && isShaderDigit(src[j]) {
			j++
		}
		if j < n && src[j] == '.' {
			float = true
			j++
			for j < n && isShaderDigit(src[j]) {
				j++
			}
		}
		if j < n && (src[j] == 'e' || src[j] == 'E') {
			k := j + 1
			if k < n && (src[k] == '+' || src[k] == '-') {
				k++
			}
			if k < n && isShaderDigit(src[k]) {
				for k < n && isShaderDigit(src[k]) {
					k++
				}
				float, j = true, k
			}
		}
	}
	if j < n && isShaderIdentChar(src[j]) {
		for j < n && isShaderIdentChar(src[j]) {
			j++
		}
		return j, shaderTok{}, false
	}
	text := src[i:j]
	tok := shaderTok{kind: tkNum, text: text, line: line, intVal: -1}
	if !float && !hex {
		allDigits := true
		for k := 0; k < len(text); k++ {
			allDigits = allDigits && isShaderDigit(text[k])
		}
		switch {
		case allDigits && len(text) > 1 && text[0] == '0':
			// An octal: no 8 or 9 in it.
			if strings.ContainsAny(text, "89") {
				return j, shaderTok{}, false
			}
		case allDigits && len(text) <= 6:
			v := 0
			for k := 0; k < len(text); k++ {
				v = v*10 + int(text[k]-'0')
			}
			tok.intVal = v
		}
	}
	return j, tok, true
}

// shaderBanned are the words a source may not use, and why where it helps.
var shaderBanned = map[string]string{
	"while":     "",
	"do":        "",
	"uniform":   "a shader declares nothing; the device gives it the names it may read",
	"attribute": "a shader declares nothing; the device gives it the names it may read",
	"varying":   "a shader declares nothing; the device gives it the names it may read",
	"precision": "the device sets the precision",
	"main":      "a shader defines shade(), and the device supplies main()",
	"out":       "a function gives its answer with return",
	"inout":     "a function gives its answer with return",
	"canvas":    "a shader never sees the screen",
	"csize":     "a shader never sees the screen",
	"page":      "a shader never sees the screen",

	"texture2DProj":     "a picture is read with texture2D(t0, uv) only",
	"texture2DLod":      "a picture is read with texture2D(t0, uv) only",
	"texture2DProjLod":  "a picture is read with texture2D(t0, uv) only",
	"texture2DGrad":     "a picture is read with texture2D(t0, uv) only",
	"texture2DProjGrad": "a picture is read with texture2D(t0, uv) only",
	"textureCube":       "a picture is read with texture2D(t0, uv) only",
	"textureCubeLod":    "a picture is read with texture2D(t0, uv) only",
	"textureCubeProj":   "a picture is read with texture2D(t0, uv) only",
	"textureCubeGrad":   "a picture is read with texture2D(t0, uv) only",
	"texture3D":         "a picture is read with texture2D(t0, uv) only",
	"texture3DLod":      "a picture is read with texture2D(t0, uv) only",
	"texture3DProj":     "a picture is read with texture2D(t0, uv) only",
	"texture":           "a picture is read with texture2D(t0, uv) only",
	"textureLod":        "a picture is read with texture2D(t0, uv) only",
	"textureProj":       "a picture is read with texture2D(t0, uv) only",
	"textureGrad":       "a picture is read with texture2D(t0, uv) only",
	"textureOffset":     "a picture is read with texture2D(t0, uv) only",
	"textureSize":       "a picture is read with texture2D(t0, uv) only",
	"texelFetch":        "a picture is read with texture2D(t0, uv) only",
	"dFdx":              "there are no derivatives",
	"dFdy":              "there are no derivatives",
	"fwidth":            "there are no derivatives",
}

// shaderHeavy are the calls that cost 4 where others cost 1.
var shaderHeavy = map[string]bool{
	"sin": true, "cos": true, "tan": true, "asin": true, "acos": true, "atan": true, "pow": true, "exp": true,
	"exp2": true, "log": true, "log2": true, "sqrt": true, "inversesqrt": true, "normalize": true, "length": true,
	"distance": true, "mod": true,
}

// shaderNotCall are the words that may stand before a ( without being a call.
var shaderNotCall = map[string]bool{"if": true, "for": true, "while": true, "return": true, "switch": true}

const (
	costCap       = int64(1) << 40
	maxFinalCost  = 1<<31 - 1
	costTexture   = 8
	costHeavyCall = 4
)

func satAdd(a, b int64) int64 { return min(a+b, costCap) }
func satMul(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a > costCap/b {
		return costCap
	}
	return min(a*b, costCap)
}

// ValidTurnShader checks a shader's source as the device checks it before the source goes near a
// compiler, and says what it is estimated to cost. A source it refuses is a bad_request that names every
// reason it found, each with its line ("line 7: "while" is not allowed"), or a too_large one when the
// source is past MaxShaderSource. An add-on's tests can hold its shaders to it. It passes a source that
// is within the rules; the compiler still has the last word on whether it is GLSL, and the device on
// whether it is fast enough.
func ValidTurnShader(src string) (Cost, error) {
	var c Cost
	if len(src) > MaxShaderSource {
		return c, tooLarge("a shader's source is at most %d bytes; this one is %d", MaxShaderSource, len(src))
	}
	var is shaderIssues
	if !shaderRaw(src, &is) {
		return c, is.err()
	}
	toks := lexShader(src, &is)
	c.Tokens = len(toks)
	if is.any() {
		return c, is.err()
	}
	if len(toks) == 0 {
		return c, bad("the shader is refused: the source is empty")
	}
	checkShader(toks, &is, &c)
	if is.any() {
		return c, is.err()
	}
	if dev := DeviceShader(src); dev != src {
		// The helper holds what it is given to the same limits.
		if len(dev) > MaxShaderSource {
			return c, tooLarge("a shader's source is at most %d bytes with each dock and fade counted as %d; this one is %d", MaxShaderSource, len(shaderDockIs), len(dev))
		}
		if n := len(lexShader(dev, &is)); n > MaxShaderTokens {
			return c, tooLarge("a shader has at most %d tokens with each dock and fade counted as 3; this one has %d", MaxShaderTokens, n)
		}
	}
	return c, nil
}

// shaderFunc is a function of the source, defined or only declared.
type shaderFunc struct {
	name        string
	ret         string
	line        int
	open, close int // the { and } of its body; -1 for a declaration
	params      []shaderTok
}

func (f *shaderFunc) defined() bool { return f.open >= 0 }

// shaderLoop is a for loop that passed its header's checks.
type shaderLoop struct {
	at, open, end, iters int
	v                    string
	bound                string // the const that bounds it, "" for a number
}

// checkShader holds a clean list of tokens to the rules, adding every reason it finds to is, and fills in
// c.
func checkShader(toks []shaderTok, is *shaderIssues, c *Cost) {
	match, ok := matchShader(toks, is)
	if !ok {
		return
	}
	checkShaderWords(toks, is, c)
	funcs, consts, constAt := shaderTopLevel(toks, match)
	checkShaderFuncs(funcs, is, c)
	weights, loops := checkShaderLoops(toks, match, consts, constAt, is)
	c.Loops = int(min(loops, maxFinalCost))
	if loops > MaxShaderLoopWeight {
		is.add(toks[0].line, "the loops weigh %d, and at most %d is allowed: each counts its runs times those of the loops round it", loops, MaxShaderLoopWeight)
	}
	if is.any() {
		return
	}
	cc := &shaderCost{toks: toks, weights: weights, is: is, defs: map[string][]*shaderFunc{}, memo: map[*shaderFunc]int64{}, busy: map[*shaderFunc]bool{}}
	for _, f := range funcs {
		if f.defined() {
			cc.defs[f.name] = append(cc.defs[f.name], f)
		}
	}
	total := cc.call("shade")
	if is.any() {
		return
	}
	c.Total = int(min(total, maxFinalCost))
	if total > MaxShaderCost {
		is.add(cc.firstLine("shade"), "the estimated cost is %d, and at most %d is allowed", total, MaxShaderCost)
	}
}

// matchShader pairs every bracket with its partner, and holds the nesting to its limits. It says whether
// the brackets are balanced, which the rest needs.
func matchShader(toks []shaderTok, is *shaderIssues) ([]int, bool) {
	match := make([]int, len(toks))
	for i := range match {
		match[i] = -1
	}
	var stack []int
	paren, block := 0, 0
	parenSaid, blockSaid := false, false
	for i, t := range toks {
		if t.kind != tkPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			stack = append(stack, i)
			if t.text == "{" {
				block++
				if block > MaxShaderBlockDepth && !blockSaid {
					blockSaid = true
					is.add(t.line, "blocks are nested more than %d deep", MaxShaderBlockDepth)
				}
			} else {
				paren++
				if paren > MaxShaderParenDepth && !parenSaid {
					parenSaid = true
					is.add(t.line, "brackets are nested more than %d deep", MaxShaderParenDepth)
				}
			}
		case ")", "]", "}":
			if len(stack) == 0 {
				is.add(t.line, "%q closes nothing", t.text)
				return match, false
			}
			o := stack[len(stack)-1]
			if want := map[string]string{"(": ")", "[": "]", "{": "}"}[toks[o].text]; want != t.text {
				is.add(t.line, "%q does not close the %q of line %d", t.text, toks[o].text, toks[o].line)
				return match, false
			}
			stack = stack[:len(stack)-1]
			match[o], match[i] = i, o
			if t.text == "}" {
				block--
			} else {
				paren--
			}
		}
	}
	if len(stack) > 0 {
		o := toks[stack[len(stack)-1]]
		is.add(o.line, "%q is never closed", o.text)
		return match, false
	}
	return match, true
}

// dockOnlyRead is whether the dock or fade at i stands where its value is read: not declared, not written,
// not a part of something else.
func dockOnlyRead(toks []shaderTok, i int) bool {
	if i > 0 {
		p := toks[i-1]
		if p.kind == tkIdent && p.text != "return" && p.text != "else" || p.text == "." || p.text == "++" || p.text == "--" {
			return false
		}
	}
	if i+1 < len(toks) {
		switch n := toks[i+1].text; n {
		case "(", "[", ".", "++", "--", "=":
			return false
		case "==", "!=", "<=", ">=":
		default:
			return len(n) < 2 || toks[i+1].kind != tkOp || !strings.HasSuffix(n, "=")
		}
	}
	return true
}

// checkShaderWords holds each token to the rules that need no structure: the words that are not
// allowed, the length of names, and how pictures are read.
func checkShaderWords(toks []shaderTok, is *shaderIssues, c *Cost) {
	for i, t := range toks {
		if t.kind != tkIdent {
			continue
		}
		switch why, banned := shaderBanned[t.text]; {
		case banned && why == "":
			is.add(t.line, "%q is not allowed", t.text)
		case banned:
			is.add(t.line, "%q is not allowed: %s", t.text, why)
		case strings.HasPrefix(t.text, "gl_"):
			is.add(t.line, "%q is not allowed: the shader's pixel is the p that shade() gets", t.text)
		case isDockName(t.text) && !dockOnlyRead(toks, i):
			is.add(t.line, "%q is a number the device gives: it is read, never declared or set", t.text)
		}
		if len(t.text) > MaxShaderIdent {
			is.add(t.line, "the name %q… is longer than %d characters", t.text[:MaxShaderIdent], MaxShaderIdent)
		}
		if t.text != "texture2D" {
			continue
		}
		if i+3 < len(toks) && toks[i+1].text == "(" && len(toks[i+2].text) == 2 && toks[i+2].text[0] == 't' &&
			toks[i+2].text[1] >= '0' && toks[i+2].text[1] <= '3' && toks[i+3].text == "," {
			c.Samplers = max(c.Samplers, int(toks[i+2].text[1]-'0')+1)
		} else {
			is.add(t.line, "texture2D reads one of t0 to t3 only: texture2D(t0, uv)")
		}
	}
}

// shaderTopLevel finds what stands outside any function body: the functions, defined or only declared,
// and the global constant integers (const int N = 8;) a loop may be bounded by.
func shaderTopLevel(toks []shaderTok, match []int) ([]*shaderFunc, map[string]int, map[string]int) {
	var funcs []*shaderFunc
	consts := map[string]int{}
	constAt := map[string]int{} // where the first declaration of each stands
	for i := 0; i < len(toks); {
		t := toks[i]
		switch {
		case t.text == "const" && i+5 < len(toks) && toks[i+1].text == "int" && toks[i+2].kind == tkIdent &&
			toks[i+3].text == "=" && toks[i+4].kind == tkNum && toks[i+4].intVal >= 0 && toks[i+5].text == ";":
			if _, again := consts[toks[i+2].text]; !again {
				consts[toks[i+2].text] = toks[i+4].intVal
				constAt[toks[i+2].text] = i + 2
			}
			i += 6
		case t.kind == tkIdent && i+1 < len(toks) && toks[i+1].text == "(" &&
			match[i+1]+1 < len(toks) && (toks[match[i+1]+1].text == "{" || toks[match[i+1]+1].text == ";"):
			// A name, its parameters and a body or a semicolon: whatever stands before the name (a struct's
			// closing brace, in a definition that is also a function's return type) the body is a function's
			// and is costed as one.
			cl := match[i+1]
			ret := ""
			if i > 0 {
				ret = toks[i-1].text
			}
			f := &shaderFunc{name: t.text, ret: ret, line: t.line, open: -1, close: -1, params: toks[i+2 : cl]}
			if toks[cl+1].text == "{" {
				f.open, f.close = cl+1, match[cl+1]
				i = f.close + 1
			} else {
				i = cl + 2
			}
			funcs = append(funcs, f)
		case t.text == "{":
			i = match[i] + 1
		default:
			i++
		}
	}
	return funcs, consts, constAt
}

// checkShaderFuncs holds the functions to their count and the one shade to its place: exactly one
// definition of it, vec4 shade(vec2 p).
func checkShaderFuncs(funcs []*shaderFunc, is *shaderIssues, c *Cost) {
	var defs, shades []*shaderFunc
	for _, f := range funcs {
		if f.defined() {
			defs = append(defs, f)
		}
		if f.name == "shade" {
			shades = append(shades, f)
		}
	}
	c.Functions = len(defs)
	if len(defs) > MaxShaderFuncs {
		is.add(defs[MaxShaderFuncs].line, "more than %d functions are defined", MaxShaderFuncs)
	}
	defined := 0
	for _, f := range shades {
		if f.defined() {
			if defined++; defined > 1 {
				is.add(f.line, "shade is defined twice")
			}
		}
		if f.ret != "vec4" || len(f.params) != 2 || f.params[0].text != "vec2" || f.params[1].kind != tkIdent {
			is.add(f.line, "shade is vec4 shade(vec2 p): it takes the pixel and returns the colour")
		}
	}
	switch {
	case len(shades) == 0:
		is.add(1, "no function vec4 shade(vec2 p) is defined")
	case defined == 0:
		is.add(shades[0].line, "shade is only declared, never defined")
	}
}

// checkShaderLoops holds each for loop to its one form, for (int i = 0; i < 8; i++), with a literal or a
// global const int as the bound (or <= and += 2), a loop body in braces, and a loop variable the body
// leaves alone, and weighs them. It answers each token's weight, the runs of the loops round it, and the
// weight of all the loops together.
func checkShaderLoops(toks []shaderTok, match []int, consts, constAt map[string]int, is *shaderIssues) ([]int64, int64) {
	weights := make([]int64, len(toks))
	for i := range weights {
		weights[i] = 1
	}
	var loops []shaderLoop
	for i, t := range toks {
		if t.kind != tkIdent || t.text != "for" {
			continue
		}
		l, why := parseShaderFor(toks, match, consts, i)
		if why != "" {
			is.add(t.line, "%s", why)
			continue
		}
		loops = append(loops, l)
	}
	for _, l := range loops {
		for k := l.open + 1; k < l.end; k++ {
			weights[k] = satMul(weights[k], int64(l.iters))
		}
	}
	checkLoopNames(toks, loops, constAt, is)
	var total int64
	for _, l := range loops {
		total = satAdd(total, satMul(weights[l.at], int64(l.iters)))
	}
	return weights, total
}

// The names a loop depends on are read only, and that is what is checked, as a list of what may stand
// either side of one rather than a list of the ways to change a name. In a loop's body its variable, and
// anywhere in the source a constant that bounds a loop (which is declared once, at the top), may stand only
// where the value is read. Before such a name may stand an operator, an opening bracket, a comma in a
// call's arguments (in a declaration list a comma would be one name declared beside another), a semicolon
// or a block's brace, or return; after it an operator that does not set, a closing bracket, a comma or a
// semicolon. A name beside a type is a new variable of that name, one beside ++ or = is a change, a name
// with a . is a field, and a lone (name) is allowed only as a call's argument, where it is no place to
// assign to (a function takes no out or inout).
var (
	shaderBeforeRead = map[string]bool{"(": true, "[": true, ",": true, "+": true, "-": true, "*": true, "/": true, "%": true,
		"<": true, ">": true, "<=": true, ">=": true, "==": true, "!=": true, "&&": true, "||": true, "^^": true, "?": true,
		":": true, "=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, ";": true, "{": true, "}": true, "return": true}
	shaderAfterRead = map[string]bool{"+": true, "-": true, "*": true, "/": true, "%": true, "<": true, ">": true, "<=": true,
		">=": true, "==": true, "!=": true, "&&": true, "||": true, "^^": true, "?": true, ":": true, ";": true, ",": true,
		")": true, "]": true}
	shaderKeywords = map[string]bool{"if": true, "else": true, "for": true, "while": true, "do": true, "return": true, "switch": true}
)

// readOnlyUse is whether the name at toks[k] stands where its value is read and nowhere it could be set or
// declared. inner[k] is the bracket round it, -1 for none.
func readOnlyUse(toks []shaderTok, inner []int, k int) bool {
	if k == 0 || k+1 >= len(toks) {
		return false
	}
	prev, next := toks[k-1], toks[k+1]
	if !shaderBeforeRead[prev.text] || !shaderAfterRead[next.text] || prev.kind == tkIdent && prev.text != "return" {
		return false
	}
	if prev.text == "," && (inner[k] < 0 || toks[inner[k]].text != "(" || next.text == ";") {
		return false
	}
	if prev.text == "(" && next.text == ")" {
		if k < 2 || toks[k-2].kind != tkIdent || shaderKeywords[toks[k-2].text] {
			return false
		}
	}
	return true
}

// checkLoopNames holds every loop's variable to its body and every constant that bounds a loop to the one
// place it is declared, as the comment above says.
func checkLoopNames(toks []shaderTok, loops []shaderLoop, constAt map[string]int, is *shaderIssues) {
	inner := make([]int, len(toks)) // the bracket each token is in
	var stack []int
	for i, t := range toks {
		if t.kind == tkPunct && (t.text == ")" || t.text == "]" || t.text == "}") && len(stack) > 0 {
			stack = stack[:len(stack)-1]
		}
		inner[i] = -1
		if len(stack) > 0 {
			inner[i] = stack[len(stack)-1]
		}
		if t.kind == tkPunct && (t.text == "(" || t.text == "[" || t.text == "{") {
			stack = append(stack, i)
		}
	}
	for _, l := range loops {
		for k := l.open + 1; k < l.end; k++ {
			if t := toks[k]; t.kind == tkIdent && t.text == l.v && !readOnlyUse(toks, inner, k) {
				is.add(t.line, "the loop variable %q is changed or declared again inside its loop", l.v)
			}
		}
	}
	done := map[string]bool{}
	for _, l := range loops {
		name := l.bound
		if name == "" || done[name] {
			continue
		}
		done[name] = true
		for k, t := range toks {
			if t.kind == tkIdent && t.text == name && k != constAt[name] && !readOnlyUse(toks, inner, k) {
				is.add(t.line, "the constant %q bounds a loop, so it is declared once at the top and only read; it is set or declared again here", name)
			}
		}
	}
}

const shaderForForm = "a for loop is for (int i = 0; i < 8; i++), with a whole number or a global const int as its bound (or <=, or i += 2), and its body in braces"

// parseShaderFor reads the for at toks[i]: the loop, or why it is refused.
func parseShaderFor(toks []shaderTok, match []int, consts map[string]int, i int) (shaderLoop, string) {
	var none shaderLoop
	if i+1 >= len(toks) || toks[i+1].text != "(" {
		return none, shaderForForm
	}
	cl := match[i+1]
	h := toks[i+2 : cl]
	if len(h) < 11 || h[0].text != "int" || h[1].kind != tkIdent || h[2].text != "=" || h[3].intVal < 0 || h[4].text != ";" {
		return none, shaderForForm
	}
	v := h[1].text
	if h[5].text != v || (h[6].text != "<" && h[6].text != "<=") || h[8].text != ";" || h[9].text != v {
		return none, shaderForForm
	}
	bound := -1
	boundName := ""
	switch {
	case h[7].kind == tkNum && h[7].intVal >= 0:
		bound = h[7].intVal
	case h[7].kind == tkIdent:
		if b, ok := consts[h[7].text]; ok {
			bound, boundName = b, h[7].text
		}
	}
	step := 1
	switch {
	case len(h) == 11 && h[10].text == "++":
	case len(h) == 12 && h[10].text == "+=" && h[11].intVal >= 1:
		step = h[11].intVal
	default:
		return none, shaderForForm
	}
	if bound < 0 {
		return none, shaderForForm
	}
	if cl+1 >= len(toks) || toks[cl+1].text != "{" {
		return none, shaderForForm
	}
	from := h[3].intVal
	iters := 0
	switch {
	case h[6].text == "<" && bound > from:
		iters = (bound - from + step - 1) / step
	case h[6].text == "<=" && bound >= from:
		iters = (bound-from)/step + 1
	}
	if iters > MaxShaderLoop {
		return none, fmt.Sprintf("this loop runs %d times, and at most %d is allowed", iters, MaxShaderLoop)
	}
	return shaderLoop{at: i, open: cl + 1, end: match[cl+1], iters: max(iters, 1), v: v, bound: boundName}, ""
}

// shaderCost estimates what the functions cost, a call of one counting what its body costs.
type shaderCost struct {
	toks    []shaderTok
	weights []int64
	is      *shaderIssues
	defs    map[string][]*shaderFunc
	memo    map[*shaderFunc]int64
	busy    map[*shaderFunc]bool
}

func (cc *shaderCost) firstLine(name string) int {
	if d := cc.defs[name]; len(d) > 0 {
		return d[0].line
	}
	return 1
}

// call is the cost of calling the function of that name: the dearest of its definitions, if it is
// overloaded.
func (cc *shaderCost) call(name string) int64 {
	var worst int64
	for _, f := range cc.defs[name] {
		worst = max(worst, cc.cost(f))
	}
	return worst
}

func (cc *shaderCost) cost(f *shaderFunc) int64 {
	if v, ok := cc.memo[f]; ok {
		return v
	}
	if cc.busy[f] {
		cc.is.add(f.line, "%s calls itself, directly or through another function; recursion is not allowed", f.name)
		return 0
	}
	cc.busy[f] = true
	var sum int64
	for k := f.open + 1; k < f.close; k++ {
		t := cc.toks[k]
		switch {
		case t.kind == tkOp:
			sum = satAdd(sum, cc.weights[k])
		case t.kind == tkIdent && k+1 < len(cc.toks) && cc.toks[k+1].text == "(" && !shaderNotCall[t.text]:
			unit := int64(1)
			switch {
			case len(cc.defs[t.text]) > 0:
				unit = cc.call(t.text)
				// A function of a built-in's name (an overload of it, which GLSL allows) does not make a call of
				// the built-in cheaper than it is.
				if t.text == "texture2D" {
					unit = max(unit, costTexture)
				} else if shaderHeavy[t.text] {
					unit = max(unit, costHeavyCall)
				}
			case t.text == "texture2D":
				unit = costTexture
			case shaderHeavy[t.text]:
				unit = costHeavyCall
			}
			sum = satAdd(sum, satMul(unit, cc.weights[k]))
		}
	}
	delete(cc.busy, f)
	cc.memo[f] = sum
	return sum
}

// ValidTurnShaderPut checks a turn.shader as the device does, but for the names of the frames it reads,
// which only the device knows: the name, the pictures it names (at most MaxShaderTextures, each a frame's
// name, none twice), the source (ValidTurnShader), and that the source reads no more pictures than it
// names.
func ValidTurnShaderPut(t TurnShader) (Cost, error) {
	if !ValidName(t.Name) {
		return Cost{}, bad("a shader's name %q is not a name (lowercase letters, digits and underscores, starting with a letter)", t.Name)
	}
	if len(t.Textures) > MaxShaderTextures {
		return Cost{}, tooLarge("a shader reads at most %d pictures, not %d", MaxShaderTextures, len(t.Textures))
	}
	for i, n := range t.Textures {
		if !ValidName(n) {
			return Cost{}, bad("the shader's picture %q is not a frame's name", n)
		}
		if slices.Contains(t.Textures[:i], n) {
			return Cost{}, bad("the shader names the picture %q twice", n)
		}
	}
	c, err := ValidTurnShader(t.Source)
	if err != nil {
		return c, err
	}
	if c.Samplers > len(t.Textures) {
		return c, bad("the shader reads t%d, and names %d pictures (textures): t0 is the first", c.Samplers-1, len(t.Textures))
	}
	return c, nil
}

// validTurnShaderRef checks the shader a phase names: a name the add-on has put (hasShader), or any
// valid name when that is nil, and up to MaxTurnShaderParams numbers it is given.
func validTurnShaderRef(what string, r *TurnShaderRef, hasShader func(string) bool) error {
	if r == nil {
		return nil
	}
	if !ValidName(r.Name) {
		return bad("%s names the shader %q, which is not a shader's name", what, r.Name)
	}
	if hasShader != nil && !hasShader(r.Name) {
		return bad("%s names the shader %q, which the add-on has not put (turn.shader)", what, r.Name)
	}
	if len(r.Params) > MaxTurnShaderParams {
		return bad("%s gives its shader at most %d params, not %d", what, MaxTurnShaderParams, len(r.Params))
	}
	for _, v := range r.Params {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -MaxTurnShaderParam || v > MaxTurnShaderParam {
			return bad("%s gives its shader params from -%d to %d, not %v", what, MaxTurnShaderParam, MaxTurnShaderParam, v)
		}
	}
	return nil
}

// ShaderNames is every shader the pack's phases name, once each.
func (p *TurnPack) ShaderNames() []string {
	var out []string
	for _, ph := range p.Phases {
		if ph.Shader != nil && !slices.Contains(out, ph.Shader.Name) {
			out = append(out, ph.Shader.Name)
		}
	}
	slices.Sort(out)
	return out
}

// PutTurnShader gives the device one drawing program of the add-on's turn look (shader.go), by name,
// reading the add-on's turn frames named in textures as t0, t1 and so on. It is checked here first as
// the device checks it (ValidTurnShaderPut), and the device answers what it is estimated to cost and what
// it would draw with it.
func (c *Client) PutTurnShader(ctx context.Context, name, source string, textures []string) (TurnShaderResult, error) {
	var out TurnShaderResult
	t := TurnShader{Name: name, Source: source, Textures: textures}
	if _, err := ValidTurnShaderPut(t); err != nil {
		return out, err
	}
	err := c.Call(ctx, OpTurnShader, t, &out)
	return out, err
}
