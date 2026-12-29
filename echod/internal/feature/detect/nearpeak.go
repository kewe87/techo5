package detect

import "time"

// nearRecall is how long a peak under the cutoff is still the word just said: long enough for another
// device that heard it for sure to have said so (feature/nearest), short enough not to be some other sound.
const nearRecall = time.Second

// NearPeak is the highest slot n has scored in the last nearRecall without firing, if that is NearMiss or
// more, with when it did and the cutoff it fell short of. It is read while the utterance is still running:
// the near miss line comes NearMissSettle after the peak, which is too late for anything that has to
// answer the same word. Nothing while a detection is being held or the slot is settling.
func (e *Engine) NearPeak(n int, now time.Time) (peak, cutoff float64, at time.Time, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if n < 0 || n >= len(e.slots) {
		return 0, 0, time.Time{}, false
	}
	s := &e.slots[n]
	if !s.loaded || s.holding || now.Before(s.quiet) || s.recentAt.IsZero() || now.Sub(s.recentAt) > nearRecall {
		return 0, 0, time.Time{}, false
	}
	return s.recent, s.recentCutoff, s.recentAt, true
}

// TakeNear is slot n's near miss taken as the wake word after all. The slot settles as after a detection,
// so the rest of the same utterance neither fires nor is reported as a near miss.
func (e *Engine) TakeNear(n int, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if n < 0 || n >= len(e.slots) {
		return
	}
	s := &e.slots[n]
	s.recent, s.recentAt, s.peak, s.candidate = 0, time.Time{}, 0, false
	if until := now.Add(Refractory); s.quiet.Before(until) {
		s.quiet = until
	}
}
