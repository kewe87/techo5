//go:build linux

package rescue

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// The one button the page asks for. Which input device has it depends on the kernel, and so do the devices'
// names and numbers, so every one there is is listened to for its code. They are not grabbed.

const (
	evKey     = 1
	keyAction = 138 // KEY_HELP: the action button, the one with the dot
)

// eventSize is struct input_event's: a time of two kernel longs, then type, code and value. 16 bytes on the
// device's 32-bit kernel.
var eventSize = int(unsafe.Sizeof(unix.Timeval{})) + 8

var errNoButton = errors.New("rescue: no input device can be read")

// presses says once on its channel that the key of code went down, on any input device, from now until ctx
// ends. A device gives a reader only what happens after it was opened, and a key that is held already says
// no more than that it repeats and that it was let go: neither is a press.
func (g *Guard) presses(ctx context.Context, code uint16) (<-chan struct{}, error) {
	g.inputNodes()
	names, _ := filepath.Glob(filepath.Join(g.p.Input, "event*"))
	pressed := make(chan struct{}, 1)
	open := 0
	for _, name := range names {
		f, err := os.Open(name)
		if err != nil {
			slog.Warn("rescue: an input device cannot be read", "device", name, "err", err)
			continue
		}
		open++
		context.AfterFunc(ctx, func() { f.Close() }) // ends the read below
		safe.Go("rescue button", func() {
			e := make([]byte, eventSize)
			for {
				if _, err := io.ReadFull(f, e); err != nil {
					return
				}
				if isPress(e, code) {
					select {
					case pressed <- struct{}{}:
					default:
					}
					return
				}
			}
		})
	}
	if open == 0 {
		return nil, errNoButton
	}
	return pressed, nil
}

// isPress is whether an event is the key of code going down: not a repeat, and not its release.
func isPress(e []byte, code uint16) bool {
	e = e[len(e)-8:] // past the time
	return binary.NativeEndian.Uint16(e) == evKey && binary.NativeEndian.Uint16(e[2:]) == code && binary.NativeEndian.Uint32(e[4:]) == 1
}

// inputNodes makes the input devices' nodes that are not there yet, from what the kernel lists.
func (g *Guard) inputNodes() {
	devs, _ := filepath.Glob(filepath.Join(g.p.InputClass, "event*", "dev"))
	for _, dev := range devs {
		major, minor, _ := strings.Cut(firstLine(dev), ":")
		a, errA := strconv.ParseUint(major, 10, 32)
		b, errB := strconv.ParseUint(minor, 10, 32)
		if errA != nil || errB != nil {
			continue
		}
		if err := g.InputNode(filepath.Base(filepath.Dir(dev)), uint32(a), uint32(b)); err != nil {
			slog.Warn("rescue: an input device's node could not be made", "err", err)
		}
	}
}
