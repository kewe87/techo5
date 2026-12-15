package addonhost

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi/serve"
)

type plainScreen struct{}

func (plainScreen) TurnChanged(string) {}

type gpuScreen struct{ plainScreen }

func (gpuScreen) TurnShaderPut(_, _ string, _ addonapi.Cost) string { return addonapi.TurnDrawsGPU }

// A program put is answered with what the display would draw it with, and with "frames" where there is no
// display or one that draws no programs (a Spot, a Dot).
func TestTheHostAnswersForAShaderAsTheDisplayDoes(t *testing.T) {
	for _, c := range []struct {
		name string
		side TurnSink
		want string
	}{
		{"none", nil, addonapi.TurnDrawsFrames},
		{"frames only", plainScreen{}, addonapi.TurnDrawsFrames},
		{"programs", gpuScreen{}, addonapi.TurnDrawsGPU},
	} {
		var side serve.Turn = turnFanout{&Host{turnScreen: c.side}}
		ts, ok := side.(serve.TurnShaders)
		if !ok {
			t.Fatal("the host's turn side takes no shaders")
		}
		if got := ts.TurnShaderPut("a", "ring", addonapi.Cost{}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
