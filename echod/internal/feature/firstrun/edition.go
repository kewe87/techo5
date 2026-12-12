package firstrun

import (
	"log/slog"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// applyEdition is Settle's last step: the Jarvis Edition's look on a device that has not had it
// (config.Edition). It is here, and not in the config writers first run and a reset go through, so that
// what those writers do is as upstream's, and the tests that stand a device up with them see it so.
//
// fresh is a device that started from nothing in this Settle: it gets the wake word as well. Every
// other start gets the look at most once, and nothing at all once it has had it.
func applyEdition(fresh bool) {
	done, err := config.Set().Edition().Apply(fresh)
	if err != nil {
		slog.Warn("edition: saving the preset failed", "err", err)
		return
	}
	if done {
		slog.Info("edition: preset applied", "level", config.EditionLevel, "fresh", fresh)
	}
}
