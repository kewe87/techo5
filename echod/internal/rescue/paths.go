//go:build linux

// Package rescue is the rescue system of a device that keeps one in a boot partition of its own beside
// TECHO5's (the Echo 2nd gen: TECHO5 in recovery, p12; the rescue system in boot_b, p11).
//
// The bootloader starts TECHO5 only when a message in misc asks for it, and clears that message as it reads
// it. TECHO5 writes it again once it is up and healthy. So a kernel that hangs, a crash or a power cut
// during a boot leaves the message empty, and the next start is the rescue system. There Decide says whether
// to give TECHO5 another try, put the previous boot image back, or stay; Serve is what runs when it stays:
// the network, and a page that installs signed firmware.
//
// Everything this package writes that outlasts a restart goes through Guard, which knows the few places
// that may be written and refuses the rest. The rescue system's own partition is never among them.
//
// # Where the page is
//
// On a Wi-Fi network the device knows, the page is at http://rescue-mode.local, or, when another device there
// has that name already, at http://rescue-mode-XXXX.local with the last four digits of its Wi-Fi address. The
// second name works in either case, and it is the one the device gives the router, whose list of devices has
// the address for a browser that does not know .local names. An image with a name of its own has that in place
// of "rescue-mode". Without a known network the device opens one itself, named like the page, and the page is
// at http://192.168.77.1. The page shows its address, also before signing in.
//
// # The password
//
// The page's password is also the one of the device's own network. It is made when the rescue system is set up.
// On the device's own network the page does not ask for it again: nobody gets there without it. On any other
// it does. Which of the two a request came by is told by the interface, not by its addresses (own.go).
//
// The password and the session that follows go over plain http: no authority gives a certificate for a device without a
// public name, and a browser's warning about a homemade one teaches people to click warnings away. So whoever
// can listen in on the network can read the password: sign in on a network you trust, or use the device's own,
// which is encrypted. What is installed does not depend on it: firmware is only taken with a valid signature,
// of the release's key or of one of one's own, which the password alone cannot put there (ownkey.go).
package rescue

import (
	"path/filepath"
)

// Paths is where everything is, so a test can stand in files for partitions.
type Paths struct {
	// Misc, Recovery and Rescue are the partitions: the bootloader's message and the counters, TECHO5's
	// boot image, and the rescue system's own, which is only ever read.
	Misc, Recovery, Rescue string

	// Store is the slot store (slotctl's STORE), and Data the userdata partition's mount point. Either may
	// be missing; what needs it then says so.
	Store, Data string

	// Run holds what lasts until the restart: configurations, sockets, and an upload while there is no store.
	Run string

	// Password is the file with this device's password, made with its rescue image.
	Password string

	// Name is the file with another name for this system than defaultName. It need not be there.
	Name string

	// The kernel's network devices, the light ring and the Wi-Fi driver's control node.
	Net, Ring, WmtWifi string

	// APFix is the driver parameter that says a phone joining the access point cannot crash the kernel.
	APFix string

	// Resolv is the resolver's configuration, written by the DHCP client's script.
	Resolv string

	// Input has the input devices' nodes, and InputClass what the kernel lists of them.
	Input, InputClass string

	// Logs are what else goes into the log a person downloads: this program's earlier runs, as the init keeps
	// them, and the kernel's messages of the start before, where the kernel has them: Amazon's 3.18 in
	// /proc/last_kmsg, Linux 6.1 in pstore (the init mounts it).
	Logs []string

	// Board is the device's code name, under which a release has its boot image.
	Board string
}

// DefaultPaths are the Echo 2nd gen's paths below root, "/" on the device.
func DefaultPaths(root string) Paths {
	at := func(p string) string { return filepath.Join(root, p) }
	return Paths{
		Misc:       at("/dev/mmcblk0p8"),
		Recovery:   at("/dev/mmcblk0p12"),
		Rescue:     at("/dev/mmcblk0p11"),
		Store:      at("/store/techo5"),
		Data:       at("/data"),
		Run:        at("/run/techo5-rescue"),
		Password:   at("/etc/techo5/rescue-password"),
		Name:       at("/etc/techo5/rescue-name"),
		Net:        at("/sys/class/net"),
		Ring:       at("/sys/bus/i2c/devices/0-003f"),
		WmtWifi:    at("/dev/wmtWifi"),
		APFix:      at("/sys/module/wlan_mt/parameters/techo5_ap_ie_checked"),
		Resolv:     at("/etc/resolv.conf"),
		Input:      at("/dev/input"),
		InputClass: at("/sys/class/input"),
		Logs: []string{at("/data/techo5-linux/rescue.log"), at("/proc/last_kmsg"),
			at("/sys/fs/pstore/console-ramoops-0"), at("/sys/fs/pstore/dmesg-ramoops-0")},
		Board: "radar",
	}
}

// The files in the store this package shares with TECHO5 and its tools.
const (
	storeMarker = ".techo5-store" // the directory is a slot store
	prevImage   = "linux-prev.img"
	trialFile   = "boot-trial"        // the boot image in Recovery is on trial; holds its sha256
	failedFile  = "boot-trial.failed" // the sha256 of each boot image that failed its trial, one a line
	wifiCopy    = "rescue-wifi.conf"  // the networks, for when there is no /data
	incoming    = "incoming"          // where an upload is collected
)

// The files under Data the networks are kept in, as techo5-net reads them.
const (
	dataWifi     = "techo5-linux/wpa_supplicant.conf"
	dataWifiSet  = "techo5-linux/wifi.conf"
	dataWifiFire = "misc/wifi/wpa_supplicant.conf"
	dataUnicast  = "techo5-linux/dhcp-unicast" // this network's router answers DHCP only without -B
	dataPassword = "misc/echolocal/rescue-password"
)

// StoreAt is the store directory for what an init calls the store: its mount point (/store) or the
// directory on it (/store/techo5).
func StoreAt(path string) string {
	if exists(filepath.Join(path, storeMarker)) {
		return path
	}
	if below := filepath.Join(path, "techo5"); exists(below) {
		return below
	}
	return path
}
