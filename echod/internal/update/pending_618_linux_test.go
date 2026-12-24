//go:build linux && !dot && !panel

package update

import "testing"

// The 6.18 pair's case of the tests in pending_linux_test.go, in the builds its rig is in.
func init() {
	pendingRigs["618 pair"] = func(t *testing.T) pendingRig {
		quickCountdown(t)
		rig := newPairRig(t, "618", map[string]string{"618": "good"}, "618", "")
		rig.m.Binaries = release(t, map[string][]byte{arch: []byte("unused")}).Binaries
		switches(t, storeDir, "active618", "install ", "618b")
		return pendingRig{m: rig.m, root: storeDir, booted: "618", file: "active618", calls: rig.calls, reboots: countReboots(t)}
	}
}
