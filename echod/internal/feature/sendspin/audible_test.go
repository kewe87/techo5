package sendspin

import (
	"testing"
	"time"

	"github.com/Sendspin/sendspin-go/pkg/protocol"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

// playing is an output in a stream that has just brought audible audio.
func playing(t *testing.T) *out {
	t.Helper()
	o := anchored(t)
	o.p = &speaker.Player{}
	o.write(microsFor(480), tone(10, 500))
	if o.audibleAt().IsZero() {
		t.Fatal("audible audio in a stream was not noted")
	}
	return o
}

// The Wi-Fi watchers go by this (feature/wifiwatch): only audio louder than silence counts, and only
// while a stream plays here.
func TestOnlyAudibleAudioOfAPlayingStreamCounts(t *testing.T) {
	o := anchored(t)
	o.write(microsFor(480), frames(10))
	if at := o.audibleAt(); !at.IsZero() {
		t.Errorf("silence counted as heard at %v", at)
	}

	before := time.Now()
	o.write(microsFor(960), tone(10, 500))
	if at := o.audibleAt(); at.Before(before) {
		t.Errorf("audible audio noted at %v, want %v or later", at, before)
	}

	o.Suspend()
	if at := o.audibleAt(); !at.IsZero() {
		t.Errorf("an output stood down counted as heard at %v", at)
	}
}

// A chunk that arrives too late to be played still came over the link.
func TestALateChunkStillCountsAsArrived(t *testing.T) {
	o := anchored(t)
	o.played = 5000
	o.write(microsFor(0), tone(10, 500))
	if o.audibleAt().IsZero() {
		t.Error("audio that arrived late was not noted")
	}
}

// Music Assistant ends the stream for a pause and a stop, and a lost connection ends it too; another
// server may only say so for the group. Each leaves nothing heard.
func TestPausedOrStoppedIsNotHeard(t *testing.T) {
	ends := map[string]func(*out){
		"stream closed":  func(o *out) { o.close() },
		"stream cleared": func(o *out) { o.flush() },
	}
	for _, state := range []string{"paused", "stopped"} {
		ends["group "+state] = func(o *out) {
			s := &session{out: o}
			s.grouped(protocol.GroupUpdate{PlaybackState: &state})
		}
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			o := playing(t)
			end(o)
			if at := o.audibleAt(); !at.IsZero() {
				t.Errorf("counted as heard at %v", at)
			}
		})
	}
}
