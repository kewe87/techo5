package nearest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/announce"
)

// room is several devices of one house on one clock, with their claims carried between them.
type room struct {
	now     time.Time
	due     []timer
	devices []*device

	// transit is how long a claim takes from the first name to the second, reply how long the answer to
	// it takes back, and lost the ones that never arrive.
	transit, reply map[[2]string]time.Duration
	lost           map[[2]string]bool
}

type timer struct {
	at time.Time
	f  func()
}

// device is a house in a room: what it nearly heard, and the claims it sent.
type device struct {
	*house
	name string
	// miss is what it nearly heard, nil for nothing, from missFrom on.
	miss     *NearMiss
	missFrom time.Time
	taken    int
	claims   []claim
}

func (r *room) after(d time.Duration, f func()) {
	r.due = append(r.due, timer{r.now.Add(d), f})
}

// run lets d go by, doing what falls due in its order.
func (r *room) run(d time.Duration) {
	end := r.now.Add(d)
	for {
		next := -1
		for i, t := range r.due {
			if !t.at.After(end) && (next < 0 || t.at.Before(r.due[next].at)) {
				next = i
			}
		}
		if next < 0 {
			break
		}
		t := r.due[next]
		r.due = append(r.due[:next], r.due[next+1:]...)
		if t.at.After(r.now) {
			r.now = t.at
		}
		for _, dv := range r.devices {
			dv.house.now = r.now
		}
		t.f()
	}
	r.now = end
	for _, dv := range r.devices {
		dv.house.now = r.now
	}
}

func newRoom(t *testing.T, names ...string) *room {
	t.Helper()
	r := &room{now: time.Date(2026, 10, 17, 7, 0, 0, 0, time.UTC),
		transit: map[[2]string]time.Duration{}, reply: map[[2]string]time.Duration{}, lost: map[[2]string]bool{}}
	for _, name := range names {
		d := &device{house: newHouse(t), name: name}
		n := d.n
		n.now = func() time.Time { return r.now }
		n.after = r.after
		n.nearMiss = func(slot int) (NearMiss, bool) {
			if slot != 0 || d.miss == nil || r.now.Before(d.missFrom) {
				return NearMiss{}, false
			}
			m := *d.miss
			m.Take = func() { d.taken++ }
			return m, true
		}
		n.peers = func() []announce.Peer {
			var out []announce.Peer
			for _, o := range r.devices {
				if o != d {
					out = append(out, announce.Peer{Name: o.name, Address: "192.0.2.1", Port: 8181})
				}
			}
			return out
		}
		n.fanout = func(peers []announce.Peer, mine *pending) {
			// The device's name, which in a test every house shares through the one config.
			mine.From = d.name
			d.claims = append(d.claims, mine.claim)
			for _, o := range r.devices {
				if o == d {
					continue
				}
				way := [2]string{d.name, o.name}
				c := mine.claim
				r.after(r.transit[way], func() {
					if r.lost[way] {
						n.sent(mine, o.name, false)
						return
					}
					answered := o.n.took(c)
					r.after(r.reply[way], func() {
						if answered {
							n.answeredElsewhere(mine, o.name)
						}
						n.sent(mine, o.name, true)
					})
				})
			}
		}
		r.devices = append(r.devices, d)
	}
	return r
}

func (r *room) get(name string) *device {
	for _, d := range r.devices {
		if d.name == name {
			return d
		}
	}
	return nil
}

// hears is d nearly hearing the word now: peak under cutoff, standing out from its room by clarity.
func (d *device) hears(r *room, peak, cutoff, clarity float64) {
	d.miss = &NearMiss{Peak: peak, Cutoff: cutoff, At: r.now}
	d.missFrom = r.now
	d.n.score = func() float64 { return clarity }
}

// sure is d hearing the word over its cutoff now, standing out by clarity.
func (d *device) sure(clarity float64) {
	d.n.score = func() float64 { return clarity }
	d.n.Woke(0)
}

