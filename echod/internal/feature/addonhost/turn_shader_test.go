package addonhost

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi/serve"
)

// The device's turn side does not tell the add-on server that it draws a shader (serve.TurnShaders): so
// every turn.shader is answered "draws": "frames", whatever the display or the graphics helper can do. A
// later step that draws shaders on a device changes this on purpose, together with the guard and the
// measurement it needs (see hardware/gpu's TestNothingGivesAnAddonShaderToTheHelperYet).
func TestTheHostAnswersFramesForEveryShader(t *testing.T) {
	var side serve.Turn = turnFanout{}
	if _, ok := side.(serve.TurnShaders); ok {
		t.Error("the host's turn side takes shaders: add-ons would be told they are drawn on the GPU")
	}
}
