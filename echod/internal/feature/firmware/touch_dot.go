//go:build dot

package firmware

// The Dot has no touchscreen.
func watchTouch() (stop func()) { return func() {} }

func fingerDown() bool { return false }
