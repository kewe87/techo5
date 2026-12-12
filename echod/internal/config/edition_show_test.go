//go:build !dot && !spot && !panel

package config

import (
	"os"
	"testing"
)

// a look is the preset's settings, as the file holds them.
func look(c Config) [5]string {
	s := c.Screen
	return [5]string{s.Skin, s.TurnStyle, s.ClockStyle, s.Theme, s.Font}
}

var jarvisLook = [5]string{"jarvis", "jarvis", "words", "Midnight", "saira"}

// A device just installed (the installer leaves one key in its file) gets the whole preset, the wake
// word too, and it is still there at the next start.
func TestANewDeviceGetsTheWholePreset(t *testing.T) {
	st, path := editionStore(t, `{"security":{"ssh":true}}`)
	done, err := st.Set().Edition().Apply(true)
	if err != nil || !done {
		t.Fatalf("Apply: %v, %v", done, err)
	}
	for name, c := range map[string]Config{"in memory": st.Get(), "read back": reload(t, path)} {
		if got := look(c); got != jarvisLook {
			t.Errorf("%s: look %v, want %v", name, got, jarvisLook)
		}
		if id := c.Wake.Slot(0).ID; id != "hey_jarvis" {
			t.Errorf("%s: wake word %q", name, id)
		}
		if c.Edition.Applied != EditionLevel {
			t.Errorf("%s: mark %q", name, c.Edition.Applied)
		}
		if !c.Security.SSH {
			t.Errorf("%s: what was in the file went", name)
		}
	}
	if w := st.Get().Wake.Slot(0); w.Threshold != DefaultThreshold || w.Tone != DefaultTone {
		t.Errorf("the slot's other settings changed: %+v", w)
	}
}

// A reset for someone else puts the settings back to the defaults, and the preset goes on again whether or
// not the device had it.
func TestAResetGetsTheWholePresetAgain(t *testing.T) {
	st, path := editionStore(t, "")
	if _, err := st.Set().Edition().Apply(true); err != nil {
		t.Fatal(err)
	}
	_ = st.Set().Screen().Skin("lcars")
	_ = st.Set().Screen().Font("inter")
	_ = st.Set().Wake(0).ID("okay_nabu")
	if err := st.Set().FirstRun().ForSomeoneElse(); err != nil {
		t.Fatal(err)
	}
	if st.Get().Edition.Applied != "" || st.Get().Screen.Skin != "" {
		t.Fatalf("the reset left %q and %q", st.Get().Edition.Applied, st.Get().Screen.Skin)
	}
	if done, err := st.Set().Edition().Apply(true); err != nil || !done {
		t.Fatalf("Apply: %v, %v", done, err)
	}
	c := reload(t, path)
	if look(c) != jarvisLook || c.Wake.Slot(0).ID != "hey_jarvis" || c.Edition.Applied != EditionLevel {
		t.Errorf("after a reset: %v, wake %q, mark %q", look(c), c.Wake.Slot(0).ID, c.Edition.Applied)
	}
}

// A device from upstream that is on upstream's defaults is moved to the look once, and keeps the word it
// answers to: an update must not make a device that heard "Alexa" deaf.
func TestADeviceFromUpstreamGetsTheLookButNotTheWakeWord(t *testing.T) {
	st, path := editionStore(t, `{"screen":{"on":true,"brightness":40,"theme":"Ember","clock_24":true},"wake":{"words":[{"id":"alexa","threshold":0.85,"tone":"home_assistant"}]}}`)
	done, err := st.Set().Edition().Apply(false)
	if err != nil || !done {
		t.Fatalf("Apply: %v, %v", done, err)
	}
	c := reload(t, path)
	if look(c) != jarvisLook {
		t.Errorf("look %v, want %v", look(c), jarvisLook)
	}
	if c.Wake.Slot(0).ID != "alexa" {
		t.Errorf("the wake word moved to %q", c.Wake.Slot(0).ID)
	}
	if c.Screen.Brightness != 40 || !c.Screen.Clock24 || c.Edition.Applied != EditionLevel {
		t.Errorf("something else changed: %+v, mark %q", c.Screen, c.Edition.Applied)
	}
}

