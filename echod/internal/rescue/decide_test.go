//go:build linux

package rescue

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// setup puts a device into the state a test starts from.
type setup struct {
	returns  int
	trial    string // boot-trial's contents: "" none, "sum" the image's sha256, anything else as it is
	prev     bool   // linux-prev.img holds the old image
	image    func(t *testing.T, p Paths)
	noStore  bool
	noMisc   bool
	badPrev  bool
	nothing  bool // the counter's block has never been written
	overflow bool // the counter's block holds a number no counter reaches
}

var (
	oldImage = testImage("radar", 1, 300<<10)
	newImage = testImage("radar", 2, 420<<10)
)

func (s setup) device(t *testing.T) *Guard {
	g := device(t)
	p := g.p
	setMisc(t, p, s.returns, "")
	if s.trial != "" {
		partition(t, p.Recovery, partSize, newImage)
		if s.trial == "sum" {
			s.trial = sum(newImage) + "\n"
		}
		put(t, filepath.Join(p.Store, trialFile), []byte(s.trial))
	}
	if s.prev {
		put(t, filepath.Join(p.Store, prevImage), oldImage)
	}
	if s.badPrev {
		put(t, filepath.Join(p.Store, prevImage), oldImage[:len(oldImage)/2])
	}
	if s.image != nil {
		s.image(t, p)
	}
	if s.noStore {
		if err := os.RemoveAll(p.Store); err != nil {
			t.Fatal(err)
		}
	}
	block := func(b string) {
		f, err := os.OpenFile(p.Misc, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteAt(append([]byte(b), make([]byte, blockSize-len(b))...), returnBlock*blockSize); err != nil {
			t.Fatal(err)
		}
	}
	if s.nothing {
		block("\xff\xff\xffrubbish")
	}
	if s.overflow {
		block("TECHO5-RETURN 99999999999999999999999\n")
	}
	if s.noMisc {
		if err := os.Truncate(p.Misc, 100); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func inRecovery(t *testing.T, p Paths) string {
	t.Helper()
	_, s, err := imageIn(p.Recovery)
	if err != nil {
		return ""
	}
	return s
}

func TestDecide(t *testing.T) {
	blank := func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, nil) }
	half := func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage[:len(newImage)/2]) }
	gone := func(t *testing.T, p Paths) {
		if err := os.Remove(p.Recovery); err != nil {
			t.Fatal(err)
		}
	}
	// Whole images that would not be installed: another board's, and one that says nothing. What is in the
	// partition is started all the same.
	holds := func(b []byte) func(*testing.T, Paths) {
		return func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, b) }
	}
	knowTree(t, testTree("soc-of-another"), "biscuit")
	foreign, known, silent := testImage("crumpet", 4, 60000), testImage("soc-of-another", 4, 60000), namedImage("", "mt8163", 4, 60000)
	old, trial := sum(oldImage), sum(newImage)
	for _, c := range []struct {
		name    string
		in      setup
		code    int
		why     Reason
		returns int    // afterwards
		image   string // in TECHO5's partition afterwards
		failed  []string
	}{
		{"first return", setup{}, ExitReturn, ReasonNone, 1, old, nil},
		{"counter never written", setup{nothing: true}, ExitReturn, ReasonNone, 1, old, nil},
		{"last return", setup{returns: 3}, ExitReturn, ReasonNone, 4, old, nil},
		{"returns used up", setup{returns: 4}, ExitStay, ReasonTries, 4, old, nil},
		{"far past", setup{returns: 50}, ExitStay, ReasonTries, 50, old, nil},
		{"asked for", setup{returns: 99}, ExitStay, ReasonAsked, 99, old, nil},
		{"asked for with a trial", setup{returns: 99, trial: "sum", prev: true}, ExitStay, ReasonAsked, 99, trial, nil},
		{"no system", setup{returns: 98}, ExitStay, ReasonNoSystem, 0, old, nil},
		{"no system, no store", setup{returns: 98, noStore: true}, ExitStay, ReasonNoSystem, 0, old, nil},
		{"no system on trial", setup{returns: 98, trial: "sum", prev: true}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"no system on trial, nothing noted", setup{returns: 98, trial: "\n", prev: true}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"no system on trial, no previous image", setup{returns: 98, trial: "sum"}, ExitStay, ReasonNoSystem, 0, trial, nil},
		{"no system on trial, previous image broken", setup{returns: 98, trial: "sum", badPrev: true}, ExitStay, ReasonNoSystem, 0, trial, nil},
		{"no system, the trial is of another image", setup{returns: 98, trial: sum(foreign), prev: true}, ExitStay, ReasonNoSystem, 0, trial, nil},
		{"no system, and no image any more", setup{returns: 98, image: blank}, ExitStay, ReasonNoImage, 0, "", nil},
		{"one below", setup{returns: 97}, ExitStay, ReasonTries, 97, old, nil},
		{"a number too large", setup{overflow: true}, ExitStay, ReasonAsked, returnAsked, old, nil},
		{"no image", setup{image: blank}, ExitStay, ReasonNoImage, 0, "", nil},
		{"half an image", setup{image: half}, ExitStay, ReasonNoImage, 0, "", nil},
		{"an image that names no board", setup{image: holds(silent)}, ExitReturn, ReasonNone, 1, sum(silent), nil},
		{"an image that names another board", setup{image: holds(foreign)}, ExitReturn, ReasonNone, 1, sum(foreign), nil},
		{"an image with another board's trees", setup{image: holds(known)}, ExitReturn, ReasonNone, 1, sum(known), nil},
		{"no partition", setup{image: gone}, ExitStay, ReasonUnread, 0, "", nil},
		{"trial, first return", setup{trial: "sum", prev: true}, ExitReturn, ReasonNone, 1, trial, nil},
		{"trial, second return", setup{returns: 1, trial: "sum", prev: true}, ExitReturn, ReasonNone, 2, trial, nil},
		{"trial failed", setup{returns: 2, trial: "sum", prev: true}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"trial failed, nothing noted", setup{returns: 2, trial: "\n", prev: true}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"trial failed, image blank", setup{returns: 2, trial: "sum", prev: true, image: blank}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"trial failed, many returns", setup{returns: 7, trial: "sum", prev: true}, ExitReturn, ReasonTrialBack, 0, old, []string{trial}},
		{"trial failed, no previous image", setup{returns: 2, trial: "sum"}, ExitStay, ReasonNoPrev, 2, trial, nil},
		{"trial failed, previous image broken", setup{returns: 2, trial: "sum", badPrev: true}, ExitStay, ReasonNoPrev, 2, trial, nil},
		{"no store", setup{noStore: true}, ExitReturn, ReasonNone, 1, old, nil},
		{"no store, returns used up", setup{noStore: true, returns: 4}, ExitStay, ReasonTries, 4, old, nil},
		{"misc unreadable", setup{noMisc: true}, ExitError, ReasonMisc, -1, old, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := c.in.device(t)
			before, err := os.ReadFile(g.p.Misc)
			if err != nil {
				t.Fatal(err)
			}
			rescue, err := os.ReadFile(g.p.Rescue)
			if err != nil {
				t.Fatal(err)
			}
			code, why, _ := Decide(g)
			if code != c.code || why != c.why {
				t.Fatalf("Decide = %d %q, want %d %q", code, why, c.code, c.why)
			}
			if got := inRecovery(t, g.p); got != c.image {
				t.Errorf("the partition holds %q, want %q", got, c.image)
			}
			if got := failedImages(g.p); !slices.Equal(got, c.failed) {
				t.Errorf("failed images %v, want %v", got, c.failed)
			}
			if c.returns >= 0 {
				m := readMisc(t, g.p)
				if m.Returns != c.returns {
					t.Errorf("returns = %d, want %d", m.Returns, c.returns)
				}
				if want := map[bool]string{true: messageBoot}[code == ExitReturn]; m.Message != want {
					t.Errorf("message = %q, want %q", m.Message, want)
				}
				untouched(t, g.p, before)
			}
			if now, _ := os.ReadFile(g.p.Rescue); !bytes.Equal(now, rescue) {
				t.Error("the rescue system's own partition changed")
			}
			if exists(filepath.Join(g.p.Store, trialFile)) != (c.in.trial != "" && c.why != ReasonTrialBack) {
				t.Error("the trial's file is not as it should be")
			}
		})
	}
}

