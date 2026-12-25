package home

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// noAccess is a device with no Home Assistant token, named Kitchen.
func noAccess(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	config.Use(filepath.Join(dir, "state.json"))
	config.Started(config.Device{Name: "Kitchen"})
	was := hass.Path
	hass.Path = filepath.Join(dir, "hass.json")
	t.Cleanup(func() { hass.Path = was })
	if err := hass.Get().Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	aloneRefused.Store(false)
}

// overAPI answers the actions asked over the device's connection with resp and err, and records them.
func overAPI(t *testing.T, resp string, err error) *[]component.Call {
	t.Helper()
	asked := &[]component.Call{}
	t.Cleanup(component.CallService.Listen(func(c component.Call) {
		*asked = append(*asked, c)
		go c.Reply(json.RawMessage(resp), err)
	}))
	return asked
}

func TestAloneOverTheDevicesConnection(t *testing.T) {
	for _, c := range []struct {
		name      string
		resp      string
		err       error
		alone, ok bool
	}{
		{"no other member", `0`, nil, true, true},
		{"grouped", `2`, nil, false, true},
		{"grouped with a player Home Assistant cannot see", `1`, nil, false, true},
		{"no player or no list", `-1`, nil, false, false},
		{"an answer that is no number", `"none"`, nil, false, false},
		{"no answer data", ``, nil, false, false},
		{"the action failed", ``, errors.New("api: Home Assistant: action not found"), false, false},
		{"nobody to ask", ``, component.ErrNoHomeAssistant, false, false},
		{"no answer at all", ``, component.ErrNoAnswer, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			noAccess(t)
			asked := overAPI(t, c.resp, c.err)
			alone, ok := Alone()
			if alone != c.alone || ok != c.ok {
				t.Errorf("Alone() = %v, %v, want %v, %v", alone, ok, c.alone, c.ok)
			}
			if len(*asked) != 1 {
				t.Fatalf("asked %d times, want once", len(*asked))
			}
			q := (*asked)[0]
			// The action changes nothing, and an older Home Assistant, which lacks it, is not asked.
			if q.Service != "recorder.get_statistics" || q.MinVersion != "2025.6" {
				t.Errorf("asked %s from %q", q.Service, q.MinVersion)
			}
			for _, want := range []string{"set name = 'kitchen'", "'group_members'", "device_attr(d, 'connections')"} {
				if !strings.Contains(q.ResponseTemplate, want) {
					t.Errorf("the template lacks %q:\n%s", want, q.ResponseTemplate)
				}
			}
		})
	}
}

// A Home Assistant that did not answer raises a repair about each action it is sent, so it is not asked
// again until it connects again.
func TestAloneIsNotAskedAgainOfAHomeAssistantThatDoesNotAnswer(t *testing.T) {
	noAccess(t)
	asked := overAPI(t, ``, component.ErrNoAnswer)
	Alone()
	Alone()
	if len(*asked) != 1 {
		t.Fatalf("asked %d times, want once", len(*asked))
	}
	component.Subscribed.Emit(struct{}{})
	Alone()
	if len(*asked) != 2 {
		t.Errorf("asked %d times after it connected again, want twice", len(*asked))
	}
}

func TestAloneGivesUpWhereNothingReplies(t *testing.T) {
	noAccess(t)
	was := aloneWait
	aloneWait = 10 * time.Millisecond
	t.Cleanup(func() { aloneWait = was })
	if alone, ok := Alone(); alone || ok {
		t.Errorf("Alone() = %v, %v with nothing to ask", alone, ok)
	}
}

// With access to Home Assistant on the device the answer is read from there, and nothing is asked over
// the connection.
func TestAloneWithAccess(t *testing.T) {
	for _, c := range []struct {
		name      string
		attrs     string // the player's state, "" for a request that fails
		player    bool
		alone, ok bool
	}{
		{"no other member", `{"group_members":[]}`, true, true, true},
		{"grouped", `{"group_members":["media_player.kitchen_2","media_player.other"]}`, true, false, true},
		{"no list", `{}`, true, false, false},
		{"the state cannot be read", "", true, false, false},
		{"no Music Assistant player", `{}`, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			noAccess(t)
			asked := overAPI(t, `0`, nil)
			states := `[{"entity_id":"media_player.kitchen_2","attributes":{"app_id":"music_assistant",` +
				`"friendly_name":"Kitchen","mass_player_type":"player"}}]`
			if !c.player {
				states = `[]`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/states":
					_, _ = w.Write([]byte(states))
				case r.URL.Path == "/api/states/media_player.kitchen_2" && c.attrs != "":
					_, _ = w.Write([]byte(`{"entity_id":"media_player.kitchen_2","state":"playing","attributes":` + c.attrs + `}`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			if err := hass.Get().Set(srv.URL, "token"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hass.Get().Disconnect(context.Background()) })

			alone, ok := Alone()
			if alone != c.alone || ok != c.ok {
				t.Errorf("Alone() = %v, %v, want %v, %v", alone, ok, c.alone, c.ok)
			}
			if len(*asked) != 0 {
				t.Error("asked over the device's connection as well")
			}
		})
	}
}
