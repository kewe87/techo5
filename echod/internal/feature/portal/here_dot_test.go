//go:build dot && !donut && !cannoli

package portal

import (
	"strings"
	"testing"
)

// The Dot 2's hotspot only on a kernel with patch 0050's marker (without it a phone can panic the kernel), and
// on the Echo 2nd gen's Linux 6.1 only when its driver has the access point.
func TestGen2Ready(t *testing.T) {
	for _, c := range []struct {
		release, marker string
		startsAP        bool
		want            bool
	}{
		{"3.18.19-bt\n", "Y\n", false, true}, // Amazon's always has it, and is not asked
		{"3.18.19-bt\n", "", true, false},
		{"3.18.19-bt\n", "N\n", true, false},
		{"6.1.196-techo5-radar+\n", "Y\n", true, true},
		{"6.1.196-techo5-radar+\n", "Y\n", false, false}, // the fix, but no access point in the driver
		{"6.1.196-techo5-radar+\n", "", true, false},
		{"6.18.3\n", "Y\n", true, false},
		{"", "Y\n", true, false},
	} {
		if got := gen2Ready(c.release, c.marker, func() bool { return c.startsAP }); got != c.want {
			t.Errorf("%q %q, access point %v: %v", c.release, c.marker, c.startsAP, got)
		}
	}
	if deviceAP() != (apWay{iface: p2pAP, supplicant: true}) {
		t.Errorf("the Dot 2's way: %+v", deviceAP())
	}
}

// The access point's function is found in /proc/kallsyms by its whole name, built in or in a module.
func TestHasSymbol(t *testing.T) {
	for _, c := range []struct {
		list string
		want bool
	}{
		{"00000000 T mtk_cfg80211_connect\n00000000 T mtk_p2p_cfg80211_start_ap\n", true},
		{"00000000 t mtk_p2p_cfg80211_start_ap\t[wlan_mt]\n", true},
		{"00000000 r __ksymtab_mtk_p2p_cfg80211_start_ap\n00000000 t mtk_p2p_cfg80211_start_ap.cold\n", false},
		{"00000000 T mtk_cfg80211_connect\n", false},
		{"", false},
	} {
		if got := hasSymbol(strings.NewReader(c.list), apSymbol); got != c.want {
			t.Errorf("%q: %v", c.list, got)
		}
	}
}
