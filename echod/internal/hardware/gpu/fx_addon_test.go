//go:build linux

package gpu_test

import (
	"errors"
	"image"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

const addonShade = "vec4 shade(vec2 p) { return vec4(0.0); }\n"

// look is an add-on's look on the 8x4 canvas the tests open: nothing to draw but a program of its own, a
// rectangle that the canvas holds, and a first number of each kind that says which frame it is.
func look(n float64) *gpu.AddonLook {
	a := &gpu.AddonLook{
		Program: gpu.FxProgram{Slot: gpu.AddonSlot0, Kind: gpu.FxAddon, Src: addonShade},
		Rect:    image.Rect(1, 1, 7, 3),
		Time:    n, Level: 0.5, Phase: 2, Fade: 0.75, SinceBeat: 3, SinceFlash: 4,
	}
	a.Bands[0], a.Bands[gpu.AddonBands-1] = n, 0.25
	a.Params[0], a.Params[gpu.AddonParams-1] = n, -2
	return a
}

func openAddonDisplay(t *testing.T, cfg gputest.Config) (*gputest.Log, *gpu.Display) {
	t.Helper()
	cfg.Panel = "4x8"
	log := gputest.Use(t, cfg)
	d, _, err := gpu.OpenDisplay(8, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return log, d
}

// What the helper is asked, field by field, and what it already has is not sent again.
func TestFxAddonPresentEncodesTheRequest(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{})
	a := look(0.25)
	a.Textures = []gpu.FxTexture{{Slot: gpu.AddonTex0, W: 2, H: 2, Smooth: true, Pix: make([]byte, 16), Gen: 1}}
	a.Every, a.For = 40*time.Millisecond, 200*time.Millisecond
	got, err := d.FxAddonPresent(nil, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Every != 40*time.Millisecond || got.For != 200*time.Millisecond {
		t.Errorf("drawn with %+v, want the helper's answer of 40 ms and 200 ms", got)
	}
	if p := log.Ops("fxprogram"); len(p) != 1 || !strings.Contains(p[0], "slot=12 kind=3 bytes=") {
		t.Errorf("programs: %q", p)
	}
	if p := log.Ops("fxtexture"); len(p) != 1 || !strings.Contains(p[0], "slot=6 2x2 smooth=1 fd=true") {
		t.Errorf("textures: %q", p)
	}
	want := "program=12 rect=1,1,7,3 kept=false every=40 for=200 reads=64 fd=true time=0.25 level=0.5 phase=2 fade=0.75 beat=3 flash=4 b0=0.25 b17=0.25 p0=0.25 p15=-2"
	if p := log.Ops("fxaddon"); len(p) != 1 || !strings.Contains(p[0], want) {
		t.Errorf("looks: %q, want %q", p, want)
	}

	// The next frame: the same program, picture and buffer, only the numbers new.
	a = look(0.5)
	a.Textures = []gpu.FxTexture{{Slot: gpu.AddonTex0, W: 2, H: 2, Smooth: true, Pix: make([]byte, 16), Gen: 1}}
	a.Kept = true
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 1 {
		t.Errorf("%d programs after a second frame, want the same one", n)
	}
	if n := len(log.Ops("fxtexture")); n != 1 {
		t.Errorf("%d textures after a second frame, want the one", n)
	}
	want = "program=12 rect=1,1,7,3 kept=true every=0 for=0 reads=64 fd=false time=0.5 level=0.5 phase=2 fade=0.75 beat=3 flash=4 b0=0.5 b17=0.25 p0=0.5 p15=-2"
	if p := log.Ops("fxaddon"); len(p) != 2 || !strings.Contains(p[1], want) {
		t.Errorf("looks: %q, want the buffer the helper has, with %q", p, want)
	}

	// Another source in the slot is compiled again.
	a = look(0.5)
	a.Program.Src += "// another\n"
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 2 {
		t.Errorf("%d programs after the source changed, want it given again", n)
	}
}

// The helper holds every and for to its limits and says what it drew with; this passes that on.
func TestFxAddonPresentReportsWhatTheHelperClamped(t *testing.T) {
	_, d := openAddonDisplay(t, gputest.Config{})
	for _, c := range []struct{ every, dur, wantEvery, wantFor time.Duration }{
		{5 * time.Millisecond, 10 * time.Second, gpu.AddonEveryMin, gpu.AddonForMax},
		{100 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 50 * time.Millisecond},
		{0, 10 * time.Second, 0, 0},
	} {
		a := look(0)
		a.Every, a.For = c.every, c.dur
		got, err := d.FxAddonPresent(nil, a)
		if err != nil {
			t.Fatal(err)
		}
		if got.Every != c.wantEvery || got.For != c.wantFor {
			t.Errorf("every %v for %v: drawn with %+v, want %v and %v", c.every, c.dur, got, c.wantEvery, c.wantFor)
		}
	}
}

// What the helper would refuse is refused here, before a request is made.
func TestFxAddonPresentChecksWhatItIsGiven(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{})
	pix := func(w, h int) []byte { return make([]byte, w*h*4) }
	for name, mod := range map[string]func(*gpu.AddonLook){
		"a frame program":      func(a *gpu.AddonLook) { a.Program.Kind = gpu.FxFrame },
		"an items program":     func(a *gpu.AddonLook) { a.Program.Kind = gpu.FxItems },
		"slot 11":              func(a *gpu.AddonLook) { a.Program.Slot = gpu.AddonSlot0 - 1 },
		"slot 16":              func(a *gpu.AddonLook) { a.Program.Slot = 16 },
		"no source":            func(a *gpu.AddonLook) { a.Program.Src = "" },
		"a source of 8193":     func(a *gpu.AddonLook) { a.Program.Src = strings.Repeat(" ", gpu.AddonSrcMax+1) },
		"an empty rectangle":   func(a *gpu.AddonLook) { a.Rect = image.Rect(2, 2, 2, 3) },
		"past the canvas":      func(a *gpu.AddonLook) { a.Rect = image.Rect(1, 1, 9, 3) },
		"above the canvas":     func(a *gpu.AddonLook) { a.Rect = image.Rect(1, -1, 3, 3) },
		"a picture in slot 5":  func(a *gpu.AddonLook) { a.Textures = []gpu.FxTexture{{Slot: 5, W: 1, H: 1, Pix: pix(1, 1)}} },
		"a picture in slot 10": func(a *gpu.AddonLook) { a.Textures = []gpu.FxTexture{{Slot: 10, W: 1, H: 1, Pix: pix(1, 1)}} },
		"a picture twice": func(a *gpu.AddonLook) {
			a.Textures = []gpu.FxTexture{{Slot: 6, W: 1, H: 1, Pix: pix(1, 1)}, {Slot: 6, W: 1, H: 1, Pix: pix(1, 1)}}
		},
		"five pictures": func(a *gpu.AddonLook) { a.Textures = make([]gpu.FxTexture, 5) },
		"a picture 1025 wide": func(a *gpu.AddonLook) {
			a.Textures = []gpu.FxTexture{{Slot: 6, W: 1025, H: 1, Pix: pix(1025, 1)}}
		},
		"pictures past 6 MiB": func(a *gpu.AddonLook) {
			for i := range 4 {
				a.Textures = append(a.Textures, gpu.FxTexture{Slot: gpu.AddonTex0 + i, W: 1024, H: 400, Pix: pix(1024, 400)})
			}
		},
		"phase 5":         func(a *gpu.AddonLook) { a.Phase = 5 },
		"phase -1":        func(a *gpu.AddonLook) { a.Phase = -1 },
		"NaN time":        func(a *gpu.AddonLook) { a.Time = math.NaN() },
		"time over":       func(a *gpu.AddonLook) { a.Time = 3601 },
		"Inf level":       func(a *gpu.AddonLook) { a.Level = math.Inf(1) },
		"fade 2":          func(a *gpu.AddonLook) { a.Fade = 2 },
		"a negative beat": func(a *gpu.AddonLook) { a.SinceBeat = -1 },
		"NaN band":        func(a *gpu.AddonLook) { a.Bands[7] = math.NaN() },
		"a band over 1":   func(a *gpu.AddonLook) { a.Bands[17] = 1.01 },
		"a param over":    func(a *gpu.AddonLook) { a.Params[3] = 1001 },
		"an Inf param":    func(a *gpu.AddonLook) { a.Params[15] = math.Inf(-1) },
		"a negative every": func(a *gpu.AddonLook) {
			a.Every = -time.Millisecond
		},
		"a negative for": func(a *gpu.AddonLook) { a.For = -time.Millisecond },
	} {
		a := look(0)
		mod(a)
		if _, err := d.FxAddonPresent(nil, a); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if _, err := d.FxAddonPresent(nil, nil); err == nil {
		t.Error("none was taken")
	}
	if n := len(log.Ops("fxaddon")) + len(log.Ops("fxprogram")) + len(log.Ops("fxtexture")); n != 0 {
		t.Errorf("%d requests reached the helper, want none", n)
	}
	// And a look at the limits is taken.
	a := look(0)
	a.Rect = image.Rect(0, 0, 8, 4)
	a.Time, a.SinceBeat, a.SinceFlash, a.Level, a.Fade = gpu.AddonAgeMax, gpu.AddonAgeMax, 0, 1, 0
	for i := range a.Bands {
		a.Bands[i] = 1
	}
	for i := range a.Params {
		a.Params[i] = -gpu.AddonParam
	}
	a.Params[1] = gpu.AddonParam
	a.Program.Slot = gpu.AddonSlot0 + gpu.AddonSlots - 1
	a.Program.Src = strings.Repeat(" ", gpu.AddonSrcMax)
	a.Textures = []gpu.FxTexture{{Slot: 6, W: 1024, H: 1024, Pix: pix(1024, 1024)}, {Slot: 9, W: 1024, H: 512, Pix: pix(1024, 512)}}
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Errorf("a look at every limit: %v", err)
	}
	if p := log.Ops("fxaddon"); len(p) != 1 || !strings.Contains(p[0], "program=15 rect=0,0,8,4") || !strings.Contains(p[0], "p0=-1000") {
		t.Errorf("looks: %q", p)
	}
}

// A helper that was started again knows nothing: the program, the pictures and the numbers go to it again.
func TestFxAddonPresentAfterANewHelperGivesItAllAgain(t *testing.T) {
	noRetryWait(t)
	log, d := openAddonDisplay(t, gputest.Config{})
	a := look(1)
	a.Textures = []gpu.FxTexture{{Slot: gpu.AddonTex0, W: 2, H: 2, Pix: make([]byte, 16), Gen: 1}}
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Fatal(err)
	}
	d.Release(errors.New("test"))
	if err := d.Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 2 {
		t.Errorf("%d programs given in all, want one to each helper", n)
	}
	if n := len(log.Ops("fxtexture")); n != 2 {
		t.Errorf("%d pictures given in all, want one to each helper", n)
	}
	if p := log.Ops("fxaddon"); len(p) != 2 || !strings.Contains(p[1], "fd=true") {
		t.Errorf("looks: %q, want the numbers' buffer given to the new helper", p)
	}
}

