//go:build dot

package wifiwatch

import (
	"context"
	"testing"
	"time"
)

// A group's stream holds the broadcast watcher off as Snapcast does, one that starts while the gateway is
// being asked included.
func TestBroadcastRecoveryWaitsForAGroupStream(t *testing.T) {
	was := groupStreams
	t.Cleanup(func() { groupStreams = was })

	for _, when := range []string{"already playing", "starts during probe"} {
		t.Run(when, func(t *testing.T) {
			var heard bool
			groupStreams = []func() time.Time{func() time.Time {
				if heard {
					return time.Now().Add(-time.Second)
				}
				return time.Time{}
			}}
			bw := newBcWorld()
			b := bw.watch()
			b.held = New().bc.held
			for range 20 {
				bw.step(b, true)
			}

			if when == "already playing" {
				heard = true
			} else {
				b.gatewayUp = func(context.Context) bool {
					heard = true
					return true
				}
			}
			for range int(bcQuiet / every) {
				bw.step(b, false)
			}
			if bw.reassocs != 0 || !b.notTill.IsZero() {
				t.Fatal("reassociated or backed off during playback")
			}

			heard = false
			b.gatewayUp = func(context.Context) bool { return true }
			bw.step(b, false)
			if bw.reassocs != 1 {
				t.Fatal("did not reassociate on the first idle check")
			}
		})
	}
}