func (d *device) answered(t *testing.T, want int, why string) {
	t.Helper()
	if len(d.opened) != want {
		t.Errorf("%s: %s opened %d turns, want %d", why, d.name, len(d.opened), want)
	}
}

// The two cases seen at home: the device across the room scored the word well over its cutoff and heard
// nothing of it, the one somebody stood at scored it just under.
func TestTheDeviceThatNearlyHeardAnswers(t *testing.T) {
	for _, c := range []struct {
		name            string
		peak, cutoff    float64
		clarity, theirs float64
	}{
		{"first", 0.547, 0.7, 15.3, 0},
		{"second", 0.607, 0.7, 6, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRoom(t, "Far", "Near")
			far, near := r.get("Far"), r.get("Near")
			said := r.now
			near.hears(r, c.peak, c.cutoff, c.clarity)
			far.sure(c.theirs)
			r.run(time.Second)

			far.answered(t, 0, "heard better by a device that nearly heard it")
			near.answered(t, 1, "heard it better")
			if len(near.opened) == 1 && !near.opened[0].Equal(said) {
				t.Errorf("opened from %v, want the word at %v", near.opened[0], said)
			}
			if near.taken != 1 || len(near.chimes) != 0 {
				t.Errorf("taken %d times, chimed early %d; want taken once and no sound ahead of the turn", near.taken, len(near.chimes))
			}
			if len(near.claims) != 1 || !near.claims[0].Near || far.claims[0].Near {
				t.Errorf("claims: near %+v, far %+v", near.claims, far.claims)
			}
		})
	}
}

// The word may still be being scored as the other's claim arrives.
func TestANearMissThatComesAfterTheClaimStillJoins(t *testing.T) {
	r := newRoom(t, "Far", "Near")
	far, near := r.get("Far"), r.get("Near")
	far.sure(0)
	r.run(150 * time.Millisecond)
	near.hears(r, 0.55, 0.7, 12)
	r.run(time.Second)
	far.answered(t, 0, "late near miss inside the window")
	near.answered(t, 1, "late near miss inside the window")
}

func TestANearMissNoBetterStaysQuiet(t *testing.T) {
	for _, c := range []struct {
		name            string
		clarity, theirs float64
		offset          int
	}{
		{"heard worse", 8, 20, 0},
		{"nothing heard", 0, 0, 0},
		{"nothing heard, raised by an offset", 0, 0, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRoom(t, "Far", "Near")
			far, near := r.get("Far"), r.get("Near")
			near.hears(r, 0.6, 0.7, c.clarity)
			far.sure(c.theirs)
			// The offset is in the config the two share: set once the far claim is made, it is the near
			// device's alone.
			if err := config.Set().Nearest().Offset(c.offset); err != nil {
				t.Fatal(err)
			}
			r.run(time.Second)
			far.answered(t, 1, c.name)
			near.answered(t, 0, c.name)
			if len(near.claims) != 0 || len(near.chimes) != 0 || near.taken != 0 || near.at0 != 0 {
				t.Errorf("not quiet: %d claims, %d chimes, taken %d", len(near.claims), len(near.chimes), near.taken)
			}
		})
	}
}

// Without a device that heard it for sure, a near miss is what it always was: nothing.
func TestANearMissAloneWakesNothing(t *testing.T) {
	r := newRoom(t, "One", "Two")
	one, two := r.get("One"), r.get("Two")
	one.hears(r, 0.6, 0.7, 20)
	two.hears(r, 0.65, 0.7, 10)
	r.run(time.Second)
	one.answered(t, 0, "no claim from anybody")
	two.answered(t, 0, "no claim from anybody")

	// An unsure claim, a withdrawn one and one made on a near miss ask nobody.
	for _, c := range []claim{
		{From: "Two", Turn: "a", Word: unsurePrefix + "okay_nabu", Score: 1},
		{From: "Two", Turn: "b", Word: "okay_nabu", Score: 1, Withdrawn: true},
		{From: "Two", Turn: "c", Word: "okay_nabu", Score: 1, Near: true},
		{From: "Two", Turn: "d", Word: "another_word", Score: 1},
	} {
		one.n.took(c)
	}
	r.run(time.Second)
	one.answered(t, 0, "no sure claim for the word")
	if len(one.claims) != 0 {
		t.Errorf("claimed %+v", one.claims)
	}
}