// untouched checks that misc is as it was but for the places this package owns.
func untouched(t *testing.T, p Paths, before []byte) {
	t.Helper()
	now, err := os.ReadFile(p.Misc)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{now, before} {
		clear(b[:messageSize])
		clear(b[triesBlock*blockSize : (returnBlock+1)*blockSize])
	}
	if !bytes.Equal(now, before) {
		t.Error("misc was written outside the message and the counters")
	}
}

var errPower = errors.New("the power went")

// cut has the power go at the n-th write, after half its bytes. It returns how many writes were asked for.
func cut(g *Guard, n int, torn bool) *int {
	seen := 0
	dead := false
	g.fault = func(_ string, size int) (int, error) {
		if dead {
			return 0, errPower
		}
		if seen++; seen == n {
			dead = true
			if torn {
				return size / 2, errPower
			}
			return 0, errPower
		}
		return 0, nil
	}
	return &seen
}

// TestDecidePowerCuts cuts the power at each write of each decision, before it and halfway through, and starts
// again as the device would: a message that is whole starts TECHO5, anything else the rescue system. That
// may never end with TECHO5 told to start from a partition without a whole image, and what is decided in
// the end has to be what an undisturbed run decides.
func TestDecidePowerCuts(t *testing.T) {
	for name, in := range map[string]setup{
		"first return": {}, "last return": {returns: 3}, "returns used up": {returns: 4},
		"trial": {trial: "sum", prev: true}, "trial failed": {returns: 2, trial: "sum", prev: true},
		"trial failed, nothing noted": {returns: 2, trial: "\n", prev: true},
		"trial failed, no store name": {returns: 3, trial: "sum", prev: true},
		"no system":                   {returns: returnNoSystem},
		"no system on trial":          {returns: returnNoSystem, trial: "sum", prev: true},
	} {
		g := in.device(t)
		seen := cut(g, 0, false)
		wantCode, _, _ := Decide(g)
		writes, wantImage, wantFailed := *seen, inRecovery(t, g.p), failedImages(g.p)
		if wantCode == ExitReturn && writes < 2 {
			t.Fatalf("%s: %d writes seen", name, writes)
		}
		for n := 1; n <= writes; n++ {
			for _, torn := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/%v", name, n, torn), func(t *testing.T) {
					g := in.device(t)
					cut(g, n, torn)
					code, _, err := Decide(g)
					if code != ExitError || !errors.Is(err, errPower) {
						t.Fatalf("Decide = %d, %v at the cut", code, err)
					}
					// The device starts again, with whatever is on the flash.
					g.fault = nil
					if m := readMisc(t, g.p); m.Message == messageBoot {
						// Half of the last write can be all of the message. Then everything before it is done.
						if n != writes || !torn {
							t.Fatal("the message was written before the last step")
						}
						if got := inRecovery(t, g.p); got != wantImage {
							t.Fatalf("TECHO5 is started from %q, want %q", got, wantImage)
						}
						return
					}
					code, why, err := Decide(g)
					// A return that was counted and never happened is lost, and the last one ends in the rescue system.
					counted := code == ExitStay && why == ReasonTries && in.returns == maxReturns-1 && in.trial == ""
					// Half of the last write can be all of the count as well: what stays was used up then, and
					// this is the next time the device is switched on.
					counted = counted || in.returns == returnNoSystem && wantCode == ExitStay && torn && n == writes && code == ExitReturn
					if (code != wantCode && !counted) || err != nil {
						t.Fatalf("the next run: %d %q, %v, want %d", code, why, err, wantCode)
					}
					if got := inRecovery(t, g.p); got != wantImage || got == "" {
						t.Errorf("the partition holds %q, want %q", got, wantImage)
					}
					// Which image it was is lost with half of it gone, when its trial's note named none.
					nameless := in.trial == "\n" && failedImages(g.p) == nil
					if got := failedImages(g.p); !slices.Equal(got, wantFailed) && !nameless {
						t.Errorf("failed images %v, want %v", got, wantFailed)
					}
					if m := readMisc(t, g.p); (m.Message == messageBoot) != (code == ExitReturn) {
						t.Errorf("message %q with code %d", m.Message, code)
					}
					if again := look(g.p); again.trial && wantCode == ExitReturn && in.returns >= 2 {
						t.Error("the trial goes on after it failed")
					}
				})
			}
		}
	}
}

