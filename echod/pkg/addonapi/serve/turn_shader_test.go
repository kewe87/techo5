package serve

import (
	"strings"
	"sync"
	"testing"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

const ringSource = "const int N = 8;\nvec4 shade(vec2 p) {\n  vec2 q = (p - 0.5 * size) / (0.5 * size.x);\n  float a = atan(q.y, q.x) + time * prm0.x;\n  float r = length(q);\n  float w = 0.04 + 0.06 * level;\n  float ring = smoothstep(w, 0.0, abs(r - 0.7));\n  vec4 t = texture2D(t0, vec2(a / 6.2832 + 0.5, 0.5));\n  return vec4(t.rgb * ring, ring) * prm0.y;\n}\n"

// shaderSink is a turnSink that knows shaders too, and says what it would draw them with.
type shaderSink struct {
	turnSink
	mu2   sync.Mutex
	draws string
	puts  []string
}

func (k *shaderSink) TurnShaderPut(id, name string, cost addonapi.Cost) string {
	k.mu2.Lock()
	defer k.mu2.Unlock()
	k.puts = append(k.puts, id+"/"+name)
	return k.draws
}

func (k *shaderSink) putCount() int {
	k.mu2.Lock()
	defer k.mu2.Unlock()
	return len(k.puts)
}

func putFrames(t *testing.T, c *addonapi.Client, side int, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := c.PutTurnFrame(ctx(t), n, pngBytes(t, side, side)); err != nil {
			t.Fatal(n, err)
		}
	}
}