func TestOfTwoNearMissesTheClearerAnswersAlone(t *testing.T) {
	r := newRoom(t, "Far", "Near", "Nearer")
	far, near, nearer := r.get("Far"), r.get("Near"), r.get("Nearer")
	near.hears(r, 0.6, 0.7, 10)
	nearer.hears(r, 0.55, 0.7, 18)
	far.sure(0)
	r.run(time.Second)
	far.answered(t, 0, "two near misses")
	near.answered(t, 0, "two near misses")
	nearer.answered(t, 1, "two near misses")
}

func TestABusyDeviceDoesNotJoin(t *testing.T) {
	for name, set := range map[string]func(*device){
		"in a turn":     func(d *device) { d.n.busy = func() bool { return true } },
		"cannot answer": func(d *device) { d.n.canAnswer = func(int) bool { return false } },
		"off":           func(d *device) { d.n.enabled = false },
		// detect offers no near miss while muted or ringing (mayJoinNear).
		"muted": func(d *device) { d.miss = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoom(t, "Far", "Near")
			far, near := r.get("Far"), r.get("Near")
			near.hears(r, 0.6, 0.7, 20)
			set(near)
			far.sure(0)
			r.run(time.Second)
			far.answered(t, 1, name)
			near.answered(t, 0, name)
			if len(near.claims) != 0 {
				t.Errorf("claimed %+v", near.claims)
			}
		})
	}
}

// Late, one way or another, the device that was sure answers as before: never both, never neither.
func TestALateNearMissLeavesTheOtherToAnswer(t *testing.T) {
	way := [2]string{"Near", "Far"}
	for name, c := range map[string]struct {
		set    func(*room, *device)
		claims int
	}{
		"scored after the window": {func(r *room, near *device) { near.missFrom = r.now.Add(400 * time.Millisecond) }, 0},
		"claim arrives too late":  {func(r *room, _ *device) { r.transit[way] = 400 * time.Millisecond }, 1},
		"claim never arrives":     {func(r *room, _ *device) { r.lost[way] = true }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoom(t, "Far", "Near")
			far, near := r.get("Far"), r.get("Near")
			near.hears(r, 0.6, 0.7, 20)
			c.set(r, near)
			far.sure(0)
			r.run(2 * time.Second)
			far.answered(t, 1, name)
			near.answered(t, 0, name)
			if len(near.claims) != c.claims {
				t.Errorf("claimed %d times, want %d", len(near.claims), c.claims)
			}
		})
	}
}

// The claim got there in time and only the answer to it is slow: the other has stood down, so this one
// waits for the answer and opens.
func TestASlowAnswerToANearClaimIsWaitedFor(t *testing.T) {
	r := newRoom(t, "Far", "Near")
	far, near := r.get("Far"), r.get("Near")
	r.reply[[2]string{"Near", "Far"}] = 420 * time.Millisecond
	near.hears(r, 0.6, 0.7, 20)
	far.sure(0)
	r.run(2 * time.Second)
	far.answered(t, 0, "slow answer")
	near.answered(t, 1, "slow answer")
}

// Two devices sure of the word, one of which the near claim does not reach: that one answers, so this
// one must not.
func TestANearMissStaysQuietWhenOneSureDeviceIsNotReached(t *testing.T) {
	r := newRoom(t, "Far", "Other", "Near")
	far, other, near := r.get("Far"), r.get("Other"), r.get("Near")
	r.lost[[2]string{"Near", "Other"}] = true
	near.hears(r, 0.6, 0.7, 20)
	far.sure(1)
	other.sure(2)
	r.run(2 * time.Second)
	near.answered(t, 0, "one sure device not reached")
	if len(near.claims) != 1 {
		t.Errorf("claimed %d times, want once", len(near.claims))
	}
	if got := len(far.opened) + len(other.opened); got != 1 {
		t.Errorf("%d turns, want the clearer sure device alone", got)
	}
}

