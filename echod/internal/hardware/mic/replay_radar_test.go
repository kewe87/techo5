//go:build dot && !donut && !cannoli

package mic

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/lib/array"
	"github.com/HuskerMinion/techo5/echod/internal/lib/subband"
)

// An Echo 2nd gen's raw dumps (rawdump.go) replayed through every mix it offers, so that they are
// compared on the same words. TECHO5_MICBENCH is the directory of takes (*.s24, with session.log for the
// prompts, as for TestReplayWakeScores) and TECHO5_MICCAL the unit's seven miccal values, comma
// separated. Each take says which way the finder heard it from, degrees clockwise from the volume-down
// button, which checks the channel map against where the talker stood. With TECHO5_MODELS the takes are
// scored too. TECHO5_TAIL_MS is the echo filter's length, and TECHO5_VENDOR_ASP a copy of the unit's
// audio-algorithms folder, for Amazon's beamformer. Reports only.
func TestReplayRadar(t *testing.T) {
	dir, cal := os.Getenv("TECHO5_MICBENCH"), os.Getenv("TECHO5_MICCAL")
	if dir == "" || cal == "" {
		t.Skip("TECHO5_MICBENCH or TECHO5_MICCAL not set")
	}
	onRadar(t)

	values := strings.Split(cal, ",")
	gains := readCalibration(Mics, func(name string) string {
		for m, v := range values {
			if name == "miccal."+string(rune('0'+m)) {
				return v
			}
		}
		return ""
	})

	var vendor *subband.Weights
	if from := os.Getenv("TECHO5_VENDOR_ASP"); from != "" {
		w, err := subband.Load(from)
		if err != nil {
			t.Fatal(err)
		}
		vendor = w
	}

	wasMixes, wasCal, wasSwitch := replayMixes, replayCal, tailSwitch
	t.Cleanup(func() { replayMixes, replayCal, tailSwitch = wasMixes, wasCal, wasSwitch })
	replayCal = gains
	replayMixes = func() []replayMix {
		out := []replayMix{
			{"center mic", Center{}},
			{"average of 7", Average{}},
			{"delaysum", NewBeamformer()},
			{"superdirective", newSteered()},
		}
		if vendor != nil {
			out = append(out, replayMix{"vendor", vendor.New()})
		}
		return out
	}
	tailSwitch = filepath.Join(t.TempDir(), "aec-tail-ms")
	if ms := os.Getenv("TECHO5_TAIL_MS"); ms != "" {
		if err := os.WriteFile(tailSwitch, []byte(ms), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	takes, _ := filepath.Glob(filepath.Join(dir, "*.s24"))
	sort.Strings(takes)
	if len(takes) == 0 {
		t.Fatalf("no takes in %s", dir)
	}
	for _, take := range takes {
		raw, err := os.ReadFile(take)
		if err != nil {
			t.Fatal(err)
		}
		f := newFinder()
		period := FrameSamples * Channels * Bits / 8
		ref := make([]int16, FrameSamples)
		for off := 0; off+period <= len(raw); off += period {
			block := raw[off : off+period]
			mics := Decode(block)
			calibrate(mics, gains)
			referenceInto(block, ref)
			f.lookRef(mics, ref, playing(ref))
		}
		bearing := math.NaN()
		if f.bearing >= 0 {
			bearing = array.Degrees(f.bearing)
		}
		t.Logf("%s: bearing %.0f", filepath.Base(take), bearing)
	}

	if os.Getenv("TECHO5_MODELS") != "" {
		TestReplayWakeScores(t)
	}
}
