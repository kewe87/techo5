//go:build dot && !donut && !cannoli

package mic

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/lib/array"
)

// radarPorts is where each capture channel's microphone is on the Echo 2nd gen, degrees clockwise from
// the volume-down button, written out apart from the code under test: the ring's channels in this order
// at 36 mm, and channel 6 in the middle.
var radarPorts = [6]float64{150, 210, 270, 330, 30, 90}

// planeWave is bursts of noise from a far source at bearing, in 20 ms frames of the seven channels as
// radarPorts places them. It is made of sinusoids, each delayed exactly, so that nothing about the
// answer comes from interpolating samples.
func planeWave(bearing, seconds float64, seed uint64) [][][]int16 {
	const tones = 80
	r := rand.New(rand.NewPCG(seed, 11))
	var freq, phase [tones]float64
	for i := range freq {
		freq[i] = 500 + 5500*r.Float64()
		phase[i] = 2 * math.Pi * r.Float64()
	}
	at := func(t float64) float64 {
		var v float64
		for i := range freq {
			v += math.Cos(2*math.Pi*freq[i]*t + phase[i])
		}
		return v * 500
	}

	var delay [7]float64
	for ch, deg := range radarPorts {
		delay[ch] = -0.036 * math.Cos(array.Radians(deg-bearing)) / array.SpeedOfSound
	}

	var frames [][][]int16
	for n := 0; n < int(seconds*Rate)/FrameSamples; n++ {
		frame := make([][]int16, Mics)
		for ch := range frame {
			frame[ch] = make([]int16, FrameSamples)
			for i := range frame[ch] {
				t := float64(n*FrameSamples+i) / Rate
				v := r.NormFloat64() * 20
				// Bursts, so that there are onsets to find a talker by.
				if int(t/0.3)%2 == 1 {
					v += at(t - delay[ch])
				}
				frame[ch][i] = int16(v)
			}
		}
		frames = append(frames, frame)
	}
	return frames
}

// swapped is the frames with two ring channels changing places, which is a wrong channel map.
func swapped(frames [][][]int16, a, b int) [][][]int16 {
	out := make([][][]int16, len(frames))
	for i, f := range frames {
		out[i] = slices.Clone(f)
		out[i][a], out[i][b] = out[i][b], out[i][a]
	}
	return out
}

// onRadar runs the rest of the test with the Echo 2nd gen's array.
func onRadar(t *testing.T) {
	t.Helper()
	geometry, board := arrayGeometry, layout.Board
	arrayGeometry, layout.Board = boardGeometry(true), "radar"
	t.Cleanup(func() { arrayGeometry, layout.Board = geometry, board })
}

// heldLevel is the level of the superdirective mix held on beam, hearing frames.
func heldLevel(s *steered, beam int, frames [][][]int16) float64 {
	s.hold, s.beam = true, beam
	var out []int16
	for _, f := range frames {
		out = append(out, s.Mix(f)...)
	}
	return rms(out)
}

// rejection is how far below a source on the held beam's own bearing sources 90, 180 and 270 degrees off
// it come out, in dB, averaged over beams all round the ring. wrong rearranges the channels.
func rejection(wrong func([][][]int16) [][][]int16) float64 {
	var sum float64
	var n int
	s := newSteered()
	for beam := 0; beam < steerBeams; beam += 2 {
		own := float64(beam) * 360 / steerBeams
		on := heldLevel(s, beam, wrong(planeWave(own, 1.2, 5)))
		for _, off := range []float64{90, 180, 270} {
			sum += 20 * math.Log10(on/heldLevel(s, beam, wrong(planeWave(own+off, 1.2, 5))))
			n++
		}
	}
	return sum / float64(n)
}

func TestRadarMixPrefersItsOwnBearing(t *testing.T) {
	onRadar(t)

	right := rejection(func(f [][][]int16) [][][]int16 { return f })
	t.Logf("sources off the beam come out %.1f dB down", right)
	// 13 dB as measured here; a ring with two channels changing places manages 9 at best.
	if right < 11 {
		t.Errorf("sources off the beam come out %.1f dB down, want at least 11", right)
	}
	// The measure has to be able to tell a wrong channel map, or it proves nothing.
	for _, pair := range [][2]int{{0, 3}, {0, 1}} {
		wrong := rejection(func(f [][][]int16) [][][]int16 { return swapped(f, pair[0], pair[1]) })
		t.Logf("with channels %d and %d changing places: %.1f dB", pair[0], pair[1], wrong)
		if wrong > right-2 {
			t.Errorf("channels %d and %d changing places went unnoticed: %.1f dB against %.1f", pair[0], pair[1], wrong, right)
		}
	}
}

