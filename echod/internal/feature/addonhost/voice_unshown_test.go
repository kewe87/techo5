package addonhost

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// An add-on hears of a turn when the screen shows it, not while its wake word is being checked.
func TestAnUnshownTurnIsNotPassedOn(t *testing.T) {
	r, _, _ := answerRig(t, addonapi.CapVoiceEvents, addonapi.CapAnswerEntities)

	r.h.voiceChanged(voice.State{Phase: addonapi.VoiceListening, Unshown: true})
	if r.h.answers.phase != "" || r.h.answers.turns != 0 {
		t.Fatalf("phase=%q turns=%d, want nothing heard", r.h.answers.phase, r.h.answers.turns)
	}
	r.h.voiceChanged(voice.State{Phase: addonapi.VoiceListening})
	if r.h.answers.phase != addonapi.VoiceListening || r.h.answers.turns != 1 {
		t.Fatalf("phase=%q turns=%d, want the shown turn", r.h.answers.phase, r.h.answers.turns)
	}
}
