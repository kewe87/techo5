package wifiwatch

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/media"
)

// Only a sender on the network keeps the watchers off: a phone over Bluetooth or a video's sound plays
// as a received track too, and says nothing about the Wi-Fi.
func TestOnlyNetworkSendersHoldTheWatchersOff(t *testing.T) {
	for name, want := range map[string]bool{
		"AirPlay":                         true,
		"Spotify":                         true,
		"DLNA":                            true,
		media.BluetoothPrefix + "A Phone": false,
		"Video":                           false,
		media.LineInName:                  false,
		media.AddonPrefix + "a-player":    false,
		"":                                false,
	} {
		if got := overNetwork(name); got != want {
			t.Errorf("overNetwork(%q) = %v, want %v", name, got, want)
		}
	}
}

// A sender holding its session open on silence, as a receiver can after the link went, does not keep the
// watchers off: only audio heard within heardWithin does.
func TestOnlyAudioHeardLatelyHoldsTheWatchersOff(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	if heardLately(time.Time{}, now) {
		t.Error("a track that never sent anything audible counted")
	}
	if !heardLately(now.Add(-time.Second), now) {
		t.Error("audio a second ago did not count")
	}
	if heardLately(now.Add(-heardWithin), now) {
		t.Errorf("audio %v ago counted", heardWithin)
	}
}

// A group's stream is not one of media's tracks, and holds the watchers off on the same measure. Paused,
// stopped or without a server it reports no time at all.
func TestAGroupStreamHoldsTheWatchersOffWhileItIsHeard(t *testing.T) {
	was := groupStreams
	t.Cleanup(func() { groupStreams = was })

	for _, tc := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"playing, audio just arrived", time.Now(), true},
		{"paused, stopped or not connected", time.Time{}, false},
		{"nothing audible for too long", time.Now().Add(-heardWithin), false},
	} {
		groupStreams = []func() time.Time{func() time.Time { return tc.at }}
		if got := receiving(); got != tc.want {
			t.Errorf("%s: receiving() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A clock set back puts the last audio after now: that is not audio heard lately.
func TestHeardLatelyIgnoresAClockSetBack(t *testing.T) {
	now := time.Now()
	if heardLately(now.Add(time.Hour), now) {
		t.Fatal("audio stamped an hour after now counted as heard")
	}
}