// A shader is checked, kept beside the frames it reads, answered with what it costs and what this device
// would draw it with, and read by the display with the pack that names it; the helper that draws it is
// not there, so the answer is frames.
func TestTurnShader(t *testing.T) {
	r := newRig(t, everything)
	k := &turnSink{}
	r.s.SetTurn(k)
	c := r.dial()

	putFrames(t, c, 50, "a", "b", "ring_a")
	res, err := c.PutTurnShader(ctx(t), "ring", ringSource, []string{"ring_a"})
	if err != nil {
		t.Fatal(err)
	}
	cost, _ := addonapi.ValidTurnShader(ringSource)
	if res.Cost != cost.Total || res.Cost == 0 || res.Budget != addonapi.MaxShaderCost || res.Draws != addonapi.TurnDrawsFrames {
		t.Errorf("answer %+v, cost %+v", res, cost)
	}
	if k.count("meals") != 0 {
		t.Error("a shader no pack names told the display")
	}

	// The pack names it, and the frames stay for where it is not drawn.
	pack := addonapi.TurnPack{Place: addonapi.TurnAbove, Phases: map[string]addonapi.TurnPhase{
		addonapi.TurnListening: {Frames: []string{"a", "b"}, FPS: 8, Shader: &addonapi.TurnShaderRef{Name: "ring", Params: []float64{0.15, 0.9}}},
	}}
	if err := c.SetTurnPack(ctx(t), pack); err != nil {
		t.Fatal(err)
	}
	got, ok := r.s.TurnPack("meals")
	if !ok || len(got.Shaders) != 1 || got.Shaders["ring"].Source != ringSource || len(got.Shaders["ring"].Textures) != 1 {
		t.Fatalf("the shaders as the display reads them: %v %+v", ok, got)
	}
	if _, in := got.ShaderFrames["ring_a"]; !in || len(got.Frames) != 2 {
		t.Errorf("the shader's frame is not given beside the pack's: %v frames %d", got.ShaderFrames, len(got.Frames))
	}
	if ph := got.Pack.Phases[addonapi.TurnListening]; ph.Shader == nil || ph.Shader.Params[1] != 0.9 {
		t.Errorf("the phase's shader %+v", ph.Shader)
	}
	if n := k.count("meals"); n != 1 {
		t.Errorf("the display was told %d times of the pack", n)
	}

	// The same name put again is a change the display reads; so is a frame the shader reads.
	if _, err := c.PutTurnShader(ctx(t), "ring", strings.Replace(ringSource, "0.7", "0.6", 1), []string{"ring_a"}); err != nil {
		t.Fatal(err)
	}
	if n := k.count("meals"); n != 2 {
		t.Errorf("a shader the pack names, put again, told the display %d times in all", n)
	}
	putFrames(t, c, 40, "ring_a")
	if n := k.count("meals"); n != 3 {
		t.Errorf("a frame the shader reads, put again, told the display %d times in all", n)
	}
	// A shader no phase names changes nothing the display draws.
	if _, err := c.PutTurnShader(ctx(t), "spare", ringSource, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if n := k.count("meals"); n != 3 {
		t.Errorf("a shader no phase names told the display (%d)", n)
	}
	if got, _ := r.s.TurnPack("meals"); len(got.Shaders) != 1 {
		t.Errorf("the display is given a shader the pack does not name: %v", got.Shaders)
	}

	// turn.clear lets the shaders go with the pack and the frames; so does the last connection.
	if err := c.ClearTurnPack(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.s.TurnPack("meals"); ok {
		t.Error("turn.clear kept the pack")
	}
	shaders := func() int {
		r.s.mu.Lock()
		defer r.s.mu.Unlock()
		return len(r.s.addons["meals"].turn.shaders)
	}
	if left := shaders(); left != 0 {
		t.Errorf("turn.clear kept %d shaders", left)
	}
	if _, err := c.PutTurnShader(ctx(t), "ring", ringSource, []string{"ring_a"}); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a shader reading a frame that was cleared: %v", err)
	}
	putFrames(t, c, 20, "ring_a")
	if _, err := c.PutTurnShader(ctx(t), "ring", ringSource, []string{"ring_a"}); err != nil {
		t.Fatal(err)
	}
	c.Close()
	eventually(t, "the shaders go with the last connection", func() bool { return shaders() == 0 })
}

// The display's side may say a device draws a shader on its GPU; a word it does not mean is frames.
func TestTurnShaderDraws(t *testing.T) {
	for _, c := range []struct{ said, want string }{
		{addonapi.TurnDrawsGPU, addonapi.TurnDrawsGPU},
		{addonapi.TurnDrawsFrames, addonapi.TurnDrawsFrames},
		{"everywhere", addonapi.TurnDrawsFrames},
		{"", addonapi.TurnDrawsFrames},
	} {
		r := newRig(t, everything)
		k := &shaderSink{draws: c.said}
		r.s.SetTurn(k)
		cl := r.dial()
		res, err := cl.PutTurnShader(ctx(t), "ring", ringSource[:strings.Index(ringSource, "vec4 t =")]+"  return vec4(ring);\n}\n", nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Draws != c.want || k.putCount() != 1 {
			t.Errorf("the display said %q: answered %q, told %d times", c.said, res.Draws, k.putCount())
		}
	}
}

// Without the capability the op is denied, as are the others; with turn.shader but without turn.style it
// is as well, since the frames are what is drawn where the program is not; on a device with no turn
// screen it is unavailable.
func TestTurnShaderRefused(t *testing.T) {
	with := func(caps ...string) *rig {
		return newRig(t, func(dir string) Grant {
			g := everything(dir)
			g.Caps = caps
			return g
		})
	}
	r := with(addonapi.CapCommands, addonapi.CapTurnStyle)
	r.s.SetTurn(&turnSink{})
	if _, err := r.dial().PutTurnShader(ctx(t), "ring", ringSource, []string{"a"}); code(err) != addonapi.CodeDenied {
		t.Errorf("a shader without turn.shader: %v", err)
	}
	r = with(addonapi.CapCommands, addonapi.CapTurnShader)
	r.s.SetTurn(&turnSink{})
	c := r.dial()
	putErr := c.Call(ctx(t), addonapi.OpTurnShader, addonapi.TurnShader{Name: "ring", Source: "vec4 shade(vec2 p) { return vec4(0.0); }"}, nil)
	if code(putErr) != addonapi.CodeDenied || !strings.Contains(putErr.Error(), addonapi.CapTurnStyle) {
		t.Errorf("a shader with turn.shader and no turn.style: %v", putErr)
	}
	r = newRig(t, everything)
	if _, err := r.dial().PutTurnShader(ctx(t), "ring", "vec4 shade(vec2 p) { return vec4(0.0); }", nil); code(err) != addonapi.CodeUnavailable {
		t.Errorf("a shader on a device with no turn screen: %v", err)
	}
}

// What the device would refuse, it refuses with the reasons: bad_request with the lines, too_large for
// the sizes.
func TestTurnShaderChecks(t *testing.T) {
	r := newRig(t, everything)
	r.s.SetTurn(&turnSink{})
	c := r.dial()
	call := func(ts addonapi.TurnShader) error { return c.Call(ctx(t), addonapi.OpTurnShader, ts, nil) }

	// Past the checker: bad_request with every reason and its line, sent past the client's own check.
	err := call(addonapi.TurnShader{Name: "ring", Source: "vec4 shade(vec2 p) {\n  while (true) { }\n  uniform float k;\n  return vec4(0.0);\n}\n"})
	if code(err) != addonapi.CodeBadRequest || !strings.Contains(err.Error(), `line 2: "while" is not allowed`) || !strings.Contains(err.Error(), `line 3: "uniform" is not allowed`) {
		t.Errorf("a source with a while and a uniform: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "Ring", Source: ringSource}); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a name that is not one: %v", err)
	}
	// A source that is the size it may be, and one a byte past.
	pad := "vec4 shade(vec2 p) { return vec4(0.0); }\n// "
	atMost := pad + strings.Repeat("x", addonapi.MaxShaderSource-len(pad))
	if err := call(addonapi.TurnShader{Name: "ring", Source: atMost}); err != nil {
		t.Errorf("a source of %d bytes: %v", len(atMost), err)
	}
	if err := call(addonapi.TurnShader{Name: "ring", Source: atMost + "x"}); code(err) != addonapi.CodeTooLarge {
		t.Errorf("a source of %d bytes: %v", len(atMost)+1, err)
	}
	// An unknown field is the strict reader's, and a later level's.
	var res addonapi.TurnShaderResult
	if err := c.Call(ctx(t), addonapi.OpTurnShader, map[string]any{"name": "ring", "source": atMost, "rect": []int{0, 0, 1, 1}}, &res); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a field of a later level: %v", err)
	}

	// Frames it reads: put, none twice, at most four, and what they take in all.
	if err := call(addonapi.TurnShader{Name: "ring", Source: ringSource, Textures: []string{"missing"}}); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a frame never put: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "ring", Source: ringSource}); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a source reading t0 and naming nothing: %v", err)
	}
	putFrames(t, c, 600, "f1", "f2", "f3", "f4", "f5")
	if err := call(addonapi.TurnShader{Name: "ring", Source: ringSource, Textures: []string{"f1", "f2", "f3", "f4", "f5"}}); code(err) != addonapi.CodeTooLarge {
		t.Errorf("five frames: %v", err)
	}
	// 600 by 600 counts 1.44 MB: four are 5.76 MB, under the 6 MiB; with a fifth in another shader, over.
	if err := call(addonapi.TurnShader{Name: "ring", Source: ringSource, Textures: []string{"f1", "f2", "f3", "f4"}}); err != nil {
		t.Fatalf("four frames: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "other", Source: ringSource, Textures: []string{"f1", "f5"}}); code(err) != addonapi.CodeTooLarge {
		t.Errorf("the pictures of two shaders past the budget: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "other", Source: ringSource, Textures: []string{"f1", "f2"}}); err != nil {
		t.Errorf("a second shader reading frames the first reads, which are counted once: %v", err)
	}
	// Put again in its place, a shader is counted once; the fourth of another name is too many.
	if err := call(addonapi.TurnShader{Name: "ring", Source: ringSource, Textures: []string{"f1"}}); err != nil {
		t.Errorf("a shader put again: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "third", Source: ringSource, Textures: []string{"f1"}}); err != nil {
		t.Errorf("the third shader: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "fourth", Source: ringSource, Textures: []string{"f1"}}); code(err) != addonapi.CodeTooLarge {
		t.Errorf("the fourth shader: %v", err)
	}
	if err := call(addonapi.TurnShader{Name: "third", Source: ringSource, Textures: []string{"f1"}}); err != nil {
		t.Errorf("the third shader put again at the limit: %v", err)
	}
}

// A pack names only shaders the add-on put, and a shader of the pack that is put again is the display's
// to read again.
func TestTurnPackNamesShaders(t *testing.T) {
	r := newRig(t, everything)
	r.s.SetTurn(&turnSink{})
	c := r.dial()
	putFrames(t, c, 30, "a")
	pack := addonapi.TurnPack{Place: addonapi.TurnAbove, Phases: map[string]addonapi.TurnPhase{
		addonapi.TurnListening: {Frames: []string{"a"}, FPS: 8, Shader: &addonapi.TurnShaderRef{Name: "ring"}},
	}}
	err := c.Call(ctx(t), addonapi.OpTurnPack, pack, nil)
	if code(err) != addonapi.CodeBadRequest || !strings.Contains(err.Error(), "which the add-on has not put (turn.shader)") {
		t.Fatalf("a pack naming a shader never put: %v", err)
	}
	if _, err := c.PutTurnShader(ctx(t), "ring", "vec4 shade(vec2 p) { return vec4(0.0); }", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTurnPack(ctx(t), pack); err != nil {
		t.Fatal(err)
	}
	pack.Phases[addonapi.TurnListening] = addonapi.TurnPhase{Frames: []string{"a"}, FPS: 8, Shader: &addonapi.TurnShaderRef{Name: "ring", Params: make([]float64, addonapi.MaxTurnShaderParams+1)}}
	if err := c.Call(ctx(t), addonapi.OpTurnPack, pack, nil); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a phase with seventeen params: %v", err)
	}
	if got, ok := r.s.TurnPack("meals"); !ok || got.Pack.Phases[addonapi.TurnListening].Shader == nil || len(got.Pack.Phases[addonapi.TurnListening].Shader.Params) != 0 {
		t.Errorf("a refused pack left the last one in place: %v %+v", ok, got.Pack)
	}
}

// On a device with no screen, a shader is checked as any device checks it, and let go, and a pack naming
// one is taken for its ring look.
func TestTurnShaderNoScreen(t *testing.T) {
	r := newRig(t, everything)
	r.s.NoTurnScreen = true
	r.s.SetTurn(&turnSink{})
	c := r.dial()
	res, err := c.PutTurnShader(ctx(t), "ring", "vec4 shade(vec2 p) { return vec4(0.0); }", nil)
	if err != nil || res.Draws != addonapi.TurnDrawsFrames {
		t.Fatalf("%+v %v", res, err)
	}
	if err := c.Call(ctx(t), addonapi.OpTurnShader, addonapi.TurnShader{Name: "ring", Source: "vec4 shade(vec2 p) { while (true) {} }"}, nil); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a bad source on a device with no screen: %v", err)
	}
	r.s.mu.Lock()
	kept := len(r.s.addons["meals"].turn.shaders)
	r.s.mu.Unlock()
	if kept != 0 {
		t.Errorf("%d shaders kept on a device with no screen", kept)
	}
	ring := []string{"ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000", "ff0000"}
	p := addonapi.TurnPack{Place: addonapi.TurnAbove,
		Phases: map[string]addonapi.TurnPhase{addonapi.TurnListening: {Frames: []string{"a"}, FPS: 1, Shader: &addonapi.TurnShaderRef{Name: "ring"}}},
		Ring:   map[string]addonapi.TurnRing{addonapi.TurnListening: {Frames: [][]string{ring}, FPS: 1}}}
	if err := c.SetTurnPack(ctx(t), p); err != nil {
		t.Errorf("a pack naming a shader on a device with no screen: %v", err)
	}
}

// A program that reads dock or fade is given two params fewer, whichever of the program and the pack comes last.
func TestTurnShaderDockParams(t *testing.T) {
	pack := func(n int) addonapi.TurnPack {
		return addonapi.TurnPack{Place: addonapi.TurnAbove, Phases: map[string]addonapi.TurnPhase{
			addonapi.TurnListening: {Frames: []string{"a"}, FPS: 1, Shader: &addonapi.TurnShaderRef{Name: "ring", Params: make([]float64, n)}},
		}}
	}
	const docks = "vec4 shade(vec2 p) { return vec4(dock * fade); }\n"
	const plain = "vec4 shade(vec2 p) { return vec4(level); }\n"
	r := newRig(t, everything)
	r.s.SetTurn(&shaderSink{})
	c := r.dial()
	putFrames(t, c, 50, "a")
	put := func(src string) error { _, err := c.PutTurnShader(ctx(t), "ring", src, nil); return err }
	if err := put(docks); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTurnPack(ctx(t), pack(addonapi.MaxDockShaderParams)); err != nil {
		t.Errorf("%d params: %v", addonapi.MaxDockShaderParams, err)
	}
	if err := c.SetTurnPack(ctx(t), pack(addonapi.MaxTurnShaderParams)); code(err) != addonapi.CodeBadRequest {
		t.Errorf("%d params: %v", addonapi.MaxTurnShaderParams, err)
	}
	if err := put(plain); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTurnPack(ctx(t), pack(addonapi.MaxTurnShaderParams)); err != nil {
		t.Errorf("a program that does not dock: %v", err)
	}
	if err := put(docks); code(err) != addonapi.CodeBadRequest {
		t.Errorf("a docking program under a pack with every param: %v", err)
	}
}
