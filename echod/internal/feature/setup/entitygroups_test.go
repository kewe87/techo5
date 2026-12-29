package setup

import (
	"net/url"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// The choice is saved from its card on System, and a change has Home Assistant read the list again: the
// entities are reread and the connections dropped. A save that changes nothing leaves them alone.
func TestEntityGroupsSave(t *testing.T) {
	f, c := in(t)
	body := get(f, "/setup?tab=system", c).Body.String()
	if !strings.Contains(body, `id="sec-entitygroups"`) || !strings.Contains(body, `name="on" value="1">`) {
		t.Fatal("System has no card for the grouping, unticked")
	}

	var relisted, reconnected int
	t.Cleanup(component.Relist.Listen(func(struct{}) { relisted++ }))
	t.Cleanup(component.Reconnect.Listen(func(struct{}) { reconnected++ }))

	for _, step := range []struct {
		tick  bool
		times int
	}{{false, 0}, {true, 1}, {true, 1}, {false, 2}} {
		v := url.Values{"what": {"entitygroups"}}
		if step.tick {
			v.Set("on", "1")
		}
		if to := post(t, f, c, v); to.Query().Get("tab") != "system" || to.Query().Get("problem") != "" {
			t.Errorf("came back to %s", to)
		}
		if got := config.Get().EntityGroups.On; got != step.tick {
			t.Errorf("saved %v, want %v", got, step.tick)
		}
		if relisted != step.times || reconnected != step.times {
			t.Errorf("tick=%v: reread %d and reconnected %d times, want %d", step.tick, relisted, reconnected, step.times)
		}
	}
}
