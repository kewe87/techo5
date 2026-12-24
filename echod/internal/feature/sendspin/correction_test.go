package sendspin

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
)

// naive is the queue as plain as it can be written: a repeated frame moves everything behind it. It is
// what out has to stay equal to, frame for frame, however it goes about it.
type naive struct {
	base, played, frame     uint64
	delay, at               int64
	drift                   float64
	corrected, serverMicros int64
	pcm                     []int16
}

func (m *naive) write(at int64, samples []int16) {
	frame := uint64(int64(m.frame)+(at-m.at)*speaker.Rate/1e6) + uint64(m.delay)
	if frame+uint64(len(samples)/speaker.Channels) <= m.played {
		return
	}
	if frame < m.played {
		samples = samples[(m.played-frame)*speaker.Channels:]
		frame = m.played
	}
	if len(m.pcm) == 0 {
		m.base = frame
	}
	if frame < m.base {
		m.pcm = slices.Concat(make([]int16, (m.base-frame)*speaker.Channels), m.pcm)
		m.base = frame
	}
	off := int(frame-m.base) * speaker.Channels
	for len(m.pcm) < off+len(samples) {
		m.pcm = append(m.pcm, 0)
	}
	copy(m.pcm[off:], samples)
}

func (m *naive) setDelay(n int64) {
	d := n - m.delay
	m.delay = n
	switch {
	case len(m.pcm) == 0:
	case d > 0:
		m.pcm = slices.Concat(make([]int16, int(d)*speaker.Channels), m.pcm)
	default:
		m.pcm = m.pcm[min(int(-d)*speaker.Channels, len(m.pcm)):]
	}
}

func (m *naive) render(from uint64, buf []int16) {
	m.played = max(m.played, from)
	if from > m.base {
		m.pcm = m.pcm[min(int(from-m.base)*speaker.Channels, len(m.pcm)):]
		m.base = from
	}
	if from < m.base {
		return
	}
	m.correct(from)
	copy(buf, m.pcm)
}

func (m *naive) correct(from uint64) {
	const ch = speaker.Channels
	if len(m.pcm) < 2*ch {
		return
	}
	want := int64(m.frame) + (m.serverMicros-m.at)*speaker.Rate/1e6
	off := float64(int64(from) - tailFrames - want)
	m.drift += (off - m.drift) * driftGain
	if off > maxSnap || off < -maxSnap {
		panic("the test does not re-anchor")
	}
	switch {
	case m.drift > snapBand:
		n := int(m.drift)
		m.pcm = slices.Concat(make([]int16, n*ch), m.pcm)
		m.frame += uint64(n)
		m.corrected += int64(n)
		m.drift = 0
	case m.drift < -snapBand:
		n := min(int(-m.drift), len(m.pcm)/ch-1)
		m.pcm = m.pcm[n*ch:]
		m.frame -= uint64(n)
		m.corrected -= int64(n)
		m.drift = 0
	case m.drift > driftBand:
		m.pcm = slices.Concat(m.pcm[:ch], m.pcm)
		m.frame++
		m.drift--
		m.corrected++
	case m.drift < -driftBand:
		m.pcm = m.pcm[ch:]
		m.frame--
		m.drift++
		m.corrected--
	}
}

func quiet(t testing.TB) {
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
}

