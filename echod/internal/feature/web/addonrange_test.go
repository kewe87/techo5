package web_test

import (
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/web"
)

// The range the port turns away is the range add-ons run in.
func TestTheAddOnRangeIsTheAddOns(t *testing.T) {
	first, last := web.AddonUIDs()
	for uid, want := range map[uint32]bool{first - 1: false, first: true, last: true, last + 1: false} {
		if got := addons.IsAddonUID(uid); got != want {
			t.Errorf("addons.IsAddonUID(%d) = %v: the web port's range is %d to %d", uid, got, first, last)
		}
	}
}
