package sendspin

import (
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sendspin/sendspin-go/pkg/protocol"
	"github.com/gorilla/websocket"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

const loud = 10000

// room is a session playing to the speaker's backgrounds, in a house that answers whether it is alone
// with alone, at once.
type room struct {
	s     *session
	bg    *speaker.Arbiter
	alone bool
}

func playingRoom(t *testing.T, onTurn config.OnTurn) *room {
	t.Helper()
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	if err := config.Set().Media().OnTurn(onTurn); err != nil {
		t.Fatal(err)
	}

	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })

	o := newOut(speaker.New())
	r := &room{bg: &speaker.Arbiter{}, alone: true}
	o.ask = func() { o.setGrouped(!r.alone) }
	r.s = newSession(conn, o, r.bg, "Test", func(string) {})
	r.start()
	if got := r.heard(); got != loud {
		t.Fatalf("before any turn the room plays at %d, want %d", got, loud)
	}
	return r
}

// start is a stream/start from the server.
func (r *room) start() {
	r.s.began(protocol.StreamStart{Player: &protocol.StreamStartPlayer{
		Codec: "pcm", SampleRate: speaker.Rate, Channels: speaker.Channels, BitDepth: speaker.Bits,
	}})
}

func (r *room) call()   { r.bg.Duck("turn", true) }
func (r *room) hangUp() { r.bg.Duck("turn", false) }

// heard is the level the room plays at once any ramp is over: audio is queued where the card has got
// to, and rendered.
func (r *room) heard() int {
	o := r.s.out
	o.mu.Lock()
	from := o.played + speaker.Rate
	o.anchored, o.frame, o.at = true, from, 0
	o.mu.Unlock()

	o.write(0, tone(2*duckFrames, loud))
	buf := rendered(o, from, 2*duckFrames)
	return int(buf[len(buf)-1])
}

func (r *room) lowered() int {
	return int(loud * math.Pow(10, float64(config.DefaultDuckDB)/20))
}

func (r *room) wants(t *testing.T, what string, want int) {
	t.Helper()
	if got := r.heard(); got < want-1 || got > want+1 {
		t.Errorf("%s: the room plays at %d, want %d", what, got, want)
	}
}

func TestACallWithNothingSaidPausesAndCarriesOn(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.call()
	r.wants(t, "called", 0)
	r.hangUp()
	r.wants(t, "nothing said", loud)
}

// Silent, the stream is used up as it plays: what comes out afterwards is what the server timed for then.
func TestTheStreamKeepsItsPlaceWhileSilent(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	o := r.s.out

	o.mu.Lock()
	from := o.played + speaker.Rate
	o.anchored, o.frame, o.at = true, from, 0
	o.mu.Unlock()
	const period = 1024
	o.write(0, tone(4*period, 100))
	o.write(microsFor(4*period)+1, tone(4*period, 200)) // +1: the division rounds down

	r.call()
	for i := range uint64(4) {
		// The ramp down is over within the first three periods.
		if buf := rendered(o, from+i*period, period); i == 3 && (buf[0] != 0 || buf[len(buf)-1] != 0) {
			t.Errorf("under the turn the room plays %d, want silence", buf[0])
		}
	}
	r.hangUp()
	buf := rendered(o, from+4*period, 4*period)
	if got := buf[len(buf)-1]; got != 200 {
		t.Errorf("after the turn the room plays %d, want the audio timed for now, 200", got)
	}
}

func TestACallThatStopsTheMusicResumesNothing(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.call()
	r.s.ended() // "stop": the server ends the stream
	r.hangUp()

	if r.bg.Playing() != nil {
		t.Error("the stream is still on the speaker")
	}
	if n := r.s.out.queuedMs(); n != 0 {
		t.Errorf("%d ms are still queued", n)
	}
	buf := rendered(r.s.out, r.s.out.played+speaker.Rate, duckFrames)
	if buf[0] != 0 || buf[len(buf)-1] != 0 {
		t.Error("something still plays")
	}
}

func TestMusicStartedInTheTurnIsHeard(t *testing.T) {
	t.Run("after the old stream ended", func(t *testing.T) {
		r := playingRoom(t, config.OnTurnPause)
		r.call()
		r.s.ended()
		r.start()
		r.wants(t, "new music, turn still on", r.lowered())
		r.hangUp()
		r.wants(t, "turn over", loud)
	})
	t.Run("replacing it with no end", func(t *testing.T) {
		r := playingRoom(t, config.OnTurnPause)
		r.call()
		r.start()
		r.wants(t, "new music, turn still on", r.lowered())
		r.hangUp()
		r.wants(t, "turn over", loud)
	})
	t.Run("on the same stream after a clear", func(t *testing.T) {
		r := playingRoom(t, config.OnTurnPause)
		r.call()
		r.s.cleared()
		r.wants(t, "after the clear, turn still on", r.lowered())
		r.hangUp()
		r.wants(t, "turn over", loud)
	})
	t.Run("after the turn", func(t *testing.T) {
		r := playingRoom(t, config.OnTurnPause)
		r.call()
		r.s.ended()
		r.hangUp()
		r.start()
		r.wants(t, "new music", loud)
	})
}

