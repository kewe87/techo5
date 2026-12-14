//go:build linux

package gpu

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestOpNumbersAreTheHelpers holds every request number here to the helper's enum (tools/gpu/techo5-gpu.c),
// and each number to one request: the video's (16 to 19) and the effects' (11 to 15, 20, 21) were made apart
// and a number given twice would show only as a helper doing the wrong thing.
func TestOpNumbersAreTheHelpers(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "gpu", "techo5-gpu.c"))
	if err != nil {
		t.Skipf("the helper's source is not here: %v", err)
	}
	c := map[string]int{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(OP_[A-Z0-9_]+)\s*=\s*(\d+),`).FindAllStringSubmatch(string(src), -1) {
		n, _ := strconv.Atoi(m[2])
		if other, dup := c[m[1]]; dup {
			t.Errorf("%s is defined twice in the helper (%d, %d)", m[1], other, n)
		}
		c[m[1]] = n
	}
	here := map[string]int{
		"OP_HELLO": opHello, "OP_DISPLAY_OPEN": opDisplayOpen, "OP_PRESENT": opPresent,
		"OP_PRESENT_FRAME": opPresentFrame, "OP_DEVELOP": opDevelop, "OP_BLANK": opBlank, "OP_COLOR": opColor,
		"OP_LIFT": opLift, "OP_SYNC": opSync,
		"OP_FX_PROGRAM": opFxProgram, "OP_FX_TEXTURE": opFxTexture, "OP_FX_PRESENT": opFxPresent,
		"OP_FX_ITEMS": opFxItems, "OP_FX_ADDON": opFxAddon, "OP_FX_SURFACE": opFxSurface,
		"OP_PRESENT_MM21": opPresentMM21, "OP_MM21_CHECK": opMM21Check, "OP_PRESENT_NV12": opPresentNV12,
		"OP_NV12_CHECK": opNV12Check,
	}
	named := map[int]string{}
	for name, n := range here {
		if got, ok := c[name]; !ok {
			t.Errorf("%s is not in the helper's enum", name)
		} else if got != n {
			t.Errorf("%s is %d in the helper and %d here", name, got, n)
		}
		if other, dup := named[n]; dup {
			t.Errorf("request number %d is both %s and %s", n, other, name)
		}
		named[n] = name
	}
	byNum := map[int]string{}
	for name, n := range c {
		if other, dup := byNum[n]; dup {
			t.Errorf("the helper gives %d to both %s and %s", n, other, name)
		}
		byNum[n] = name
	}
}
