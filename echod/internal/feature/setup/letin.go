package setup

// Whose asking a press answers. The device cannot tell one browser from another by looking at it, and
// a browser that is not the owner's may have asked first. So each asking has a short code, shown to the
// browser that asked and by the device (its screen, and Setup page asking in Home Assistant), and
// whoever answers can compare them. A device with no screen has nothing to show it on when its button
// is pressed: there, a second browser asking while one waits sends both away.

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"
)

// seesTheCode is whether whoever answers at the device sees the code of the browser asking; a variable,
// for tests.
var seesTheCode = hasScreen

const (
	// crowdedFor is how long nobody may ask after two browsers were sent away.
	crowdedFor = 30 * time.Second

	// sources is how many addresses' askings are kept count of.
	sources = 256
)

// tally is one address's askings that no press answered.
type tally struct {
	unanswered      int
	shutUntil, last time.Time
}

// shut is whether this address may not ask for now. Held with mu.
func (f *Feature) shut(source string, now time.Time) bool {
	t := f.asked[source]
	return t != nil && now.Before(t.shutUntil)
}

// count counts one asking against its address, and says whether that was one too many. Held with mu.
func (f *Feature) count(source string, now time.Time) (shutOut bool) {
	t := f.asked[source]
	if t == nil {
		if len(f.asked) >= sources {
			f.forgetOneSource(now)
		}
		t = &tally{}
		f.asked[source] = t
	}
	// A cool-off that is over starts the count afresh, as the page that refused it said.
	if !t.shutUntil.IsZero() && !now.Before(t.shutUntil) {
		*t = tally{}
	}
	t.unanswered++
	t.last = now
	if t.unanswered < tries {
		return false
	}
	t.shutUntil = now.Add(coolOff)
	return true
}

// forgetOneSource makes room: the address heard from longest ago, one shut out only when all are.
// Held with mu.
func (f *Feature) forgetOneSource(now time.Time) {
	oldest, oldestShut := "", true
	var at time.Time
	for source, t := range f.asked {
		shut := now.Before(t.shutUntil)
		if at.IsZero() || (oldestShut && !shut) || (shut == oldestShut && t.last.Before(at)) {
			oldest, oldestShut, at = source, shut, t.last
		}
	}
	delete(f.asked, oldest)
}

// Code is the code of the browser asking to be let in now, or "" when none is.
func (f *Feature) Code() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.waiting == "" || time.Now().After(f.waitingEnd) {
		return ""
	}
	return f.code
}

// crowded is whether two browsers were just sent away and nobody may ask yet.
func (f *Feature) crowded() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Now().Before(f.quietUntil)
}

// sentAway is whether this browser was waiting when another asked, and was sent away with it.
func (f *Feature) sentAway(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return token != "" && f.crowdedOut != "" && sameToken(token, f.crowdedOut)
}

// newCode is four digits: enough for a person to tell two askings apart. It is no secret.
func newCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "0000"
	}
	return fmt.Sprintf("%04d", n.Int64())
}