// A device on an older release sends claims without the field, and reads a near claim as any other.
func TestAnOlderDeviceUnderstandsANearClaim(t *testing.T) {
	type oldClaim struct {
		From      string   `json:"from"`
		Turn      string   `json:"turn"`
		Word      string   `json:"word,omitempty"`
		Score     float64  `json:"score"`
		Withdrawn bool     `json:"withdrawn,omitempty"`
		Confirmed bool     `json:"confirmed,omitempty"`
		Over      bool     `json:"over,omitempty"`
		Mean      *float64 `json:"mean,omitempty"`
	}
	r := newRoom(t, "Old", "Near")
	old, near := r.get("Old"), r.get("Near")
	old.n.nearMiss = func(int) (NearMiss, bool) { return NearMiss{}, false }
	near.hears(r, 0.6, 0.7, 20)
	old.sure(0)
	r.run(time.Second)
	old.answered(t, 0, "older sure device")
	near.answered(t, 1, "older sure device")

	sureBody, err := json.Marshal(old.claims[0])
	if err != nil || strings.Contains(string(sureBody), "near") {
		t.Errorf("a sure claim says %s, %v", sureBody, err)
	}
	nearBody, err := json.Marshal(near.claims[0])
	if err != nil {
		t.Fatal(err)
	}
	var read oldClaim
	if err := json.Unmarshal(nearBody, &read); err != nil || read.From != "Near" || read.Word != "okay_nabu" || read.Score != 20 {
		t.Errorf("an older device reads %+v, %v", read, err)
	}
}

func TestWithTheSwitchOffANearMissStaysOne(t *testing.T) {
	r := newRoom(t, "Far", "Near")
	far, near := r.get("Far"), r.get("Near")
	if err := config.Set().Nearest().NearMiss(false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := config.Set().Nearest().NearMiss(true); err != nil {
			t.Fatal(err)
		}
	})
	near.hears(r, 0.547, 0.7, 15.3)
	far.sure(0)
	r.run(time.Second)
	far.answered(t, 1, "switch off")
	near.answered(t, 0, "switch off")
	if len(near.claims) != 0 {
		t.Errorf("claimed %+v", near.claims)
	}
}

// The detector may yet score the same word over the cutoff: that claim takes the near one's place, and
// there is one turn, with its sound.
func TestAWordThatThenFiresOpensOnce(t *testing.T) {
	r := newRoom(t, "Far", "Near")
	far, near := r.get("Far"), r.get("Near")
	near.hears(r, 0.6, 0.7, 20)
	far.sure(0)
	r.run(100 * time.Millisecond)
	near.sure(20)
	r.run(time.Second)
	far.answered(t, 0, "fired after joining")
	near.answered(t, 1, "fired after joining")
	if len(near.chimes) != 1 || near.taken != 0 {
		t.Errorf("chimed %d times, near miss taken %d; want the ordinary wake's one sound", len(near.chimes), near.taken)
	}
}

// Confirm below nearest-device score holds for a near miss that wins as for any wake.
func TestAFaintNearWinIsAskedAbout(t *testing.T) {
	confirmBelow(t, true, 15)
	r := newRoom(t, "Far", "Near")
	far, near := r.get("Far"), r.get("Near")
	near.hears(r, 0.6, 0.7, 6)
	far.n.faint = func(int, time.Time, float64, bool) {}
	far.sure(0)
	r.run(time.Second)
	if len(near.faint) != 1 || len(near.opened) != 0 {
		t.Errorf("faint near win: asked %d times, opened %d", len(near.faint), len(near.opened))
	}
}
