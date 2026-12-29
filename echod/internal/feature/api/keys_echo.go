//go:build !panel

package api

import "github.com/HuskerMinion/techo5/echod/internal/lib/wifi"

// The first window of a device with no key (adopt_first.go): adoptOnline is whether the device has an
// address to be reached at, asked of the interface itself, and firstWindowFor how long the window then
// lasts. Variables, for the tests.
var (
	firstWindowFor = firstInstallWindow
	adoptOnline    = wifi.HasAddress
)
