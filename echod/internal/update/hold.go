package update

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// An install started by itself must not cut off somebody who came to the device after it began: the
// download alone can take minutes, and unpacking a rootfs longer. It carries a Hold, asked again right
// before the new version is switched to, which puts the install off, and again right before the restart,
// which waits. An install somebody asked for carries none, and goes straight through.

// ErrPutOff is an install put off because the device is in use. It is not a failure.
var ErrPutOff = errors.New("update: put off while the device is in use")

// WaitingStep is the named step of an install that has the new version in place and waits for the
// device to be free before it restarts into it.
const WaitingStep = "waiting"

// Hold is what says whether the device is in use, for one install started by itself.
type Hold struct {
	// Busy is whether the device is in use now.
	Busy func() bool

	released, putOff atomic.Bool
}

// Release lets the install go on whatever the device is doing: somebody asked for it.
func (h *Hold) Release() { h.released.Store(true) }

// PutOff is whether the install was given up for now, to be tried again.
func (h *Hold) PutOff() bool { return h.putOff.Load() }

type holdKey struct{}

// WithHold has the install under ctx wait for h.
func WithHold(ctx context.Context, h *Hold) context.Context {
	return context.WithValue(ctx, holdKey{}, h)
}

// HoldIn is the Hold ctx carries, nil for an install somebody asked for.
func HoldIn(ctx context.Context) *Hold {
	h, _ := ctx.Value(holdKey{}).(*Hold)
	return h
}

// held is whether the install under ctx has to wait now.
func held(ctx context.Context) bool {
	h := HoldIn(ctx)
	return h != nil && !h.released.Load() && h.Busy != nil && h.Busy()
}

// PutOffIfHeld is asked right before a switch to the new version: ErrPutOff when the device is in use.
func PutOffIfHeld(ctx context.Context) error {
	if !held(ctx) {
		return nil
	}
	HoldIn(ctx).putOff.Store(true)
	return ErrPutOff
}

// holdPoll is how often a waiting restart looks whether the device is free; a variable for the tests.
var holdPoll = 5 * time.Second

// waitUntilFree holds the restart back while the device is in use. The daemon stopping meanwhile ends
// the wait without a restart of its own.
func waitUntilFree(ctx context.Context) error {
	for held(ctx) {
		select {
		case <-ctx.Done():
			HoldIn(ctx).putOff.Store(true)
			return ErrPutOff
		case <-time.After(holdPoll):
		}
	}
	return nil
}
