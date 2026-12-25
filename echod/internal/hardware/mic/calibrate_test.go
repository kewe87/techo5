package mic

import (
	"bytes"
	"math"
	"slices"
	"testing"
)

// The values come as idme holds them: ASCII with a NUL at the end. What is missing, unreadable or not a
// microphone's trim leaves that microphone alone and no other.
func TestReadCalibration(t *testing.T) {
	fields := map[string]string{
		"miccal.0": "16691\x00",
		"miccal.1": "15560\x00",
		"miccal.2": "17853\n",
		"miccal.3": "garbage",
		"miccal.4": "8191",  // just under 0.5
		"miccal.5": "32769", // just over 2.0
		// miccal.6 is not there.
	}
	got := readCalibration(7, func(name string) string { return fields[name] })
	want := []int32{16691, 15560, 17853, calUnity, calUnity, calUnity, calUnity}
	if !slices.Equal(got, want) {
		t.Errorf("gains %v, want %v", got, want)
	}

	edges := readCalibration(2, func(name string) string {
		return map[string]string{"miccal.0": "8192", "miccal.1": "32768"}[name]
	})
	if !slices.Equal(edges, []int32{calLow, calHigh}) {
		t.Errorf("the ends of the range were refused: %v", edges)
	}
}

func TestCalibrate(t *testing.T) {
	mics := [][]int16{
		{1000, -1000, 0},
		{1000, -1000, 0},
		{30000, -30000, 100},
		{7, 7, 7},
	}
	calibrate(mics, []int32{calUnity * 3 / 2, calUnity / 2, calHigh})
	want := [][]int16{
		{1500, -1500, 0},
		{500, -500, 0},
		{math.MaxInt16, math.MinInt16, 200}, // clipped, not wrapped
		{7, 7, 7},                           // no gain for it
	}
	for m := range want {
		if !slices.Equal(mics[m], want[m]) {
			t.Errorf("mic %d: %v, want %v", m, mics[m], want[m])
		}
	}

	calibrate(mics, nil)
	if !slices.Equal(mics[0], want[0]) {
		t.Errorf("no gains changed the samples: %v", mics[0])
	}
}

// inputs records what a mix was handed, and is a mix of several.
type inputs struct{ got []int16 }

func (m *inputs) Mix(mics [][]int16) []int16 {
	m.got = m.got[:0]
	for _, ch := range mics {
		m.got = append(m.got, ch[0])
	}
	return append([]int16(nil), mics[0]...)
}

// The gains reach a mix of several microphones once, and leave the center microphone alone, and the raw
// frame that raw listeners, dumps and an external helper get.
func TestBroadcastAppliesCalibrationToMixesOfSeveral(t *testing.T) {
	const level = 1000
	s := testSource()
	s.cal = make([]int32, Mics)
	for m := range s.cal {
		s.cal[m] = calUnity * 3 / 2
	}

	heard := func(m Mixer) int16 {
		t.Helper()
		s.mixer = m
		frames, stop := s.Listen("calibration")
		defer stop()
		raws, stopRaw := s.ListenRaw()
		defer stopRaw()

		raw := rawFrame(level-1, false)
		was := bytes.Clone(raw)
		s.broadcast(raw)
		if !bytes.Equal(<-raws, was) {
			t.Error("the raw frame was changed")
		}
		return (<-frames)[0]
	}

	if got := heard(Average{}); got != level*3/2 {
		t.Errorf("average of all: %d, want %d, the gain once", got, level*3/2)
	}
	if got := heard(Center{}); got != level {
		t.Errorf("center mic: %d, want %d as captured", got, level)
	}
	in := &inputs{}
	heard(in)
	for m, v := range in.got {
		if v != level*3/2 {
			t.Errorf("a mix of several got %d from microphone %d, want %d", v, m, level*3/2)
		}
	}

	s.cal = nil
	if got := heard(Average{}); got != level {
		t.Errorf("without gains: %d, want %d", got, level)
	}
}