// A follow-up question, the reply before it and a second wake are all one turn to the speaker: the
// room stays silent through them, and the one end of it lets go.
func TestAFollowUpAndASecondCallKeepTheSilenceAndLeaveNothingHeld(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.call()
	r.bg.Duck("reply 0x1", true)
	r.wants(t, "the reply", 0)
	r.bg.Duck("reply 0x1", false)
	r.wants(t, "the follow-up", 0)
	r.call()
	r.wants(t, "called again", 0)
	r.hangUp()
	r.wants(t, "over", loud)

	r.call()
	r.wants(t, "the next turn", 0)
	r.hangUp()
	r.wants(t, "over again", loud)
}

func TestANearMissOnlyTurnsTheRoomDown(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.bg.Duck("near miss", true)
	r.wants(t, "a near miss", r.lowered())
	r.call()
	r.wants(t, "then the word", 0)
	r.hangUp()
	r.wants(t, "the near miss still on", r.lowered())
	r.bg.Duck("near miss", false)
	r.wants(t, "over", loud)
}

func TestOtherAskersOnlyTurnTheRoomDown(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	for _, why := range []string{"ring", "talk back", "announcement 0x1"} {
		r.bg.Duck(why, true)
		r.wants(t, why, r.lowered())
		r.bg.Duck(why, false)
	}
}

func TestARoomInAGroupIsOnlyTurnedDown(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.alone = false
	r.call()
	r.wants(t, "grouped", r.lowered())
	r.hangUp()
	r.wants(t, "over", loud)

	// Grouped since it was last asked: the turn asks again and the room comes back.
	r.alone = true
	r.call()
	r.wants(t, "alone", 0)
	r.alone = false
	r.s.out.askGroup()
	r.wants(t, "joined by another", r.lowered())
}

// Pause was chosen: a room that has had no answer about its group pauses.
func TestARoomWithNoAnswerAboutItsGroupPauses(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.s.out.ask = func() {} // still on its way, or never coming
	r.call()
	r.wants(t, "no answer", 0)
}

// An output nobody can ask about, as Snapcast's, is only ever turned down.
func TestAnOutputThatCannotAskIsOnlyTurnedDown(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.s.out.ask = nil
	r.call()
	r.wants(t, "snapcast", r.lowered())
}

func TestSetToDuckTheRoomIsOnlyTurnedDown(t *testing.T) {
	r := playingRoom(t, config.OnTurnDuck)
	r.call()
	r.wants(t, "set to duck", r.lowered())
}

// The setting changed in the middle of a turn leaves nothing held, either way.
func TestTheSettingChangedDuringATurn(t *testing.T) {
	for _, c := range []struct {
		from, to config.OnTurn
	}{{config.OnTurnPause, config.OnTurnDuck}, {config.OnTurnDuck, config.OnTurnPause}} {
		t.Run(string(c.from)+" to "+string(c.to), func(t *testing.T) {
			r := playingRoom(t, c.from)
			r.call()
			if err := config.Set().Media().OnTurn(c.to); err != nil {
				t.Fatal(err)
			}
			r.hangUp()
			r.wants(t, "over", loud)
		})
	}
}

func TestAConnectionLostWhileSilentHoldsNothing(t *testing.T) {
	r := playingRoom(t, config.OnTurnPause)
	r.call()
	r.s.finish()

	// The next connection plays to the same output, during the same turn and after it.
	r.start()
	r.wants(t, "reconnected, turn still on", r.lowered())
	r.hangUp()
	r.wants(t, "over", loud)
}

// Asks made while an answer is on its way become one more question, and an answer that cannot be had
// reads as no group.
func TestCompanyAsksOnceMoreAfterTheAnswerOnItsWay(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	told := make(chan bool, 4)
	c := &company{
		of: func() (bool, bool) {
			n := asked.Add(1)
			<-release
			return false, n == 1
		},
		tell: func(grouped bool) { told <- grouped },
	}
	c.ask()
	c.ask()
	c.ask()
	release <- struct{}{}
	release <- struct{}{}

	for i, want := range []bool{true, false} {
		select {
		case got := <-told:
			if got != want {
				t.Errorf("answer %d: grouped %v, want %v", i, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("answer %d never came", i)
		}
	}
	if n := asked.Load(); n != 2 {
		t.Errorf("asked %d times, want twice", n)
	}
}
