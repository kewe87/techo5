package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// editionStore is a store on a file with this text in it, the way an installer leaves one; no text is no
// file.
func editionStore(t *testing.T, text string) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	if text != "" {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return st, path
}

// reload is what the next start reads.
func reload(t *testing.T, path string) Config {
	t.Helper()
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Get()
}

// What a build presets stays out of the defaults: nothing that reads a fresh Config, a restore or a
// test's store sees the preset, only a device that was given it.
func TestTheEditionIsNotInTheDefaults(t *testing.T) {
	d := Defaults()
	if s := d.Screen; s.Skin != "" || s.TurnStyle != "" || s.ClockStyle != "" || s.Font != "" || s.Theme != DefaultTheme {
		t.Errorf("the defaults carry the preset: %+v", s)
	}
	if id := d.Wake.Slot(0).ID; id != DefaultWakeID {
		t.Errorf("the default wake word is %q, want %q", id, DefaultWakeID)
	}
	if d.Edition.Applied != "" {
		t.Errorf("the defaults say the preset was applied: %q", d.Edition.Applied)
	}
}

// Whether a device has had the preset is its own: a restore keeps the device's, so a restored look is not
// put back by the next start, and a settings file never carries it out.
func TestARestoreKeepsWhetherTheEditionWasApplied(t *testing.T) {
	here := Defaults()
	here.Edition.Applied = EditionLevel
	here.Screen.Skin = "lcars"

	// What an upstream device's file says: no skin chosen, no edition.
	from := Defaults()
	from.Screen.Clock24 = true
	file, err := Export(from, "m", "v0")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Restored(here, file, "m")
	if err != nil {
		t.Fatal(err)
	}
	got := r.Config
	if got.Edition.Applied != EditionLevel {
		t.Errorf("the restore took the device's mark away: %q", got.Edition.Applied)
	}
	if got.Screen.Skin != "" || !got.Screen.Clock24 {
		t.Errorf("the file's own look did not come across: skin %q, clock24 %v", got.Screen.Skin, got.Screen.Clock24)
	}

	// And a device that has had it does not hand the mark on in the file it saves.
	out, err := Export(here, "m", "v0")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "edition") || strings.Contains(string(out), EditionLevel) {
		t.Errorf("the mark left the device in a settings file: %s", out)
	}
}

// A device with the mark keeps it in the file, and an older build that has no field for it keeps it
// as well as any key it does not know.
func TestTheEditionMarkIsKeptInTheFile(t *testing.T) {
	st, path := editionStore(t, `{"edition":{"applied":"jarvis-1"},"future":{"x":1}}`)
	if st.Get().Edition.Applied != "jarvis-1" {
		t.Fatalf("the mark was not read: %+v", st.Get().Edition)
	}
	if err := st.Set().Speaker().Volume(3); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"applied": "jarvis-1"`) || !strings.Contains(string(b), `"future"`) {
		t.Errorf("a write lost the mark or another key: %s", b)
	}
}
