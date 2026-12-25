//go:build !dot || donut || cannoli

package mic

// boardCalibration is nil on a board whose factory microphone gains are not applied.
func boardCalibration() []int32 { return nil }