func TestRadarFinderFindsTheBearing(t *testing.T) {
	onRadar(t)

	missed := func(frames [][][]int16, deg float64) float64 {
		f := newFinder()
		for _, fr := range frames {
			f.lookRef(fr, nil, false)
		}
		if f.bearing < 0 {
			return 180
		}
		return math.Abs(math.Remainder(array.Degrees(f.bearing)-deg, 360))
	}
	var wrong int
	for _, deg := range []float64{0, 70, 150, 222, 300} {
		if d := missed(planeWave(deg, 2.4, uint64(deg)+1), deg); d > 10 {
			t.Errorf("source at %v°: %.0f° off", deg, d)
		}
		if missed(swapped(planeWave(deg, 2.4, uint64(deg)+1), 0, 3), deg) > 10 {
			wrong++
		}
	}
	if wrong == 0 {
		t.Error("channels 0 and 3 changing places went unnoticed from every side")
	}
}

// The two ring measurements agree: the delay and sum's, tapped on an Echo Dot 2nd gen and turned by
// facing.go's offset, and the geometry's, within the finder's own error.
func TestRadarGeometryMatchesTheDelayAndSumRing(t *testing.T) {
	g := boardGeometry(true)
	if len(g) != Mics || g[CenterMic] != (array.Vec{}) {
		t.Fatalf("geometry %v, want six on the ring and channel %d in the middle", g, CenterMic)
	}
	for ch := range Mics - 1 {
		ds := array.Degrees(firstMic+float64(ch)*micSpacing) - ringOffset + 360
		if d := math.Abs(math.Remainder(array.Degrees(g[ch].Bearing())-ds, 360)); d > 15 {
			t.Errorf("channel %d at %.0f°, the delay and sum has it at %.0f°", ch, array.Degrees(g[ch].Bearing()), math.Mod(ds, 360))
		}
		if r := g[ch].Len(); math.Abs(r-ringRadius) > 1e-9 {
			t.Errorf("channel %d is %.1f mm out, want %.1f", ch, r*1000, ringRadius*1000)
		}
	}
}

// The Echo 2nd gen is offered the superdirective mix beside the delay and sum it had, and its default
// stays. Its bearings are not yet places on the ring, so no direction is offered.
func TestRadarMixings(t *testing.T) {
	onRadar(t)

	var names []config.Mixing
	for _, m := range steeringMixes(arrayGeometry, Mics) {
		names = append(names, m.name)
	}
	if want := []config.Mixing{config.MixDelaySum, config.MixSuperdirective}; !slices.Equal(names, want) {
		t.Errorf("steering mixes %v, want %v", names, want)
	}
	if config.DefaultMixing != config.MixAll {
		t.Errorf("default %q", config.DefaultMixing)
	}
	if HasDirection() {
		t.Error("a direction is offered before the ring's orientation was checked")
	}

	s := testSource()
	s.SetMixing(config.MixAll)
	s.askedAt.Store(1)
	s.wantFacing.Store(true)
	s.findFacing(nil, planeWave(0, 0.02, 1)[0])
	if s.arrayFinder != nil {
		t.Error("the measured array's finder runs for a facing that is the delay and sum's")
	}
}

// The Echo Dot 2nd gen shares the build and is as it was.
func TestDot2HasNoGeometry(t *testing.T) {
	if layout.Radar() {
		t.Skip("running on an Echo 2nd gen")
	}
	if arrayGeometry != nil || boardGeometry(false) != nil {
		t.Fatalf("geometry %v on an Echo Dot 2nd gen", arrayGeometry)
	}
	if got := Mixings(); slices.Contains(got, config.MixSuperdirective) || !slices.Contains(got, config.MixDelaySum) {
		t.Errorf("mixings %v: want delay and sum and no superdirective", got)
	}
}
