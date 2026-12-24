package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Settings saved before there was a choice of when to install say overnight, as does a value this build
// does not know.
func TestSettingsWithoutAnInstallTimeSayOvernight(t *testing.T) {
	for name, saved := range map[string]string{
		"saved before": `{"update":{"channel":"stable","auto_install":true}}`,
		"unknown":      `{"update":{"channel":"stable","auto_install":true,"auto_time":"at_lunch"}}`,
	} {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		u := st.Get().Update
		if !u.AutoInstall || u.AutoTime == InstallWhenIdle || u.AutoTime.Label() != "Overnight" {
			t.Errorf("%s: auto %v, time %q shown as %q", name, u.AutoInstall, u.AutoTime, u.AutoTime.Label())
		}
	}
}