// The helper's refusal of a look, or of a program (its compiler's), says why and leaves it running for a
// plain present.
func TestFxAddonRefusalKeepsTheHelper(t *testing.T) {
	for name, cfg := range map[string]gputest.Config{
		"the look":    {RefuseAddon: syscall.EINVAL},
		"the program": {RefuseFx: syscall.EINVAL},
	} {
		t.Run(name, func(t *testing.T) {
			log, d := openAddonDisplay(t, cfg)
			_, err := d.FxAddonPresent(nil, look(0))
			var st *gpu.StatusError
			if !errors.As(err, &st) || !errors.Is(err, syscall.EINVAL) {
				t.Fatalf("FxAddonPresent: %v, want the helper's EINVAL", err)
			}
			if name == "the program" && !strings.Contains(err.Error(), "fake compiler complaint") {
				t.Errorf("FxAddonPresent: %v, want what the compiler said", err)
			}
			if err := d.Present(nil); err != nil {
				t.Fatalf("a plain present after the refusal: %v", err)
			}
			if n := len(log.Ops("hello")); n != 1 {
				t.Errorf("%d helpers started, want 1", n)
			}
		})
	}
}

// A kept canvas is said to the helper, which copies one it has not got itself.
func TestFxAddonPresentSaysTheCanvasIsKept(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{})
	a := look(0)
	a.Kept = true
	if _, err := d.FxAddonPresent(nil, a); err != nil {
		t.Fatal(err)
	}
	if p := log.Ops("fxaddon"); len(p) != 1 || !strings.Contains(p[0], "kept=true") {
		t.Errorf("looks: %q", p)
	}
}

