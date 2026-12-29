//go:build panel

package api

// A Panel's app is installed onto a tablet that has its network and somebody at it adding it, so the
// first window of a device with no key (adopt_first.go) starts at once and is as long as the setup
// page's. Android does not let an app list its interfaces (mdns_panel.go), so there is no address to
// wait for. Variables, for the tests.
var (
	firstWindowFor = adoptWindow
	adoptOnline    = func() bool { return true }
)
