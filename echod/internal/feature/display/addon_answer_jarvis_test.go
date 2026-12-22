//go:build !dot && !spot

package display

import (
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/firstrun"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// An answer's page has the screen to itself only under a turn screen that takes the screen. A look laid
// over the page, the Jarvis ring and a look that docks stay over or beside it as over any add-on page,
// words and all, and a new request leaves the page where it was.
func TestAddonAnswerPageTurnScreens(t *testing.T) {
	builtIn := func(style string) func(t *testing.T) {
		return func(t *testing.T) {
			useConfig(t, filepath.Join(t.TempDir(), "state.json"))
			t.Cleanup(func() { _ = config.Set().Screen().TurnStyle("") })
			if err := config.Set().Screen().TurnStyle(style); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name  string
		use   func(t *testing.T)
		alone bool // the page has the screen: the turn's light and nothing else over it
	}{
		{"a look over the page", func(t *testing.T) { overHost(t, addonapi.TurnBeside, addonapi.TurnOverCaptions, nil) }, false},
		{"Jarvis", builtIn("jarvis"), false},
		{"a look that docks", func(t *testing.T) {
			h := useTurnHost(t, addonapi.TurnBeside)
			h.has = true
			if err := config.Set().Screen().TurnStyle("addon:glow"); err != nil {
				t.Fatal(err)
			}
			decodeTurnPack("glow")
			waitPack(t, "addon:glow", true)
			// Said to dock once decoded: without a GPU here there is no dock, only the look that could.
			addonTurnPack("addon:glow").pack.Dock = &addonapi.TurnDock{Rest: "still"}
		}, false},
		{"Orb", builtIn("orb"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.use(t)
			firstrun.Finish()
			h := sampleHost(t, answerPage())
			useHost(t, h)

			img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
			d := &Display{poke: make(chan struct{}, 1), on: true, r: newRenderer(img)}
			d.changed(voice.State{Phase: "listening"})
			addonSink{d}.OpenAnswer("meals")

			now := time.Now()
			cue, page, heard, reply, turnOver := d.turnScene("replying", "lights on", "Done.", "")
			s := scene{now: now, since: now, phase: page, cue: cue, turnOver: turnOver, heard: heard, reply: reply}
			d.addonScene(&s, now)
			if s.addonPage == nil {
				t.Fatal("the answer's page is not in the frame")
			}
			d.r.draw(s)
			if cue != "replying" || page != "idle" {
				t.Fatalf("turnScene = cue %q page %q", cue, page)
			}
			if _, over := d.r.packOverEvery(s); over == c.alone {
				t.Errorf("the turn screen's picture over the page: %v", over)
			}
			if words := reply == "Done."; words == c.alone {
				t.Errorf("turnScene: heard %q reply %q", heard, reply)
			}

			d.changed(voice.State{Phase: "replying", Heard: "lights on", Reply: "Done."})
			d.changed(voice.State{Phase: "listening"})
			if got := d.addonPageInTurn(); got == c.alone {
				t.Errorf("a new request straight after: the page stays in the turn: %v", got)
			}
		})
	}
}