// What this side and the helper's C each say a limit is is one number, and what the add-on API lets an
// add-on send is what the helper takes.
func TestAddonLimitsAgreeEverywhere(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "gpu", "techo5-gpu.c"))
	if err != nil {
		t.Skipf("the helper's source is not here: %v", err)
	}
	def := regexp.MustCompile(`(?m)^#define\s+(ADDON_\w+|FX_PROGRAMS)\s+(\(?\s*\d+(?:\s*<<\s*\d+)?\s*\)?)`)
	c := map[string]int{}
	for _, m := range def.FindAllStringSubmatch(string(src), -1) {
		expr := strings.Trim(m[2], "() ")
		n, shift, _ := strings.Cut(expr, "<<")
		v, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			t.Fatalf("%s: %v", m[0], err)
		}
		if shift != "" {
			s, _ := strconv.Atoi(strings.TrimSpace(shift))
			v <<= s
		}
		c[m[1]] = v
	}
	for name, want := range map[string]int{
		"ADDON_SLOT0":     gpu.AddonSlot0,
		"ADDON_TEX0":      gpu.AddonTex0,
		"ADDON_TEXS":      gpu.AddonTexs,
		"ADDON_SRC_MAX":   gpu.AddonSrcMax,
		"ADDON_SIDE_MAX":  gpu.AddonSideMax,
		"ADDON_TEX_SIDE":  gpu.AddonTexSide,
		"ADDON_TEX_BYTES": gpu.AddonTexBytes,
		"ADDON_EVERY_MIN": int(gpu.AddonEveryMin / time.Millisecond),
		"ADDON_FOR_MAX":   int(gpu.AddonForMax / time.Millisecond),
		"ADDON_BANDS":     gpu.AddonBands,
		"ADDON_PARAMS":    gpu.AddonParams,
		"ADDON_AGE_MAX":   gpu.AddonAgeMax,
		"FX_PROGRAMS":     gpu.AddonSlot0 + gpu.AddonSlots,
	} {
		if got, ok := c[name]; !ok {
			t.Errorf("%s is not defined in the helper's source", name)
		} else if got != want {
			t.Errorf("%s is %d in the helper and %d here", name, got, want)
		}
	}
	// The numbers' buffer, in floats (struct addon_in): 8, the bands and two more, the params.
	if got, want := 8+c["ADDON_BANDS"]+2+c["ADDON_PARAMS"], 44; got != want {
		t.Errorf("struct addon_in holds %d floats, this side writes %d", got, want)
	}
	if !regexp.MustCompile(`OP_FX_ADDON = 16,`).Match(src) {
		t.Error("OP_FX_ADDON is not 16 in the helper's source")
	}

	// The add-on API's limits are the helper's, or inside them.
	for name, pair := range map[string][2]int{
		"params":          {addonapi.MaxTurnShaderParams, gpu.AddonParams},
		"bands":           {addonapi.TurnShaderBands, gpu.AddonBands},
		"source":          {addonapi.MaxShaderSource, gpu.AddonSrcMax},
		"pictures":        {addonapi.MaxShaderTextures, gpu.AddonTexs},
		"picture budget":  {addonapi.MaxShaderTextureBudget, gpu.AddonTexBytes},
		"the age's stop":  {addonapi.TurnShaderAgeMax, gpu.AddonAgeMax},
		"a param's range": {addonapi.MaxTurnShaderParam, gpu.AddonParam},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s: the add-on API says %d, the helper %d", name, pair[0], pair[1])
		}
	}
	if addonapi.MaxTurnShaders > gpu.AddonSlots {
		t.Errorf("an add-on may put %d shaders, the helper has %d slots for them", addonapi.MaxTurnShaders, gpu.AddonSlots)
	}
}

