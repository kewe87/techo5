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
// names and numbers, so every one that says it has a key of this code is listened to. They are not grabbed.

const (
	evKey     = 1
	keyAction = 138 // KEY_HELP: the action button, the one with the dot
)

// eventSize is struct input_event's: a time of two kernel longs, then type, code and value. 16 bytes on the
// device's 32-bit kernel.
var eventSize = int(unsafe.Sizeof(unix.Timeval{})) + 8

var errNoButton = errors.New("rescue: no input device with the button can be read")

// presses says once on its channel that the key of code went down, on a device that has one, from now until
// ctx ends. A device gives a reader only what happens after it was opened, and a key that is held already says
// no more than that it repeats and that it was let go: neither is a press.
func (g *Guard) presses(ctx context.Context, code uint16) (<-chan struct{}, error) {
	g.inputNodes()
	pressed := make(chan struct{}, 1)
	open := 0
	for _, name := range g.inputsWith(code) {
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

// inputsWith are the nodes of the input devices that have a key of code, by what the kernel lists of them.
func (g *Guard) inputsWith(code uint16) []string {
	lists, _ := filepath.Glob(filepath.Join(g.p.InputClass, "event*", "device", "capabilities", "key"))
	var out []string
	for _, list := range lists {
		b, err := os.ReadFile(list)
		if err != nil || !hasKey(string(b), code, strconv.IntSize) { // a long is as wide as an int here
			continue
		}
		event := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(list))))
		out = append(out, filepath.Join(g.p.Input, event))
	}
	return out
}

// hasKey is whether a device's list of keys, as the kernel writes it in sysfs, has code: a bit for each key, in
// words of hex as wide as the kernel's long, the highest first and leading empty ones left out.
func hasKey(list string, code uint16, wordBits int) bool {
	longs := strings.Fields(list)
	at := len(longs) - 1 - int(code)/wordBits
	if at < 0 {
		return false
	}
	long, err := strconv.ParseUint(longs[at], 16, wordBits)
	return err == nil && long>>(int(code)%wordBits)&1 == 1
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
