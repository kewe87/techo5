//go:build linux

package rescue

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
)

// misc, as TECHO5's init, its boot script and this package share it. The bootloader's message is at the
// start; the counters are lines of text in blocks of their own, below the init's breadcrumbs (block 17 on)
// and past the A/B slots' records, which are the bootloader's.
const (
	messageSize = 32
	blockSize   = 512

	// triesBlock counts TECHO5's boots since the last healthy one ("TECHO5-TRIES n"). At five its init stops
	// starting a slot.
	triesBlock = 14

	// returnBlock counts how often this system has handed back to TECHO5 since the last healthy boot
	// ("TECHO5-RETURN n").
	returnBlock = 15
)

const (
	triesTag  = "TECHO5-TRIES"
	returnTag = "TECHO5-RETURN"

	// messageBoot is the message that has the bootloader start TECHO5.
	messageBoot = "boot-recovery"

	// returnAsked is the count TECHO5 writes to ask for the rescue system.
	returnAsked = 99

	// returnNoSystem is the count TECHO5's init writes when it finds no system it could start: its slots or
	// the store are missing. It is used up here (Decide): an init that still finds it knows that the rescue
	// system did not run, and does not hand over again.
	returnNoSystem = 98
)

// Misc is what this package reads of the partition.
type Misc struct {
	Message        string
	Tries, Returns int
}

// ReadMisc reads the message and the counters. A counter's block that holds none counts as zero.
func ReadMisc(dev string) (Misc, error) {
	f, err := os.Open(dev)
	if err != nil {
		return Misc{}, err
	}
	defer f.Close()
	b := make([]byte, (returnBlock+1)*blockSize)
	if _, err := io.ReadFull(f, b); err != nil {
		return Misc{}, fmt.Errorf("rescue: reading %s: %w", dev, err)
	}
	msg, _, _ := bytes.Cut(b[:messageSize], []byte{0})
	return Misc{
		Message: string(msg),
		Tries:   counter(b[triesBlock*blockSize:], triesTag),
		Returns: counter(b[returnBlock*blockSize:returnBlock*blockSize+blockSize], returnTag),
	}, nil
}

// counter reads "<tag> <n>" at the start of b.
func counter(b []byte, tag string) int {
	rest, ok := bytes.CutPrefix(b, []byte(tag+" "))
	if !ok {
		return 0
	}
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	v, err := strconv.Atoi(string(rest[:n]))
	if err != nil {
		if n > 0 { // too large to be a number here
			return returnAsked
		}
		return 0
	}
	return v
}

// PutMessage asks the bootloader for TECHO5 at the next start.
func (g *Guard) PutMessage() error {
	b := make([]byte, messageSize)
	copy(b, messageBoot)
	return g.writeAt("message", g.p.Misc, 0, b)
}

// PutReturns and PutTries set the counters.
func (g *Guard) PutReturns(n int) error { return g.putCounter(returnBlock, returnTag, n) }

func (g *Guard) PutTries(n int) error { return g.putCounter(triesBlock, triesTag, n) }

func (g *Guard) putCounter(block int64, tag string, n int) error {
	b := make([]byte, blockSize)
	copy(b, fmt.Sprintf("%s %d rescue\n", tag, n))
	return g.writeAt(tag, g.p.Misc, block*blockSize, b)
}
