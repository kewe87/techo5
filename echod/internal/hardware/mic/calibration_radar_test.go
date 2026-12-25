//go:build dot && !donut && !cannoli

package mic

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// The Echo Dot 2nd gen runs this build too and is left as it was.
func TestBoardCalibrationIsTheEcho2ndGensOnly(t *testing.T) {
	if layout.Radar() {
		t.Skip("running on an Echo 2nd gen")
	}
	if got := boardCalibration(); got != nil {
		t.Errorf("gains %v on an Echo Dot 2nd gen", got)
	}
}
