package mic

import (
	"log/slog"
	"math"
	"strconv"
	"strings"
)

// The factory measures each unit's microphones and records a gain for each in idme, miccal.0 for
// capture channel 0 and up: an ASCII number in Q14 (16384 is 1.0), ending in a NUL. One Echo 2nd gen
// read 15560 to 17853, 1.2 dB apart. Amazon's own front end applies miccal.N to channel N (as
// LibreEcho's docs/MICROPHONE_ARCHITECTURE.md reports of its libasp.so).
const (
	calUnity = 1 << 14
	// A value outside 0.5 to 2.0 is not a microphone's trim but a field that holds something else.
	calLow  = calUnity / 2
	calHigh = calUnity * 2
)

// readCalibration is the gains of the first mics microphones in Q14, each read by read (layout.Idme).
// A value that is missing, is not a number or is outside 0.5 to 2.0 leaves its microphone at 1.0; all of
// those are said in one line.
func readCalibration(mics int, read func(string) string) []int32 {
	gains := make([]int32, mics)
	var unusable []string
	for m := range gains {
		gains[m] = calUnity
		name := "miccal." + strconv.Itoa(m)
		text := strings.Trim(read(name), "\x00 \t\r\n")
		v, err := strconv.Atoi(text)
		if err != nil || v < calLow || v > calHigh {
			unusable = append(unusable, name+"="+strconv.Quote(text))
			continue
		}
		gains[m] = int32(v)
	}
	if len(unusable) > 0 {
		slog.Warn("microphone calibration: unusable values taken as 1.0", "values", strings.Join(unusable, " "))
	}
	slog.Info("microphone calibration", "gains_q14", gains)
	return gains
}

// calibrate applies each microphone's gain to its samples in place, clipping at full scale. A nil gains
// changes nothing.
func calibrate(mics [][]int16, gains []int32) {
	for m, g := range gains {
		if m >= len(mics) || g == calUnity {
			continue
		}
		for i, v := range mics[m] {
			s := (int32(v)*g + calUnity/2) >> 14
			mics[m][i] = int16(max(math.MinInt16, min(math.MaxInt16, s)))
		}
	}
}

// combines is whether a mix puts several microphones together, which is where how they compare matters.
// The center microphone alone is left as it was captured.
func combines(m Mixer) bool {
	_, single := m.(Center)
	return !single
}