// Repeats mixed with everything else that touches the queue: chunks appended, late, early and with
// gaps, frames skipped, the same frames asked for twice, the delay moved.
func TestCorrectedQueueStaysTheSameAsTheNaiveOne(t *testing.T) {
	quiet(t)
	const period = 64

	var repeats, inPlace, moved int
	for seed := range uint64(20) {
		r := rand.New(rand.NewPCG(seed, 1))
		o := anchored(t)
		m := &naive{base: o.base, played: o.played, frame: o.frame}
		o.now = func() int64 { return m.serverMicros }

		from, next, sample := uint64(1000), int64(0), int16(0)
		buf, want := frames(period), frames(period)
		lead := int64(0) // how far the server clock is from where the queue is, in frames
		for step := range 3000 {
			if r.IntN(3) == 0 || step == 0 {
				chunk := frames(1 + r.IntN(4*period))
				for i := range chunk {
					sample++
					chunk[i] = sample
				}
				at := next
				switch r.IntN(12) {
				case 0: // a gap
					at += int64(r.IntN(3 * period))
				case 1: // over what is queued, or before it
					at -= int64(r.IntN(8 * period))
				}
				// Never back, and never so far behind the card that everything after is late.
				next = max(next, at+int64(len(chunk)/speaker.Channels), int64(from)-int64(o.frame))
				us := microsFor(at)
				o.write(us, chunk)
				m.write(us, chunk)
			}
			if r.IntN(200) == 0 {
				ms := r.IntN(4)
				o.setDelay(ms)
				m.setDelay(int64(ms) * speaker.Rate / 1000)
			}
			switch r.IntN(20) {
			case 0: // the same frames again
			case 1:
				from += uint64(r.IntN(5 * period))
			default:
				from += period
			}
			if r.IntN(100) == 0 {
				lead = int64(r.IntN(7)-3) * driftBand
			}
			// The server's time for this render: off is -lead, near enough.
			m.serverMicros = microsFor(int64(from) - tailFrames - int64(m.frame) + lead)
			if r.IntN(300) == 0 {
				d := float64(r.IntN(3*snapBand) - 3*snapBand/2)
				o.drift, m.drift = d, d
			}

			before, head := m.corrected, len(o.pcm) > 0 && from > o.base
			clear(buf)
			clear(want)
			o.Render(from, buf)
			m.render(from, want)

			if m.corrected == before+1 {
				repeats++
				if head {
					inPlace++
				} else {
					moved++
				}
			}
			if !slices.Equal(buf, want) {
				t.Fatalf("seed %d step %d: played something else", seed, step)
			}
			if !slices.Equal(o.pcm, m.pcm) {
				t.Fatalf("seed %d step %d: queue differs, %d and %d samples", seed, step, len(o.pcm), len(m.pcm))
			}
			if o.base != m.base || o.frame != m.frame || o.drift != m.drift || o.corrected != m.corrected {
				t.Fatalf("seed %d step %d: base/frame/drift/corrected %d/%d/%v/%d, want %d/%d/%v/%d",
					seed, step, o.base, o.frame, o.drift, o.corrected, m.base, m.frame, m.drift, m.corrected)
			}
		}
	}
	// Both ways of repeating a frame have to have been through this.
	if inPlace < 100 || moved < 10 {
		t.Fatalf("%d repeats, %d after frames had left the front and %d without", repeats, inPlace, moved)
	}
}

// A period that repeats a frame must not cost a pass over everything queued: what is queued behind the
// head stays where it is in memory.
func TestRepeatingAFrameLeavesTheQueueInPlace(t *testing.T) {
	o := listening(t)
	o.write(0, ramp(10*speaker.Rate))
	from := uint64(1000)
	o.now = func() int64 { return microsFor(int64(from) - tailFrames - int64(o.frame)) }
	o.nextReport = 1 << 62
	buf := frames(480)
	o.Render(from, buf)
	last := &o.pcm[len(o.pcm)-1]

	for range 100 {
		from += 480
		o.drift = 2 * driftBand
		o.Render(from, buf)
		if &o.pcm[len(o.pcm)-1] != last {
			t.Fatalf("the queue was moved to repeat a frame")
		}
	}
	if o.corrected != 100 {
		t.Errorf("%d frames repeated, want one in each of the 100 periods", o.corrected)
	}
}

type lines struct {
	slog.Handler
	msgs *[]string
}

func (l lines) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelInfo }

func (l lines) Handle(_ context.Context, r slog.Record) error {
	*l.msgs = append(*l.msgs, r.Message)
	return nil
}

func TestTheCorrectionLineComesOnceAMinute(t *testing.T) {
	var msgs []string
	old := slog.Default()
	slog.SetDefault(slog.New(lines{msgs: &msgs}))
	t.Cleanup(func() { slog.SetDefault(old) })

	o := listening(t)
	const period = 480
	from := uint64(1000)
	o.now = func() int64 { return microsFor(int64(from) - tailFrames - int64(o.frame)) }
	buf := frames(period)
	at := int64(0) // where the next chunk goes, in frames after the anchor
	for ; from < 1000+3*60*speaker.Rate; from += period {
		if at < int64(from)-1000+speaker.Rate {
			o.write(microsFor(at), frames(10*speaker.Rate))
			at += 10 * speaker.Rate
		}
		o.Render(from, buf)
	}
	n := 0
	for _, m := range msgs {
		if m == "sendspin correction" {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d correction lines in three minutes, want 3", n)
	}
}

// A period with a repeated frame and 30 s queued, which is what a server with a large buffer leaves.
func BenchmarkRenderRepeatingAFrame(b *testing.B) {
	quiet(b)
	const period = 1024
	o := newOut(nil)
	o.ready, o.anchored, o.frame, o.played = true, true, 1000, 1000
	from := uint64(1000)
	o.now = func() int64 { return microsFor(int64(from) - tailFrames - int64(o.frame)) }
	o.write(0, frames(30*speaker.Rate))
	buf, chunk := frames(period), frames(period-1)
	o.Render(from, buf)

	b.ReportAllocs()
	for b.Loop() {
		from += period
		// What was played comes in again at the end, so the queue stays 30 s long.
		o.pcm = append(o.pcm, chunk...)
		o.drift = 2 * driftBand
		o.nextReport = 1 << 62
		o.Render(from, buf)
	}
	if o.corrected < int64(b.N) {
		b.Fatalf("%d frames repeated in %d periods", o.corrected, b.N)
	}
}