// builtinAnimFile is whether path is one of the files that give the helper the pages' built-in animations
// (feature/display page_anim*.go and the screen's surfaces), which are not an add-on's shaders.
func builtinAnimFile(path string) bool {
	for _, own := range []string{"/internal/feature/display/page_anim.go", "/internal/feature/display/page_anim_look.go",
		"/internal/hardware/screen/screen_surfaces.go", "/internal/hardware/screen/overlay_panel.go"} {
		if strings.HasSuffix(filepath.ToSlash(path), own) {
			return true
		}
	}
	return false
}

// Nothing in the daemon loads an add-on's source into the helper or into a check of it: until the parts that
// guard against a slow program (the lock file, the marker for a helper that died, the heat brake, the fall
// back on frames) are there, FxAddonPresent and CheckShader have no caller outside this package's tests, but
// the guard's (feature/shaderguard, which runs the check). When a step gives one, this is where it is decided
// on, in the same change.
func TestNothingGivesAnAddonShaderToTheHelperYet(t *testing.T) {
	root := filepath.Join("..", "..", "..") // echod/
	self, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"FxAddonPresent", "gpu.FxAddon", "gpu.AddonLook", "opFxAddon", "gpu.CheckShader"}
	var seen int
	err = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if abs, _ := filepath.Abs(path); e.IsDir() && abs == self {
			return filepath.SkipDir
		}
		if e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		seen++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// The guard (feature/shaderguard) is the one place that runs a check: it holds the lock file, the marker, the
		// rate and the verdicts. Nothing calls the guard yet; the display that does is the step after it.
		guard := strings.Contains(filepath.ToSlash(path), "/internal/feature/shaderguard/")
		for _, w := range words {
			if guard && w == "gpu.CheckShader" {
				continue
			}
			// The built-in animations of the pages (feature/display page_anim*.go, named by the skin pack) and
			// the screen's surfaces are the step that gives the helper shaders, through the guard (Register, May,
			// Drew, Unload). They are not an add-on's: the format stays closed to add-ons.
			if (w == "gpu.AddonLook" || w == "gpu.FxAddon") && builtinAnimFile(path) {
				continue
			}
			if strings.Contains(string(b), w) {
				t.Errorf("%s uses %q: an add-on's shader would reach the helper (see this test)", path, w)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Errorf("only %d Go files were looked at: is the tree where this test thinks it is?", seen)
	}
	// And what the add-ons are told stays "frames": there is nothing that says "gpu" for a program.
	if addonapi.TurnDrawsFrames != "frames" {
		t.Error("TurnDrawsFrames changed")
	}
}
