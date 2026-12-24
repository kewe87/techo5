package firmware

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// checkEvery is how often the device looks for a newer build of itself.
//
// It has to look on its own: esphome entities do not poll, so the only check Home Assistant ever sends
// is somebody pressing refresh, and a device left alone would never learn a release exists. Daily,
// because releases are not frequent and a satellite is not a thing anybody wants generating traffic.
const checkEvery = 24 * time.Hour

// With updates installing whenever the device is idle (config.InstallWhenIdle) it looks every
// idleCheckEvery instead, and up to idleCheckSpread later, by chance, so that devices do not all ask at
// once.
const (
	idleCheckEvery  = time.Hour
	idleCheckSpread = 10 * time.Minute
)

// checkSettle is how long after starting the first check happens. Not immediately: a device coming up
// has a wake word to load and a network that may not be there yet, and nothing is waiting on this.
const checkSettle = 5 * time.Minute

// Run looks for a newer build on its own schedule, and keeps the one this process is running.
func (f *Firmware) Run(ctx context.Context) error {
	f.holdWhatDidNotStayUp()
	go f.autoLoop(ctx)
	first := time.NewTimer(checkSettle)
	defer first.Stop()

	select {
	case <-ctx.Done():
		return nil
	case <-first.C:
		// Having got this far is the only evidence there is that the build works, so it is the moment an
		// update stops being on trial. The same wait serves both: a device that has been up this long has
		// a network to ask over and a binary worth keeping.
		update.Commit()
		confirmTried()
		f.Check(ctx)
	}

	t := time.NewTimer(checkWait(config.Get().Update))
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			f.Check(ctx)
		case <-f.rescheduled:
		}
		t.Reset(checkWait(config.Get().Update))
	}
}

// checkWait is how long until the next look.
func checkWait(c config.Update) time.Duration {
	if c.AutoInstall && c.AutoTime == config.InstallWhenIdle {
		return idleCheckEvery + rand.N(idleCheckSpread)
	}
	return checkEvery
}
