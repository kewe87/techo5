package firstrun

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// lookOf is what a start is meant to leave: the preset's look on a build that has one, upstream's on
// one that has not, with the wake word of slot 0.
func lookOf() (skin, turn, clock, theme, font, wake string) {
	s := config.Get().Screen
	return s.Skin, s.TurnStyle, s.ClockStyle, s.Theme, s.Font, config.Get().Wake.Slot(0).ID
}

// preset is what the build presets, and what a start leaves on a build that presets nothing.
func preset() (look config.EditionLook, on bool) {
	if look, on = config.EditionPreset(); !on {
		look = config.EditionLook{Theme: config.DefaultTheme, WakeID: config.DefaultWakeID}
	}
	return look, on
}

func checkLook(t *testing.T, what string, want config.EditionLook, wake string) {
	t.Helper()
	skin, turn, clock, theme, font, gotWake := lookOf()
	got := config.EditionLook{Skin: skin, TurnStyle: turn, ClockStyle: clock, Theme: theme, Font: font}
	if got.Skin != want.Skin || got.TurnStyle != want.TurnStyle || got.ClockStyle != want.ClockStyle || got.Theme != want.Theme || got.Font != want.Font {
		t.Errorf("%s: look %+v, want %+v", what, got, want)
	}
	if gotWake != wake {
		t.Errorf("%s: wake word %q, want %q", what, gotWake, wake)
	}
}

// A device just installed gets the whole preset, the wake word too; the next start leaves it alone.
func TestANewDeviceStartsInTheEditionsLook(t *testing.T) {
	fresh(t)
	look, on := preset()
	Settle()
	checkLook(t, "new", look, look.WakeID)
	if on && config.Get().Edition.Applied != config.EditionLevel {
		t.Errorf("not marked: %q", config.Get().Edition.Applied)
	}
	if !on && config.Get().Edition.Applied != "" {
		t.Errorf("a build with no preset marked the device: %q", config.Get().Edition.Applied)
	}
	if !Pending() {
		t.Error("first run is not pending on a new device")
	}

	_ = config.Set().Screen().Skin("")
	_ = config.Set().Wake(0).ID(config.DefaultWakeID)
	Settle()
	if got := config.Get().Screen.Skin; got != "" {
		t.Errorf("the next start put the skin back: %q", got)
	}
	if id := config.Get().Wake.Slot(0).ID; id != config.DefaultWakeID {
		t.Errorf("the next start put the wake word back: %q", id)
	}
}

// A device that was in use on another build, on upstream's own settings, is moved to the look once. It
// keeps the word it answers to.
func TestADeviceInUseIsMovedOnce(t *testing.T) {
	fresh(t)
	look, on := preset()
	_ = config.Set().Update().LastVersion("v1.6.75")
	_ = config.Set().FirstRun().Settle(true) // the first-run build looked at it long ago
	Settle()
	look.WakeID = config.DefaultWakeID
	checkLook(t, "in use", look, config.DefaultWakeID)
	if Pending() {
		t.Error("the preset made first run pending on a device in use")
	}
	if on != (config.Get().Edition.Applied == config.EditionLevel) {
		t.Errorf("mark %q on a build with preset %v", config.Get().Edition.Applied, on)
	}

	// The owner goes back to Classic and Walnut and keeps them.
	_ = config.Set().Screen().Skin("")
	_ = config.Set().Screen().Theme("Walnut")
	Settle()
	if s := config.Get().Screen; s.Skin != "" || s.Theme != "Walnut" {
		t.Errorf("a second start changed what the owner chose: %+v", s)
	}
}

// What the owner chose on the other build is theirs: another skin, a font, a clock, a wake word.
func TestADeviceInUseKeepsWhatItsOwnerChose(t *testing.T) {
	fresh(t)
	_, on := preset()
	_ = config.Set().Update().LastVersion("v1.6.75")
	_ = config.Set().FirstRun().Settle(true)
	_ = config.Set().Screen().Skin("lcars")
	_ = config.Set().Screen().Font("inter")
	_ = config.Set().Screen().ClockStyle("flip")
	_ = config.Set().Screen().Theme("Plum")
	_ = config.Set().Wake(0).ID("okay_nabu")
	Settle()
	s := config.Get().Screen
	if s.Skin != "lcars" || s.Font != "inter" || s.ClockStyle != "flip" || s.Theme != "Plum" || config.Get().Wake.Slot(0).ID != "okay_nabu" {
		t.Errorf("the owner's choices changed: %+v, wake %q", s, config.Get().Wake.Slot(0).ID)
	}
	if on && s.TurnStyle == "" {
		t.Error("the turn screen, which the owner never chose, was not set")
	}
}

// A reset for someone else puts the whole preset on again, the wake word included.
func TestAResetStartsInTheEditionsLookAgain(t *testing.T) {
	fresh(t)
	look, _ := preset()
	restarted := make(chan struct{}, 1)
	was := restart
	restart = func() { restarted <- struct{}{} }
	t.Cleanup(func() { restart = was })

	Settle()
	_ = config.Set().FirstRun().Finish()
	_ = config.Set().Screen().Skin("lcars")
	_ = config.Set().Screen().Font("inter")
	_ = config.Set().Wake(0).ID("okay_nabu")
	if err := Reset(); err != nil {
		t.Fatal(err)
	}
	<-restarted
	Settle()
	checkLook(t, "reset", look, look.WakeID)
	if !Pending() {
		t.Error("first run is not pending after a reset")
	}
}

// A gift install over a device in use: the giver's settings go as a reset's do, and the preset goes on.
func TestAGiftInstallStartsInTheEditionsLook(t *testing.T) {
	dir := fresh(t)
	look, _ := preset()
	_ = config.Set().Update().LastVersion("v1.6.29")
	_ = config.Set().FirstRun().Settle(true)
	_ = config.Set().Screen().Skin("lcars")
	_ = config.Set().Wake(0).ID("okay_nabu")
	if err := os.WriteFile(filepath.Join(dir, "firstrun"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	Settle()
	checkLook(t, "gift", look, look.WakeID)

	// The restart partway through first run is not a new start from nothing.
	_ = config.Set().Wake(0).ID("alexa")
	Settle()
	if id := config.Get().Wake.Slot(0).ID; id != "alexa" {
		t.Errorf("a restart partway through changed the wake word to %q", id)
	}
}
