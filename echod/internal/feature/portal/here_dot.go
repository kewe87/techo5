//go:build dot && !donut && !cannoli

package portal

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// here is whether the device has the sign-in at all. Every Dot looks for a network that wants one, which
// is a plain request now and then, and says so (dot.go).
func here() bool { return true }

// apFixMarker is the read-only parameter techo5-dot's kernel patch 0050 adds to the MT8163's Wi-Fi driver
// (wlan_mt), always Y: the running kernel has the fix for the panic that a Wi-Fi 6 phone joining its access
// point set off (an element with no checker called through a NULL pointer). The kernel's release is the
// same with the fix or without, so this is the only way to tell.
const apFixMarker = "/sys/module/wlan_mt/parameters/techo5_ap_ie_checked"

// apSymbol is the function of the MT8163's Wi-Fi driver that opens an access point. It is in the kernel only when
// the driver was built with Wi-Fi Direct, which LibreEcho's Linux 6.1 is not as it comes.
const apSymbol = "mtk_p2p_cfg80211_start_ap"

// hotspotHere is whether this device may open the hotspot: the Echo Dot 2nd gen (biscuit) and the Echo 2nd
// gen (radar, the same driver), on a kernel with the fix of patch 0050 in it: Amazon's 3.18, or a Linux 6.1 whose
// driver has the access point. Looked at once: neither the kernel nor its parameters change while it runs.
var hotspotHere = sync.OnceValue(func() bool {
	if layout.Board != "biscuit" && !layout.Radar() {
		return false
	}
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	marker, _ := os.ReadFile(apFixMarker)
	return gen2Ready(string(release), string(marker), func() bool {
		f, err := os.Open("/proc/kallsyms")
		if err != nil {
			return false
		}
		defer f.Close()
		return hasSymbol(f, apSymbol)
	})
})

// gen2Ready is whether a kernel of this release with this marker's value may run the access point: the marker Y
// (patch 0050), and 3.18, Amazon's, which always has the access point, or 6.1 where startsAP says it does.
func gen2Ready(release, marker string, startsAP func() bool) bool {
	if strings.TrimSpace(marker) != "Y" {
		return false
	}
	switch release = strings.TrimSpace(release); {
	case strings.HasPrefix(release, "3.18."):
		return true
	case strings.HasPrefix(release, "6.1."):
		return startsAP()
	}
	return false
}

// hasSymbol is whether the kernel's list of its symbols (/proc/kallsyms: address, type, name, and a module's
// name after a tab) has one of exactly this name.
func hasSymbol(list io.Reader, name string) bool {
	s := bufio.NewScanner(list)
	for s.Scan() {
		_, rest, _ := strings.Cut(s.Text(), " ")
		_, symbol, _ := strings.Cut(rest, " ")
		if symbol, _, _ = strings.Cut(symbol, "\t"); symbol == name {
			return true
		}
	}
	return false
}

// deviceAP is the way this device opens its access point: wpa_supplicant on p2p0 (apWay).
func deviceAP() apWay { return apWay{iface: p2pAP, supplicant: true} }

// speaksPassword is whether the password is said rather than shown: a Dot has no screen.
var speaksPassword = func() bool { return true }
