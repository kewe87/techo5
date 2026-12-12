package wake

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// The wake word the edition presets (config.EditionPreset) is one the image carries, so a new device
// is not left to the fallback of another word: its model is in the pins tools/fetch-inputs.py fetches
// and in shipped.
func TestTheEditionsWakeWordIsInTheImage(t *testing.T) {
	look, ok := config.EditionPreset()
	if !ok {
		t.Skip("this build presets nothing")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "fetch-inputs.py"))
	if err != nil {
		t.Skipf("tools/fetch-inputs.py: %v", err)
	}
	m := regexp.MustCompile(`'` + regexp.QuoteMeta(look.WakeID) + `\.tflite':\s*'([0-9a-f]{64})'`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("%s is not among the models tools/fetch-inputs.py puts in the image", look.WakeID)
	}
	if !shipped[string(m[1])] {
		t.Errorf("%s (%s) is not in shipped", look.WakeID, m[1])
	}
	if !regexp.MustCompile(`MODELS\s*=\s*\([^)]*'` + regexp.QuoteMeta(look.WakeID) + `'`).Match(src) {
		t.Errorf("%s is not in MODELS, so the image does not carry it", look.WakeID)
	}
}
