package serve

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

func answerRig(t *testing.T, caps ...string) (*rig, *addonapi.Client) {
	t.Helper()
	r := newRig(t, func(dir string) Grant {
		g := everything(dir)
		g.Caps = caps
		return g
	})
	r.freeze()
	r.s.SetScreen(&sink{})
	c := r.dial()
	if err := c.SetScene(ctx(t), addonapi.OnPage, page); err != nil {
		t.Fatal(err)
	}
	return r, c
}

// An answer lets an add-on told of it bring its page up once, and never hold the screen.
func TestAnAnswerOpensThePage(t *testing.T) {
	r, c := answerRig(t, addonapi.CapScreen, addonapi.CapScreenHold, addonapi.CapVoiceEvents, addonapi.CapAnswerEntities)
	if err := c.OpenScreen(ctx(t)); code(err) != addonapi.CodeBusy {
		t.Fatalf("before any answer: %v", err)
	}
	if !r.s.AnswerWanted() {
		t.Fatal("nobody wants answers")
	}
	a := addonapi.AnswerEntities{Ask: 1, Entities: []string{"light.example"}, Seconds: 20}
	r.s.Answer(a)
	if err := c.HoldScreen(ctx(t)); code(err) != addonapi.CodeBusy {
		t.Errorf("hold after an answer: %v", err)
	}
	if err := c.OpenScreen(ctx(t)); err != nil {
		t.Errorf("open after an answer: %v", err)
	}
	if err := c.OpenScreen(ctx(t)); code(err) != addonapi.CodeBusy {
		t.Errorf("a second open: %v", err)
	}
	r.s.Answer(a)
	r.advance(addonapi.ScreenOpenWindow + time.Second)
	if err := c.OpenScreen(ctx(t)); code(err) != addonapi.CodeBusy {
		t.Errorf("long after: %v", err)
	}
	// One that came in a turn is good until the turn is over, and a moment after.
	r.s.Voice(addonapi.VoiceEvent{State: addonapi.VoiceThinking})
	a.Voice = true
	r.s.Answer(a)
	r.advance(2 * addonapi.ScreenOpenWindow)
	if err := c.OpenScreen(ctx(t)); err != nil {
		t.Errorf("later in the turn: %v", err)
	}
}

// An add-on without the capability, or with it and not the voice events, is told nothing and may open
// nothing.
func TestAnswersNeedTheirCapabilities(t *testing.T) {
	for _, caps := range [][]string{{addonapi.CapScreen, addonapi.CapVoiceEvents}, {addonapi.CapScreen, addonapi.CapAnswerEntities}} {
		r, c := answerRig(t, caps...)
		if r.s.AnswerWanted() {
			t.Errorf("%v: wanted", caps)
		}
		r.s.Answer(addonapi.AnswerEntities{Ask: 1, Entities: []string{"light.example"}})
		if err := c.OpenScreen(ctx(t)); code(err) != addonapi.CodeBusy {
			t.Errorf("%v: open: %v", caps, err)
		}
		r.s.Close("meals")
	}
}