// What the owner chose stays: a skin, a font, a clock, a theme, a wake word; only what is still empty or
// upstream's is set.
func TestWhatTheOwnerChoseStays(t *testing.T) {
	st, path := editionStore(t, `{"screen":{"theme":"Slate","skin":"lcars","font":"inter","clock_style":"big"},"wake":{"words":[{"id":"okay_nabu","threshold":0.85,"tone":"ding"}]}}`)
	if _, err := st.Set().Edition().Apply(true); err != nil {
		t.Fatal(err)
	}
	c := reload(t, path)
	want := [5]string{"lcars", "jarvis", "big", "Slate", "inter"}
	if got := look(c); got != want {
		t.Errorf("look %v, want %v (the turn screen was empty, the rest the owner's)", got, want)
	}
	if c.Wake.Slot(0).ID != "okay_nabu" || c.Wake.Slot(0).Tone != ToneDing {
		t.Errorf("the wake word changed: %+v", c.Wake.Slot(0))
	}
	if c.Edition.Applied != EditionLevel {
		t.Errorf("mark %q", c.Edition.Applied)
	}
}

// Nothing is set a second time: a device that has had the preset and has gone back to Classic, or a
// font of its own, is left as it is at the next start, and nothing is written for it.
func TestTheSecondStartChangesNothing(t *testing.T) {
	st, path := editionStore(t, "")
	if _, err := st.Set().Edition().Apply(false); err != nil {
		t.Fatal(err)
	}
	_ = st.Set().Screen().Skin("")
	_ = st.Set().Screen().TurnStyle("")
	_ = st.Set().Screen().Font("")
	_ = st.Set().Screen().Theme(DefaultTheme)
	_ = st.Set().Wake(0).ID(DefaultWakeID)

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	done, err := again.Set().Edition().Apply(false)
	if err != nil || done {
		t.Fatalf("a second start applied the preset: %v, %v", done, err)
	}
	c := again.Get()
	if look(c) != [5]string{"", "", "words", DefaultTheme, ""} || c.Wake.Slot(0).ID != DefaultWakeID {
		t.Errorf("a second start changed the look: %v, wake %q", look(c), c.Wake.Slot(0).ID)
	}
}

// A word chosen on purpose, or none, or one that is on another slot already, is not replaced.
func TestTheWakeWordIsOnlyTheDefaultsToReplace(t *testing.T) {
	cases := map[string]string{
		"none chosen":       `{"wake":{"none_chosen":true,"words":[{"id":""}]}}`,
		"an add-on's":       `{"wake":{"words":[{"id":"alexa","addon":"some-addon"}]}}`,
		"already in slot 1": `{"wake":{"words":[{"id":"alexa"},{"id":"hey_jarvis"}]}}`,
	}
	for name, text := range cases {
		st, path := editionStore(t, text)
		want := st.Get().Wake.Slot(0).ID
		if _, err := st.Set().Edition().Apply(true); err != nil {
			t.Fatal(err)
		}
		if got := reload(t, path).Wake.Slot(0).ID; got != want {
			t.Errorf("%s: slot 0 went from %q to %q", name, want, got)
		}
	}
	// A slot nobody ever chose for, in a file with a words list that is empty: the default, then Jarvis.
	st, path := editionStore(t, `{"wake":{"words":[]}}`)
	if _, err := st.Set().Edition().Apply(true); err != nil {
		t.Fatal(err)
	}
	if got := reload(t, path).Wake.Slot(0).ID; got != "hey_jarvis" {
		t.Errorf("an empty list: slot 0 is %q", got)
	}
}

// A file that could not be read is not written over, by the preset either.
func TestAnUnreadableFileIsLeftToo(t *testing.T) {
	st, path := editionStore(t, "")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err == nil {
		t.Fatal("the file was read")
	}
	if done, err := st.Set().Edition().Apply(true); err == nil || done {
		t.Errorf("Apply over an unreadable file: %v, %v", done, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{not json" {
		t.Errorf("the file was written over: %q", b)
	}
}
