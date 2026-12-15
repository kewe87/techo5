//go:build !dot && !spot

package display

import (
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// Every animation a pack may name has a shader, and every shader is one a pack may name.
func TestPageAnimShadersAreTheNamedOnes(t *testing.T) {
	entries, err := pageAnimFiles.ReadDir("pageanim")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for _, e := range entries {
		files[strings.TrimSuffix(e.Name(), ".glsl")] = true
	}
	for _, n := range skinpack.Anims {
		if !files[n] || pageAnimSource(n) == "" {
			t.Errorf("the animation %q has no shader", n)
		}
		delete(files, n)
	}
	for n := range files {
		t.Errorf("the shader %q is no animation a pack may name", n)
	}
}

// The built-in shaders pass the Go checker an add-on's shader goes through, with no allowance, and keep to
// the cost the check allows; the real helper's own check is run against them by the shots test.
func TestPageAnimShadersPassTheChecker(t *testing.T) {
	for _, n := range skinpack.Anims {
		src := pageAnimSource(n)
		if strings.Contains(src, "\r") {
			t.Errorf("%s: carriage returns in the source", n)
		}
		c, err := addonapi.ValidTurnShader(src)
		if err != nil {
			t.Errorf("%s: %v", n, err)
			continue
		}
		t.Logf("%s: %d bytes, cost %d of %d, loops %d of %d, %d tokens of %d", n, len(src), c.Total, addonapi.MaxShaderCost,
			c.Loops, addonapi.MaxShaderLoopWeight, c.Tokens, addonapi.MaxShaderTokens)
		if c.Samplers != 0 {
			t.Errorf("%s reads %d pictures: it is given none", n, c.Samplers)
		}
	}
}
