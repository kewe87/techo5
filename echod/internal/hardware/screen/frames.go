//go:build !dot && !panel

package screen

import (
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// framesEvery is how often the frames shown are summed up in the log, when any were: a line every ten
// minutes is about 20 KB a day on the flash the log is on.
const framesEvery = 10 * time.Minute

// frameStats sums up the frames Present put on the panel: how many, how long each kept the screen
// busy (on the cores the turn onto the page, in the background; on the GPU the call itself, which
// returns once the helper has the canvas unless the lift needs the frame on the panel first), and
// which path drew them. Like the wake word's line it is what tells, on a
// device in use, whether the screen's path is the one it should be and what it costs.
type frameStats struct {
	since      time.Time
	count      int
	sum, worst time.Duration
	gpu, cores int
	// win counts the gaps between the frames the display tagged, with gpu.StatsOn.
	win frameWindow
}

// add counts a frame that took took to reach the panel, drawn by the GPU or by the cores, and writes
// the line once framesEvery has passed.
func (s *frameStats) add(took time.Duration, byGPU bool) {
	now := time.Now()
	if s.count == 0 {
		s.since = now.Add(-took)
	}
	s.count++
	s.sum += took
	s.worst = max(s.worst, took)
	if byGPU {
		s.gpu++
	} else {
		s.cores++
	}
	if now.Sub(s.since) < framesEvery {
		return
	}
	by := "cores"
	switch {
	case s.cores == 0:
		by = "gpu"
	case s.gpu != 0:
		by = "both"
	}
	slog.Info("screen frames", "count", s.count, "mean_ms", float64(s.sum.Microseconds())/float64(s.count)/1000,
		"worst_ms", float64(s.worst.Microseconds())/1000, "drawn_by", by)
	*s = frameStats{win: s.win}
}

// flip counts a frame Present ended, tagged tag by its overlay (gpu.Overlay.Tag), with the switch
// (gpu.StatsOn) on; with it off, or for tag 0, nothing.
func (s *frameStats) flip(tag uint32, now time.Time) {
	if !gpu.StatsOn() {
		return
	}
	s.win.note(tag, now)
}

// The window of the gaps between frames, as techo5-gpu counts its flips (tools/gpu): from the end of one
// Present to the end of the next, for the tag a frame has, up to windowSpan or until the tag changes or
// the frames stop; a gap past windowPause is a pause and not counted among the frames.
const (
	windowSpan  = time.Second
	windowMax   = 256
	windowLate  = 41700 * time.Microsecond
	windowPause = 500 * time.Millisecond
)

// windowLine is what a window says: the gaps in milliseconds, how many frames were late, how many pauses.
type windowLine struct {
	Tag                uint32
	N                  int
	P50, P95, Max, Sum float64
	Late, Pauses       int
}

type frameWindow struct {
	tag          uint32
	last, began  time.Time
	gaps         []float64
	late, pauses int
	// say writes a window's line; nil: the log.
	say func(windowLine)
}

// note counts a frame of tag that ended at now. Tag 0 is none: it closes the window of the frames before.
func (w *frameWindow) note(tag uint32, now time.Time) {
	if tag != w.tag {
		w.flush()
		w.tag = tag
		if tag == 0 {
			w.last = time.Time{}
		}
	}
	if tag == 0 {
		return
	}
	prev := w.last
	w.last = now
	if prev.IsZero() {
		return
	}
	gap := now.Sub(prev)
	if gap > windowPause {
		w.flush()
		w.pauses, w.began = 1, now
		return
	}
	if w.began.IsZero() {
		w.began = prev
	}
	w.gaps = append(w.gaps, float64(gap.Microseconds())/1000)
	if gap > windowLate {
		w.late++
	}
	if now.Sub(w.began) >= windowSpan || len(w.gaps) == windowMax {
		w.flush()
	}
}

// flush says the window, when a gap is in it, and starts the next.
func (w *frameWindow) flush() {
	if n := len(w.gaps); n > 0 {
		slices.Sort(w.gaps)
		var sum float64
		for _, g := range w.gaps {
			sum += g
		}
		l := windowLine{Tag: w.tag, N: n, P50: w.gaps[(n*50+99)/100-1], P95: w.gaps[(n*95+99)/100-1], Max: w.gaps[n-1],
			Sum: sum, Late: w.late, Pauses: w.pauses}
		if w.say != nil {
			w.say(l)
		} else {
			slog.Info("screen frames window", "tag", l.Tag, "n", l.N, "p50", tenth(l.P50), "p95", tenth(l.P95), "max", tenth(l.Max),
				"over41", l.Late, "gap", l.Pauses, "sum", math.Round(l.Sum))
		}
	}
	w.gaps, w.late, w.pauses, w.began = w.gaps[:0], 0, 0, time.Time{}
}

func tenth(ms float64) float64 { return math.Round(ms*10) / 10 }
