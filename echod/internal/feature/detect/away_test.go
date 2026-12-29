package detect

import (
	"slices"
	"testing"
	"time"
)

// newAwayWords has both volume words and the next song word chosen, and nothing playing.
func newAwayWords(t *testing.T) (*commandRig, *Detect, map[*commandKind]*command) {
	t.Helper()
	r, d, words := newAllRig(t)
	for kind, id := range map[*commandKind]string{volumeDown: "turn_it_down", volumeUp: "turn_it_up", nextSong: "next_song"} {
		if err := kind.setID(id); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range words {
		c.follow()
	}
	return r, d, words
}

const testWindow = 12 * time.Second

// After a wake word Home Assistant could not take, "volume up" and "volume down" move the level one step
// each with nothing playing, and only until the moment is over, when their models go.
func TestVolumeWordsAfterAWakeWithHomeAssistantAway(t *testing.T) {
	r, d, words := newAwayWords(t)
	up, down := words[volumeUp], words[volumeDown]

	up.act()
	if len(r.adjusted) != 0 || r.holds(VolumeUpSlot) != "" {
		t.Fatalf("before any wake word: adjusted %v, loaded %q", r.adjusted, r.holds(VolumeUpSlot))
	}

	d.openAway(r.clock, testWindow)
	if r.holds(VolumeUpSlot) != "turn_it_up" || r.holds(CommandSlot) != "turn_it_down" {
		t.Fatalf("in the moment, loaded %q and %q", r.holds(VolumeUpSlot), r.holds(CommandSlot))
	}
	if got := r.holds(NextSongSlot); got != "" {
		t.Errorf("the next song word listens with nothing playing: %q", got)
	}
	up.act()
	if !slices.Equal(r.adjusted, []int{1}) {
		t.Fatalf("volume up moved %v, want one step up", r.adjusted)
	}
	down.act()
	if !slices.Equal(r.adjusted, []int{1, -1}) {
		t.Fatalf("volume down moved %v, want one step down", r.adjusted)
	}

	r.clock = r.clock.Add(testWindow)
	up.act()
	if len(r.adjusted) != 2 {
		t.Errorf("after the moment the level moved: %v", r.adjusted)
	}
	r.fireTimers()
	if r.holds(VolumeUpSlot) != "" || r.holds(CommandSlot) != "" {
		t.Errorf("after the moment still loaded %q and %q", r.holds(VolumeUpSlot), r.holds(CommandSlot))
	}
}

// A muted speaker comes back with the word, as with the volume key.
func TestVolumeWordsUnmuteInTheMoment(t *testing.T) {
	r, d, words := newAwayWords(t)
	r.muted = true
	d.openAway(r.clock, testWindow)
	words[volumeUp].act()
	if !slices.Equal(r.adjusted, []int{1}) {
		t.Errorf("muted, adjusted %v", r.adjusted)
	}
}

// Home Assistant back ends the moment at once.
func TestTheMomentEndsWithHomeAssistantBack(t *testing.T) {
	r, d, words := newAwayWords(t)
	back := false
	d.homeBack = func() bool { return back }
	d.openAway(r.clock, testWindow)
	back = true
	words[volumeUp].act()
	if len(r.adjusted) != 0 {
		t.Errorf("with Home Assistant back the level moved: %v", r.adjusted)
	}
}

// Over music the words go on as they always have: five steps, in the moment or out of it.
func TestOverMusicTheVolumeWordsAreAsBefore(t *testing.T) {
	r, d, words := newAwayWords(t)
	r.playing = true
	for _, c := range words {
		c.follow()
	}
	d.openAway(r.clock, testWindow)
	words[volumeUp].act()
	if !slices.Equal(r.adjusted, []int{volumeSteps}) {
		t.Errorf("over music, adjusted %v", r.adjusted)
	}
	r.muted = true
	words[volumeUp].act()
	if len(r.adjusted) != 1 {
		t.Errorf("muted over music, adjusted %v", r.adjusted)
	}
}

// With no word chosen there is nothing to load.
func TestNoVolumeWordsNothingLoadedInTheMoment(t *testing.T) {
	r, d, _ := newAllRig(t)
	d.openAway(r.clock, testWindow)
	for _, k := range commandKinds {
		if got := r.holds(k.slot); got != "" {
			t.Errorf("%s: loaded %q", k.what, got)
		}
	}
}
