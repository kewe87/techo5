package nearest

import (
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/announce"
	"github.com/HuskerMinion/techo5/echod/internal/feature/wakeword"
)

// Joining on a near miss.
//
// The wake word model scores a voice beside a device a little under the cutoff often enough, while a
// device across the room scores the same word well over it and hears next to nothing of it: the far one
// claims the word, waits, hears nothing and answers. So a claim from a device sure of the word is also a
// question to the others: did you nearly hear it? One that did measures how clearly it heard it, as for
// any wake word, and claims it too if that beats the claim, inside the other's window. From there it is
// the ordinary decision.
//
// Only a sure claim asks: never an unsure one, nor one made on a near miss, so two devices that nearly
// heard a word wake neither each other nor themselves. A device whose claim cannot win stays quiet, with
// nothing sent, no sound and no light; so does one that is late, or whose claim did not get through,
// and the device that was sure answers as before.

// NearMiss is a wake word this device heard just under its cutoff, not long ago (detect's NearPeak).
type NearMiss struct {
	Peak, Cutoff float64
	At           time.Time // when it peaked

	// Take is run before the turn opens, if this device answers.
	Take func()
}

// detected is the device's own near misses. feature/detect sets it, which this package cannot import.
var detected atomic.Pointer[func(slot int) (NearMiss, bool)]

// SetNearMiss is feature/detect saying what a slot nearly heard, if that may be claimed now.
func SetNearMiss(f func(slot int) (NearMiss, bool)) { detected.Store(&f) }

const (
	// nearPoll is how often a device asked about a word looks again: it may still be scoring it, or
	// still hearing it, as the other's claim arrives.
	nearPoll = 40 * time.Millisecond

	// sameWord is how close to a claim of this device's own the same wake word is still that one.
	sameWord = time.Second
)

// nearLookup is where this device's near misses come from, nil with nowhere to ask.
func (n *Nearest) nearLookup() func(slot int) (NearMiss, bool) {
	if n.nearMiss != nil {
		return n.nearMiss
	}
	if f := detected.Load(); f != nil {
		return *f
	}
	return nil
}

// joinNear is a claim from another device that this one may have nearly heard the word of. It looks
// for a while: as long as a claim made here can still reach the other inside its window.
func (n *Nearest) joinNear(c claim) {
	if c.Near || c.Withdrawn || c.Word == "" || strings.HasPrefix(c.Word, unsurePrefix) ||
		n.nearLookup() == nil || !config.Get().Nearest.NearMiss() || n.closed() != "" {
		return
	}
	for slot := range wakeword.Slots {
		if n.wakeWord(slot) != c.Word {
			continue
		}
		until := n.now().Add(config.Get().Nearest.Window() - nearPoll)
		n.after(0, func() { n.tryNear(c, slot, until, nil) })
		return
	}
}

// outheard is a near miss that did not beat the claim it was looked up for, for the log.
type outheard struct{ peak, cutoff, score float64 }

// tryNear claims slot's near miss if there is one heard more clearly here than by any claim so far, and
// looks again until until otherwise.
func (n *Nearest) tryNear(c claim, slot int, until time.Time, seen *outheard) {
	n.mu.Lock()
	taking := n.takingPart(c.Word)
	n.mu.Unlock()
	if taking || n.busy() || !n.canAnswer(slot) {
		return
	}
	if miss, ok := n.nearLookup()(slot); ok {
		peers := hearing(n.peers())
		if len(peers) == 0 {
			return
		}
		mine := n.nearClaim(c.Word, slot, miss, peers)
		n.mu.Lock()
		_, beaten := n.bestSince(miss.At.Add(-mine.window), mine.claim)
		// An offset is no hearing: a device that measured nothing of the word stays quiet.
		wins := !beaten && mine.clarity > 0
		if wins && n.takingPart(c.Word) {
			n.mu.Unlock()
			return
		}
		if wins {
			n.mine, n.skipped = mine, ""
		}
		n.mu.Unlock()
		if wins {
			slog.Info("nearest device: joining on a near miss", "word", c.Word, "peak", miss.Peak, "cutoff", miss.Cutoff,
				"mine", round(mine.Score), "theirs", round(c.Score), "by", c.From)
			n.claimNear(slot, miss, mine, peers)
			return
		}
		seen = &outheard{peak: miss.Peak, cutoff: miss.Cutoff, score: mine.Score}
	}
	if n.now().Before(until) {
		n.after(nearPoll, func() { n.tryNear(c, slot, until, seen) })
		return
	}
	if seen != nil {
		slog.Info("nearest device: nearly heard the word but no better, staying quiet", "word", c.Word,
			"peak", seen.peak, "cutoff", seen.cutoff, "mine", round(seen.score), "theirs", round(c.Score), "by", c.From)
	}
}

// takingPart is whether this device already has a claim for word, or one for any word still to be
// decided. Called with the lock held.
func (n *Nearest) takingPart(word string) bool {
	m := n.mine
	if m == nil {
		return false
	}
	now := n.now()
	return !m.decided && now.Sub(m.made) < kept || m.Word == word && now.Sub(m.at) < sameWord
}

// nearClaim is the claim this device would make for its near miss, weighed as a wake word's.
func (n *Nearest) nearClaim(word string, slot int, miss NearMiss, peers []announce.Peer) *pending {
	c := config.Get()
	clarity := n.score()
	return &pending{
		claim: claim{From: c.Device.Name, Turn: newTurn(), Word: word, Near: true,
			Score: clarity + float64(c.Nearest.Offset) + n.lead(true), Mean: n.measured(true)},
		at:      miss.At,
		window:  c.Nearest.Window(),
		wake:    true,
		slot:    slot,
		clarity: clarity,
		peers:   len(peers),
		told:    min(len(peers), maxPeers),
		made:    n.now(),
	}
}

// claimNear sends a near miss's claim and decides it after the window as any other. No wake sound goes
// ahead of that: the turn plays it if this device answers.
func (n *Nearest) claimNear(slot int, miss NearMiss, mine *pending, peers []announce.Peer) {
	n.fanout(peers, mine)
	open := func(at time.Time, score float64, chimed time.Time, overTurn bool) {
		if miss.Take != nil {
			miss.Take()
		}
		n.won(slot, at, score, chimed, overTurn)
	}
	can := func() bool { return n.canAnswer(slot) }
	n.after(mine.window, func() { n.decide(mine.Word, mine, can, open) })
}

// sent is one of mine's sends over, with whether that device got the claim.
func (n *Nearest) sent(mine *pending, to string, got bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	mine.posted++
	if mine.got == nil {
		mine.got = map[string]bool{}
	}
	mine.got[strings.ToLower(to)] = got
}

// unreached names a device that claimed mine's word for sure since from and has not got mine's claim,
// "" when all of them have; waiting is whether its send is still under way. Called with the lock held.
func (n *Nearest) unreached(from time.Time, mine *pending) (name string, waiting bool) {
	for _, a := range n.others {
		if a.at.Before(from) || a.Word != mine.Word || a.Near || a.Withdrawn {
			continue
		}
		got, done := mine.got[strings.ToLower(a.From)]
		if done && got {
			continue
		}
		if done {
			return a.From, false
		}
		name, waiting = a.From, true
	}
	return name, waiting
}
