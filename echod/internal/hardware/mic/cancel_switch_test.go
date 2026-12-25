package mic

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// The developer's switch sets the filter's length for the runs after it, and nothing else does: no file,
// or one that holds no length, leaves it as it is.
func TestTailSwitchSetsTheFilterLength(t *testing.T) {
	was := tailSwitch
	tailSwitch = filepath.Join(t.TempDir(), "aec-tail-ms")
	t.Cleanup(func() { tailSwitch = was })
	LongEchoPath = nil

	if got := tapsWanted(); got != cancelTaps {
		t.Fatalf("no switch: %d taps, want %d", got, cancelTaps)
	}
	for _, c := range []struct {
		holds string
		want  int
	}{
		{"128\n", 2048},
		{"200", 3200},
		{"64", cancelTaps},
		{"16", 256},
		{"256", cancelTapsJack},
		{"15", cancelTaps},
		{"257", cancelTaps},
		{"long", cancelTaps},
		{"", cancelTaps},
	} {
		if err := os.WriteFile(tailSwitch, []byte(c.holds), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := tapsWanted(); got != c.want {
			t.Errorf("switch holds %q: %d taps, want %d", c.holds, got, c.want)
		}
	}

	// It reaches the filter as the next run starts.
	if err := os.WriteFile(tailSwitch, []byte("128"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newCanceller()
	raw := rawFrame(0, true)
	c.apply(raw, Average{}.Mix(Decode(raw)))
	if got := c.filter.Load().Taps(); got != 2048 {
		t.Errorf("after a run started: %d taps, want 2048", got)
	}
}

// BenchmarkEchoTail is what the filter costs at the lengths the switch is for measuring, by itself: one
// op is 20 ms of audio.
func BenchmarkEchoTail(b *testing.B) {
	for _, ms := range []int{64, 128, 200} {
		b.Run(strconv.Itoa(ms)+"ms", func(b *testing.B) {
			f, err := newFilter(ms * Rate / 1000)
			if err != nil {
				b.Fatal(err)
			}
			mic, ref := make([]int16, FrameSamples), make([]int16, FrameSamples)
			for i := range ref {
				ref[i] = int16((i*7919)%16001 - 8000)
				mic[i] = int16((i*104729)%12001 - 6000)
			}
			for b.Loop() {
				if _, err := f.Process(mic, ref); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
