package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// invented is a state.json as a device in use has one, with invented values.
const invented = `{
  "speaker": {"volume": 7, "asp": true, "quiet_hours": "22:00-07:00", "night_volume": 3, "day_volume": 9,
    "bass": 2, "treble": -1, "sounds_moved": true},
  "microphone": {"muted": true, "muted_by_button": true, "gain": 12, "sensitivity": 2, "leveling": true,
    "denoise": true, "cancel": true},
  "wake": {"words": [{"id": "okay_nabu", "threshold": 0.7, "playing_threshold": 0.8, "effect": "Comet",
    "thinking_effect": "Comet", "replying_effect": "Comet", "follow_up": 5, "max_listen": 15}]},
  "ring": {"reaction": "Comet", "trouble": "Comet", "muted": "Comet", "timer_mirrored": true},
  "update": {"channel": "Stable", "last_version": "v1.0.114.1_kewe87-test3", "auto_install": true},
  "bluetooth": {"proxy": true, "audio": "02:00:00:00:00:01", "audio_name": "Speaker"},
  "screen": {"language": "de", "language_moved": true},
  "home": {"house_word": "lantern", "area": "Hall", "weather": "weather.example", "do_not_disturb": true,
    "drop_in": true, "follow_player": "media_player.example"},
  "security": {"ssh": true, "camera_web": false, "screen_web": false, "lock_pin": "1234"},
  "alarms": {"list": [{"id": "a1", "hour": 6, "minute": 30, "days": 62, "label": "Tea", "on": true}],
    "snooze_minutes": 8}
}`

// The settings written under the test build before this one (test3) are read whole: every value is still
// there after a change is saved, and each is a field of this build rather than a key only carried along.
func TestSettingsOfTheLastTestBuildAreReadWhole(t *testing.T) {
	var was map[string]any
	if err := json.Unmarshal([]byte(invented), &was); err != nil {
		t.Fatal(err)
	}
	onlyFields(t, "", was, reflect.TypeOf(Config{}))

	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(invented), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := st.Get()
	if c.Home.HouseWord != "lantern" || c.Speaker.Volume != 7 || !c.Microphone.Muted ||
		len(c.Wake.Words) != 1 || c.Wake.Words[0].ID != "okay_nabu" || len(c.Alarms.List) != 1 ||
		c.Update.LastVersion != "v1.0.114.1_kewe87-test3" || c.Security.LockPIN != "1234" {
		t.Errorf("read: house word %q, volume %d, muted %v, wake words %v, %d alarms, last version %q",
			c.Home.HouseWord, c.Speaker.Volume, c.Microphone.Muted, c.Wake.Words, len(c.Alarms.List), c.Update.LastVersion)
	}

	if err := st.Update(func(c *Config) { c.Speaker.Volume = 8 }); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var now map[string]any
	if err := json.Unmarshal(b, &now); err != nil {
		t.Fatal(err)
	}
	was["speaker"].(map[string]any)["volume"] = float64(8)
	stillThere(t, "", was, now)
}

// onlyFields fails for a key of v that type t has no field for.
func onlyFields(t *testing.T, at string, v any, typ reflect.Type) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch v := v.(type) {
	case map[string]any:
		if typ.Kind() != reflect.Struct {
			return
		}
		fields := jsonFields(typ)
		for k, inner := range v {
			ft, ok := fields[k]
			if !ok {
				t.Errorf("%s.%s is not a setting of this build", at, k)
				continue
			}
			onlyFields(t, at+"."+k, inner, ft)
		}
	case []any:
		if typ.Kind() == reflect.Slice {
			for _, inner := range v {
				onlyFields(t, at+"[]", inner, typ.Elem())
			}
		}
	}
}

// stillThere fails for a value of was that now does not have; now may have more.
func stillThere(t *testing.T, at string, was, now any) {
	switch was := was.(type) {
	case map[string]any:
		have, _ := now.(map[string]any)
		for k, inner := range was {
			stillThere(t, at+"."+k, inner, have[k])
		}
	case []any:
		have, _ := now.([]any)
		if len(have) != len(was) {
			t.Errorf("%s has %d entries, had %d", at, len(have), len(was))
			return
		}
		for i := range was {
			stillThere(t, at+"[]", was[i], have[i])
		}
	default:
		// An omitempty setting that is off is not written; that reads back as off.
		if now == nil && reflect.ValueOf(was).IsZero() {
			return
		}
		if !reflect.DeepEqual(was, now) {
			t.Errorf("%s is %v, was %v", at, now, was)
		}
	}
}
