//go:build linux && !dot && !panel

package screen

import (
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

var windowT0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// windowAt is the time ms milliseconds into the test's clock.
func windowAt(ms int) time.Time { return windowT0.Add(time.Duration(ms) * time.Millisecond) }

// sayInto has w say its windows into the slice it returns.
func sayInto(w *frameWindow) *[]windowLine {
	said := new([]windowLine)
	w.say = func(l windowLine) { *said = append(*said, l) }
	return said
}

// A window is up to a second of gaps between frames; what runs on goes in the next, and the percentiles
// are of the gaps.
func TestFrameWindowIsASecond(t *testing.T) {
	var w frameWindow
	said := sayInto(&w)
	for k := 0; k <= 60; k++ {
		w.note(5, windowAt(1000+20*k))
	}
	if len(*said) != 1 {
		t.Fatalf("%d windows said, want 1: %+v", len(*said), *said)
	}
	if l := (*said)[0]; l.Tag != 5 || l.N != 50 || l.P50 != 20 || l.P95 != 20 || l.Max != 20 || l.Late != 0 || l.Pauses != 0 || l.Sum != 1000 {
		t.Errorf("window: %+v", l)
	}
	w.note(0, windowAt(3000))
	if len(*said) != 2 || (*said)[1].N != 10 {
		t.Errorf("the rest of the frames was said as %+v, want 10 gaps once the frames stopped", (*said)[1:])
	}
}

// A late frame, a pause, and no tag: the late one is counted, the pause is not a frame but is told, and
// frames with no tag are not counted at all.
func TestFrameWindowCountsLateFramesAndPauses(t *testing.T) {
	var w frameWindow
	said := sayInto(&w)
	for _, ms := range []int{5000, 5010, 5060, 5070, 6000, 6010} {
		w.note(7, windowAt(ms))
	}
	if len(*said) != 1 {
		t.Fatalf("%d windows said, want the first, closed by the pause: %+v", len(*said), *said)
	}
	if l := (*said)[0]; l.N != 3 || l.P50 != 10 || l.P95 != 50 || l.Max != 50 || l.Late != 1 || l.Pauses != 0 {
		t.Errorf("window before the pause: %+v", l)
	}
	w.note(0, windowAt(6020))
	if len(*said) != 2 || (*said)[1].N != 1 || (*said)[1].Pauses != 1 || (*said)[1].Sum != 10 {
		t.Errorf("window after the pause: %+v", (*said)[1:])
	}

	var none frameWindow
	nothing := sayInto(&none)
	for _, ms := range []int{100, 117, 133, 150, 9000, 9017} {
		none.note(0, windowAt(ms))
	}
	if len(*nothing) != 0 {
		t.Errorf("frames with no tag were counted: %+v", *nothing)
	}
}

// A new tag closes the window of the one before.
func TestFrameWindowEndsWithItsTag(t *testing.T) {
	var w frameWindow
	said := sayInto(&w)
	w.note(3, windowAt(100))
	w.note(3, windowAt(116))
	w.note(3, windowAt(133))
	w.note(4, windowAt(150))
	w.note(4, windowAt(166))
	w.note(0, windowAt(183))
	s := *said
	if len(s) != 2 || s[0].Tag != 3 || s[0].N != 2 || s[1].Tag != 4 || s[1].N != 2 {
		t.Errorf("windows: %+v, want two gaps each for tags 3 and 4", s)
	}
}

// Presents of an overlay with a tag are counted with the switch on: nothing is, with it off.
func TestPresentCountsTaggedFramesOnlyWithTheSwitch(t *testing.T) {
	overlay := func(tag uint32) *gpu.Overlay {
		return &gpu.Overlay{
			Frame:  gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }"},
			Params: [][4]float32{{1, 2, 3, 4}},
			Tag:    tag,
		}
	}
	for name, value := range map[string]string{"off": "", "on": "1"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(gpu.StatsEnv, value)
			d, log := gpuDevice(t, gputest.Config{Panel: "4x8"})
			said := sayInto(&d.frames.win)
			for range 4 {
				d.SetOverlay(overlay(19))
				if err := d.Present(); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.Present(); err != nil { // no overlay, no tag: the frames stopped
				t.Fatal(err)
			}
			s := *said
			switch {
			case value == "" && len(s) != 0:
				t.Errorf("switch off: %+v said", s)
			case value == "1" && (len(s) != 1 || s[0].Tag != 19 || s[0].N != 3):
				t.Errorf("switch on: %+v, want one window of 3 gaps for tag 19", s)
			}
			if n := len(log.Ops("fxpresent")); n != 4 {
				t.Errorf("%d effect presents reached the helper, want 4", n)
			}
		})
	}
}
