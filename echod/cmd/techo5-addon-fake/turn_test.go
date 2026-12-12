package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// noisePNG is a frame that does not compress, so it passes the 64 KB of an ordinary message.
func noisePNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(r.IntN(256))
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A turn look goes over the socket as a device takes it: a frame past 64 KB, then the pack.
func TestTheFakeTakesATurnLook(t *testing.T) {
	c, _, out, _ := fakeWith(t, `"turn.style"`, "show")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	big := noisePNG(t, 200)
	if len(big) <= addonapi.MaxMessage {
		t.Fatalf("the frame is only %d bytes", len(big))
	}
	if _, err := c.PutTurnFrame(ctx, "glow", big); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutTurnFrame(ctx, "dim", noisePNG(t, 20)); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTurnPack(ctx, addonapi.TurnPack{Place: addonapi.TurnAbove, Phases: map[string]addonapi.TurnPhase{
		addonapi.TurnListening: {Frames: []string{"glow", "dim"}, FPS: 4},
	}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "the turn look is set: above, 2 frames")
	// The same look over the Rainbow turn screen, and one a device would refuse.
	shade := 0.8
	if err := c.SetTurnPack(ctx, addonapi.TurnPack{Place: addonapi.TurnBeside, Over: addonapi.TurnOverRainbow, Shade: &shade,
		Phases: map[string]addonapi.TurnPhase{addonapi.TurnListening: {Frames: []string{"glow"}, FPS: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "the turn look is set: beside over rainbow, 1 frames")
	if err := c.SetTurnPack(ctx, addonapi.TurnPack{Place: addonapi.TurnAbove, Over: "Rain bow",
		Phases: map[string]addonapi.TurnPhase{addonapi.TurnListening: {Frames: []string{"glow"}, FPS: 1}},
	}); err == nil {
		t.Error("a look over something misspelt was taken")
	}
	if err := c.ClearTurnPack(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "the turn look is gone")
}

// A Dot takes frames and lets them go, and keeps a look's ring.
func TestTheFakeDotKeepsTheRing(t *testing.T) {
	c, _, out, _ := fakeWith(t, `"turn.style"`, "dot")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.PutTurnFrame(ctx, "glow", noisePNG(t, 20)); err != nil {
		t.Fatalf("a turn frame on a Dot: %v", err)
	}
	ring := []string{"4fc3f7", "000000", "000000", "000000", "000000", "000000", "000000", "000000", "000000", "000000", "000000", "000000"}
	if err := c.SetTurnPack(ctx, addonapi.TurnPack{Place: addonapi.TurnAbove,
		Phases: map[string]addonapi.TurnPhase{addonapi.TurnListening: {Frames: []string{"glow"}, FPS: 1}},
		Ring:   map[string]addonapi.TurnRing{addonapi.TurnListening: {Frames: [][]string{ring}, FPS: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "the ring look is set: listening 1 frames at 4 a second, thinking (borrowed)")
}

// A shader is checked as a device checks it, logged with its cost, and answered "frames": the fake has no
// GPU, so the look's frames are what it draws. A source a device would refuse is refused here, with its
// lines.
func TestTheFakeChecksAShader(t *testing.T) {
	c, _, out, _ := fakeWith(t, `"turn.style","turn.shader"`, "show")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.PutTurnFrame(ctx, "glow", noisePNG(t, 20)); err != nil {
		t.Fatal(err)
	}
	const ring = "vec4 shade(vec2 p) {\n  float r = length(p - 0.5 * size) / (0.5 * size.x);\n  float a = smoothstep(0.1, 0.0, abs(r - 0.7));\n  return vec4(texture2D(t0, p / size).rgb * a, a) * prm0.y;\n}\n"
	res, err := c.PutTurnShader(ctx, "ring", ring, []string{"glow"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Draws != addonapi.TurnDrawsFrames || res.Budget != addonapi.MaxShaderCost || res.Cost != 25 {
		t.Errorf("the answer %+v", res)
	}
	waitFor(t, out, `shader "ring" checked (cost 25 of 2000); this fake has no GPU: frames are shown`)
	if err := c.SetTurnPack(ctx, addonapi.TurnPack{Place: addonapi.TurnAbove, Phases: map[string]addonapi.TurnPhase{
		addonapi.TurnListening: {Frames: []string{"glow"}, FPS: 4, Shader: &addonapi.TurnShaderRef{Name: "ring", Params: []float64{0.2, 0.9}}},
	}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "the turn look is set: above, 1 frames")
	waitFor(t, out, "the turn look names the shaders ring; this fake draws the phases' frames in their place")

	err = c.Call(ctx, addonapi.OpTurnShader, addonapi.TurnShader{Name: "bad", Source: "vec4 shade(vec2 p) {\n  while (true) { }\n  return vec4(0.0);\n}\n"}, nil)
	if addonapi.CodeOf(err) != addonapi.CodeBadRequest || !strings.Contains(err.Error(), `line 2: "while" is not allowed`) {
		t.Errorf("a shader with a while: %v", err)
	}
	waitFor(t, out, "request turn.shader")
}

// An add-on without turn.shader is refused the op, as it is on a device.
func TestTheFakeRefusesAShaderWithoutItsCapability(t *testing.T) {
	c, _, _, _ := fakeWith(t, `"turn.style"`, "show")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.PutTurnShader(ctx, "ring", "vec4 shade(vec2 p) { return vec4(0.0); }", nil); addonapi.CodeOf(err) != addonapi.CodeDenied {
		t.Errorf("a shader without turn.shader: %v", err)
	}
}

// turn.shader needs turn.style: a manifest with the one and not the other is refused, as a device's is.
func TestTheFakeRefusesAShaderManifestWithoutTurnStyle(t *testing.T) {
	if _, _, err := parseFakeManifest([]byte(`{"id":"meals","version":"0.1.0","command":["meals"],"ports":[],"root":false,"memory_mb":10,"api":1,"capabilities":["turn.shader"]}`)); err == nil ||
		!strings.Contains(err.Error(), "needs turn.style") {
		t.Errorf("turn.shader alone: %v", err)
	}
}
