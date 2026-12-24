package firmware

import (
	"log/slog"
	"os"
	"strings"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// A release that did not stay up is rolled back by the device itself, with nobody pressing anything:
// by the boot hook or echod for a swapped binary, which say so (update.RolledBack), and by the boot
// scripts for a rootfs slot, which only boot the older slot again. It is held back from installing by
// itself like one rolled back from with the button (rollback.go), or it would be put straight back.

// bootID tells one boot from the next, "" where the kernel does not say; a stand-in in tests.
var bootID = func() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// pendingSwitch is update.PendingSwitch (a stand-in in tests).
var pendingSwitch = update.PendingSwitch

// noteSwitched records that an install has switched to version, before the restart into it.
func noteSwitched(version string) {
	if err := config.Set().Update().Tried(version, bootID()); err != nil {
		slog.Error("saving the release switched to failed", "version", version, "err", err)
	}
}

// switchedThisBoot is whether an install has switched to a release since the device booted.
func switchedThisBoot() bool {
	c := config.Get().Update
	return c.Tried != "" && c.TriedBoot == bootID()
}

// confirmTried forgets the release switched to once it is the one running and has been up long enough
// to be kept: an older one put on by hand later says nothing about it. Run calls it.
func confirmTried() {
	if config.Get().Update.Tried != layout.Version {
		return
	}
	if err := config.Set().Update().Tried("", ""); err != nil {
		slog.Error("clearing the release switched to failed", "err", err)
	}
}

// holdWhatDidNotStayUp holds back the release this start shows to have failed. Run calls it once, before
// installing by itself looks at anything.
func (u *Firmware) holdWhatDidNotStayUp() {
	c := config.Get().Update
	failed := ""
	switch {
	case update.ValidVersion(u.rolledBack) == nil:
		failed = u.rolledBack
	// An older release than the one switched to, in a later boot. In the same boot a slot device has
	// only had its daemon restarted, and the new slot is still to come.
	case c.Tried != "" && c.Tried != layout.Version && update.Newer(c.Tried, layout.Version) &&
		(c.TriedBoot == "" || c.TriedBoot != bootID()):
		failed = c.Tried
	default:
		return
	}
	if !update.HeldBack(failed, c.HeldBack) {
		slog.Warn("a release did not stay up; not installing it by itself again", "version", failed, "running", layout.Version)
		if err := config.Set().Update().HeldBack(failed); err != nil {
			slog.Error("saving the release that did not stay up failed", "version", failed, "err", err)
			return
		}
	}
	// Judged once: going back to an older release later by hand says nothing about it again. One that
	// did come up is forgotten by confirmTried.
	if err := config.Set().Update().Tried("", ""); err != nil {
		slog.Error("clearing the release switched to failed", "err", err)
	}
}
