package home

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// Whether Music Assistant has this room playing on its own, for the Sendspin player, which is only turned
// down for a voice turn while it plays along with other rooms (groupMembers says why the Sendspin protocol
// is no help).
//
// With Home Assistant access on the device it is read from there. Without, which is most devices, it is
// asked over the device's own connection: an action whose response template finds Music Assistant's player
// and counts its members. The action is only there to carry the template, so it is one that changes
// nothing and that Home Assistant has whatever is set up: the recorder's statistics, of a sensor that does
// not exist, from a time still to come.

// aloneSince is the first Home Assistant with that action. An older one is not asked.
const aloneSince = "2025.6"

// aloneWait is how long an answer is waited for: past the API's own wait, which says why there is none.
var aloneWait = 12 * time.Second

// aloneRefused is the Home Assistant connected now not having answered, as one does that does not let the
// device perform actions. It raises a repair about each it is sent, so it is not asked again until it
// connects again, which changing that option makes it do.
var aloneRefused atomic.Bool

func init() {
	component.Subscribed.Listen(func(struct{}) { aloneRefused.Store(false) })
}

// Alone is whether Music Assistant has this room playing on its own, asked now; it can take seconds. ok is
// false where that cannot be established: no Home Assistant to ask or none that answers, no Music Assistant
// player for this device, or one that lists no members at all.
func Alone() (alone, ok bool) {
	if hass.Get().Ready() {
		return aloneByToken()
	}
	return aloneOverAPI()
}

func aloneByToken() (alone, ok bool) {
	ma, err := musicAssistantPlayer()
	if err != nil || ma == "" {
		slog.Debug("group: no Music Assistant player to ask whether this room is alone", "err", err)
		return false, false
	}
	st, err := hass.Get().State(ma)
	if err != nil {
		slog.Debug("group: asking Home Assistant whether this room is alone failed", "player", ma, "err", err)
		return false, false
	}
	members, ok := st.Attributes["group_members"].([]any)
	return ok && len(members) == 0, ok
}

func aloneOverAPI() (alone, ok bool) {
	if aloneRefused.Load() {
		return false, false
	}
	type answer struct {
		resp json.RawMessage
		err  error
	}
	got := make(chan answer, 1)
	mac, _ := layout.FactoryMAC()
	component.CallService.Emit(component.Call{
		Service: "recorder.get_statistics",
		Data: map[string]string{
			"statistic_ids": "sensor.none", "start_time": "2100-01-01 00:00:00", "period": "hour", "types": "state",
		},
		ResponseTemplate: membersTemplate(speakerEntity(), config.Get().Device.Name, layout.MAC(mac)),
		MinVersion:       aloneSince,
		Reply:            func(resp json.RawMessage, err error) { got <- answer{resp, err} },
	})

	select {
	case a := <-got:
		if errors.Is(a.err, component.ErrNoAnswer) {
			aloneRefused.Store(true)
			slog.Info("group: Home Assistant did not say whether this room is alone, not asked again until it connects again", "err", a.err)
			return false, false
		}
		members := -1
		if a.err == nil {
			a.err = json.Unmarshal(a.resp, &members)
		}
		if a.err != nil || members < 0 {
			slog.Debug("group: no word from Home Assistant on whether this room is alone", "err", a.err)
			return false, false
		}
		return members == 0, true
	case <-time.After(aloneWait):
		// Nothing serves the device's API, so nothing ever replies.
		return false, false
	}
}

// membersTemplate is a Home Assistant template rendering how many members group_members of Music
// Assistant's player for this device lists, or -1 where there is no such player or list. The player is
// found as maPlayerTemplate finds it. own and name are the device's media player and name as far as it
// knows them; Home Assistant knows both better, by the device with this one's MAC address.
func membersTemplate(own, name, mac string) string {
	return "{%- set me = namespace(own=" + jinjaQuote(own) + ", ha='') -%}" +
		"{%- for s in states.media_player -%}{%- if s.attributes.get('app_id') != 'music_assistant' -%}" +
		"{%- set d = device_id(s.entity_id) -%}" +
		"{%- if d and ('mac', " + jinjaQuote(mac) + ") in (device_attr(d, 'connections') or []) -%}" +
		"{%- set me.own = s.entity_id -%}" +
		"{%- set me.ha = (device_attr(d, 'name_by_user') or device_attr(d, 'name') or '') | lower | trim -%}" +
		"{%- endif -%}{%- endif -%}{%- endfor -%}" +
		"{%- set own = me.own -%}{%- set ha = me.ha -%}" +
		"{%- set name = " + jinjaName(name) + " -%}" +
		maPlayerSearch +
		"{%- set m = state_attr(" + maPlayerFound + ", 'group_members') -%}{{ -1 if m is none else m | count }}"
}