// Every way through ends: a TECHO5 that never becomes healthy is given a handful of starts, and then the rescue
// system stays.
func TestDecideEnds(t *testing.T) {
	for name, in := range map[string]setup{"plain": {}, "trial": {trial: "sum", prev: true}} {
		g := in.device(t)
		starts := 0
		for ; starts < 20; starts++ {
			code, _, err := Decide(g)
			if err != nil {
				t.Fatal(err)
			}
			if code != ExitReturn {
				break
			}
			// The bootloader reads the message and clears it.
			setMisc(t, g.p, readMisc(t, g.p).Returns, "")
		}
		if want := map[string]int{"plain": 4, "trial": 7}[name]; starts != want {
			t.Errorf("%s: %d starts of TECHO5, want %d", name, starts, want)
		}
		if got := inRecovery(t, g.p); got != sum(oldImage) {
			t.Errorf("%s: the partition does not hold the old image", name)
		}
	}
}

func TestAgain(t *testing.T) {
	g := setup{returns: 4}.device(t)
	if err := g.PutTries(5); err != nil {
		t.Fatal(err)
	}
	if err := g.Again(); err != nil {
		t.Fatal(err)
	}
	if m := readMisc(t, g.p); m != (Misc{Message: messageBoot}) {
		t.Errorf("misc = %+v", m)
	}
	partition(t, g.p.Recovery, partSize, nil)
	setMisc(t, g.p, 4, "")
	if err := g.Again(); !errors.Is(err, errNoImage) {
		t.Errorf("Again without an image = %v", err)
	}
	if m := readMisc(t, g.p); m.Message != "" || m.Returns != 4 {
		t.Errorf("misc = %+v after a refusal", m)
	}
}
