//go:build linux

package rescue

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The ways a store can be out of order, and one that is not.
const (
	storeFine     = "store fine"
	storeFull     = "store full"
	storeReadOnly = "store read-only"
	storeMissing  = "store missing"
)

var storeModes = []string{storeFine, storeFull, storeReadOnly, storeMissing}

// storeFault is what a write meets in such a store, or nil.
func storeFault(mode, op string) error {
	switch op {
	case "message", triesTag, returnTag, "boot image":
		return nil // not in the store
	}
	switch {
	case strings.HasSuffix(op, "in memory"):
		return nil
	case mode == storeReadOnly:
		return syscall.EROFS
	case mode == storeFull && !strings.HasPrefix(op, "remove ") && !strings.HasPrefix(op, "rename ") && !strings.HasPrefix(op, "stage "):
		return syscall.ENOSPC
	}
	return nil
}

// spoilStore puts the device's store into a mode for good, and has the power go at the n-th write that gets
// as far as the flash. It returns how many did.
func spoilStore(t *testing.T, g *Guard, mode string, n int, torn bool) *int {
	t.Helper()
	if mode == storeMissing {
		if err := os.RemoveAll(g.p.Store); err != nil {
			t.Fatal(err)
		}
	}
	seen := cut(g, n, torn)
	power := g.fault
	g.fault = func(op string, size int) (int, error) {
		if err := storeFault(mode, op); err != nil {
			return 0, err
		}
		return power(op, size)
	}
	return seen
}

var thirdImage = testImage("radar", 5, 70000)

// TestCutAfterEveryWrite cuts the power at each write of all that changes TECHO5's partition, from every count
// and with every kind of store, and lets the device go on from there with firmware that never becomes healthy.
// Then:
//
//   - it is never started from a partition without a whole image;
//   - it ends in the rescue system after a handful of starts;
//   - an image is only taken back, or written down as failed, after it had a start.
func TestCutAfterEveryWrite(t *testing.T) {
	small := testImage("radar", 1, 50000)
	next := testImage("radar", 2, 60000)
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, thirdImage)
	acts := map[string]struct {
		trial bool // the image in the partition is on trial
		do    func(g *Guard) error
	}{
		"start":                {false, nil},
		"start on trial":       {true, nil},
		"install":              {false, func(g *Guard) error { _, err := g.InstallBoot(file, sum(thirdImage)); return err }},
		"install over a trial": {true, func(g *Guard) error { _, err := g.InstallBoot(file, sum(thirdImage)); return err }},
		"put back":             {false, func(g *Guard) error { return g.RestoreBoot() }},
	}
	for name, act := range acts {
		for _, returns := range []int{0, 1, 2, 3, 4, 5, returnNoSystem} {
			for _, mode := range storeModes {
				t.Run(fmt.Sprintf("%s/%d/%s", name, returns, mode), func(t *testing.T) {
					t.Parallel()
					run := func(n int, torn bool) int {
						where := fmt.Sprintf("%s, count %d, %s, cut %d (%v)", name, returns, mode, n, torn)
						g := device(t)
						put(t, filepath.Join(g.p.Store, prevImage), small)
						partition(t, g.p.Recovery, partSize, next)
						setMisc(t, g.p, returns, "")
						if act.trial {
							put(t, filepath.Join(g.p.Store, trialFile), []byte(sum(next)+"\n"))
						}
						seen := spoilStore(t, g, mode, n, torn)
						starts := map[string]int{sum(next): returns, sum(small): 1}
						if act.do != nil {
							err := act.do(g)
							if n == 0 && err != nil && !(name == "put back" && mode == storeMissing) {
								t.Errorf("%s: %v", where, err)
							}
							if n == 0 && err == nil && inRecovery(t, g.p) == sum(next) {
								t.Errorf("%s: nothing was done", where)
							}
						} else {
							_, _, _ = Decide(g)
						}
						writes := *seen
						spoilStore(t, g, mode, 0, false) // the power is back, the store is as it was
						total := 0
						for ; total < 20; total++ {
							if readMisc(t, g.p).Message == messageBoot {
								now := inRecovery(t, g.p)
								if now == "" {
									t.Errorf("%s: started without a whole boot image", where)
									break
								}
								starts[now]++
								count := readMisc(t, g.p).Returns
								if returns == returnNoSystem {
									count = returnNoSystem // and it finds none again
								}
								setMisc(t, g.p, count, "")
							}
							before := inRecovery(t, g.p)
							code, why, err := Decide(g)
							if after := inRecovery(t, g.p); before != "" && after != before && starts[before] == 0 {
								t.Errorf("%s: %s was taken back without a start", where, short(before))
							}
							if code != ExitReturn {
								if why == "" {
									t.Errorf("%s: it stays without a reason, %v", where, err)
								}
								break
							}
						}
						if total > 9 {
							t.Errorf("%s: %d starts and no end", where, total)
						}
						for _, bad := range failedImages(g.p) {
							if starts[bad] == 0 {
								t.Errorf("%s: %s counts as failed without a start", where, short(bad))
							}
						}
						return writes
					}
					writes := run(0, false)
					for n := 1; n <= writes; n++ {
						run(n, false)
						run(n, true)
					}
				})
			}
		}
	}
}

// A device that finds no system stays here, and tries one normal start each time it is switched on, for as long
// as that takes. Its systems get their tries then, or its init would not start one that is back.
func TestNoSystemIsTriedAgain(t *testing.T) {
	g := setup{returns: returnNoSystem}.device(t)
	for range 3 {
		if err := g.PutTries(5); err != nil {
			t.Fatal(err)
		}
		if code, why, err := Decide(g); code != ExitStay || why != ReasonNoSystem || err != nil {
			t.Fatalf("Decide = %d %q, %v", code, why, err)
		}
		if got := Why(g.p); got != ReasonNoSystem {
			t.Errorf("the page is told %q", got)
		}
		if m := readMisc(t, g.p); m != (Misc{}) {
			t.Errorf("misc = %+v", m)
		}
		// Switched off and on.
		if code, _, err := Decide(g); code != ExitReturn || err != nil {
			t.Fatalf("switched on again: %d, %v", code, err)
		}
		setMisc(t, g.p, returnNoSystem, "")
	}
}

// A repair, and then the plug instead of the button: the new image gets its starts, whatever the count was.
func TestInstalledThenUnplugged(t *testing.T) {
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, newImage)
	for _, returns := range []int{0, 2, 4, 5, 99} {
		g := setup{returns: returns}.device(t)
		if err := g.PutTries(5); err != nil {
			t.Fatal(err)
		}
		if _, err := g.InstallBoot(file, sum(newImage)); err != nil {
			t.Fatal(err)
		}
		if m := readMisc(t, g.p); m.Tries != 0 {
			t.Errorf("from %d: TECHO5's own count is still %d", returns, m.Tries)
		}
		code, why, err := Decide(g)
		if code != ExitReturn || why != ReasonNone || inRecovery(t, g.p) != sum(newImage) {
			t.Errorf("from %d: Decide = %d %q, %v, with %s in the partition", returns, code, why, err, short(inRecovery(t, g.p)))
		}
		if bad := failedImages(g.p); len(bad) > 0 {
			t.Errorf("from %d: %v counts as failed", returns, bad)
		}
	}
}

// An image known to be bad is not kept as the one to go back to, with or without another there.
func TestFailedImageIsNeverThePreviousOne(t *testing.T) {
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, thirdImage)
	for name, in := range map[string]setup{
		"its trial failed": {returns: 2, trial: "sum"},
		"written down as failed": {returns: 4, image: func(t *testing.T, p Paths) {
			partition(t, p.Recovery, partSize, newImage)
			put(t, filepath.Join(p.Store, failedFile), []byte(sum(newImage)+"\n"))
		}},
	} {
		g := in.device(t)
		if _, err := g.InstallBoot(file, sum(thirdImage)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, s, err := PrevBoot(g.p); err == nil {
			t.Errorf("%s: %s is the previous image", name, short(s))
		}
		// It is put back all the same when the new one cannot be written: a bad image is better than half of one.
		g = in.device(t)
		spoil := 0
		g.afterWrite = func(op string) {
			if spoil++; op == "boot image" && spoil < 1000 {
				spoil = 1000
				f, err := os.OpenFile(g.p.Recovery, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				_, _ = f.WriteAt([]byte("worn"), 7000)
			}
		}
		if _, err := g.InstallBoot(file, sum(thirdImage)); !errors.Is(err, ErrReadBack) || inRecovery(t, g.p) != sum(newImage) {
			t.Errorf("%s: %v, with %q in the partition", name, err, short(inRecovery(t, g.p)))
		}
	}
	// Installed by hand once more, a failed image has a new trial, and nothing from the old one counts against it.
	g := setup{prev: true}.device(t)
	put(t, filepath.Join(g.p.Store, failedFile), []byte(sum(thirdImage)+"\n"+sum(newImage)+"\n"))
	if _, err := g.InstallBoot(file, sum(thirdImage)); err != nil {
		t.Fatal(err)
	}
	if got := failedImages(g.p); !slices.Equal(got, []string{sum(newImage)}) {
		t.Errorf("failed images %v", got)
	}
}

// A store that takes nothing any more does not keep the partition from being repaired.
func TestRepairWithoutAWorkingStore(t *testing.T) {
	for _, mode := range []string{storeFull, storeReadOnly} {
		g := setup{returns: 2, trial: "sum", prev: true}.device(t)
		spoilStore(t, g, mode, 0, false)
		if code, why, err := Decide(g); code != ExitReturn || why != ReasonTrialBack || inRecovery(t, g.p) != sum(oldImage) {
			t.Errorf("%s: Decide = %d %q, %v", mode, code, why, err)
		}

		g = setup{prev: true, image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage) }}.device(t)
		spoilStore(t, g, mode, 0, false)
		if err := g.RestoreBoot(); err != nil || inRecovery(t, g.p) != sum(oldImage) {
			t.Errorf("%s: RestoreBoot = %v", mode, err)
		}

		g = setup{image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, nil) }}.device(t)
		spoilStore(t, g, mode, 0, false)
		m, sig := testSigner(t).release(t, "v1.0.20", system(t), newImage)
		fw, err := g.Take(m, sig, bytes.NewReader(newImage))
		if err != nil {
			t.Errorf("%s: Take = %v", mode, err)
			continue
		}
		if done, err := g.Install(t.Context(), fw); err != nil || done != "done_boot_memory" || inRecovery(t, g.p) != sum(newImage) {
			t.Errorf("%s: Install = %q, %v", mode, done, err)
		}
		if _, err := g.Take(m, sig, bytes.NewReader(system(t))); err == nil && mode == storeReadOnly {
			t.Errorf("%s: a system was taken with nowhere to put it", mode)
		}
	}
}

// The same on a real directory that takes no files, rather than one a test's hook speaks for.
func TestRepairWithAnUnwritableStore(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	g := setup{returns: 3, trial: "sum", prev: true}.device(t)
	put(t, filepath.Join(g.p.Store, incoming, "x"), nil)
	for _, dir := range []string{g.p.Store, filepath.Join(g.p.Store, incoming)} {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o755)
	}
	if code, why, err := Decide(g); code != ExitReturn || why != ReasonTrialBack || inRecovery(t, g.p) != sum(oldImage) {
		t.Errorf("Decide = %d %q, %v", code, why, err)
	}
	m, sig := testSigner(t).release(t, "v1.0.20", nil, newImage)
	fw, err := g.Take(m, sig, bytes.NewReader(newImage))
	if err != nil {
		t.Fatal(err)
	}
	if done, err := g.Install(t.Context(), fw); err != nil || done != "done_boot_memory" {
		t.Errorf("Install = %q, %v", done, err)
	}
}

// A boot image that is downloaded finds its place in memory too.
func TestDownloadWithoutAWorkingStore(t *testing.T) {
	for _, mode := range []string{storeFine, storeReadOnly, storeMissing} {
		g := device(t)
		spoilStore(t, g, mode, 0, false)
		s := newSite(t)
		s.publish(t, testSigner(t), "files.example/", "https://files.example/", nil, newImage)
		o, err := g.Look(t.Context(), "https://files.example/manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		fw, err := g.TakeOffer(t.Context(), o, KindBoot, nil)
		if err != nil {
			t.Errorf("%s: %v", mode, err)
			continue
		}
		if in := strings.HasPrefix(fw.file, g.p.Store); in != (mode == storeFine) {
			t.Errorf("%s: it is in %s", mode, fw.file)
		}
		if _, err := g.Install(t.Context(), fw); err != nil || inRecovery(t, g.p) != sum(newImage) {
			t.Errorf("%s: Install = %v", mode, err)
		}
	}
}

// An image put there by hand,with the note of an earlier trial left behind, is not that trial's.
func TestTrialIsOnlyForItsOwnImage(t *testing.T) {
	for returns := range 6 {
		g := setup{returns: returns, trial: "sum", prev: true, image: func(t *testing.T, p Paths) {
			partition(t, p.Recovery, partSize, thirdImage)
		}}.device(t)
		code, why, err := Decide(g)
		if inRecovery(t, g.p) != sum(thirdImage) || err != nil {
			t.Errorf("count %d: the image was replaced: %d %q, %v", returns, code, why, err)
		}
		if want := map[bool]Reason{true: ReasonTries}[returns >= maxReturns]; why != want {
			t.Errorf("count %d: %q, want %q", returns, why, want)
		}
	}
}

// Half of an image on trial is replaced by the previous one at once: there is nothing to try.
func TestHalfATrialImage(t *testing.T) {
	half := func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage[:len(newImage)/2]) }
	for returns := range 6 {
		g := setup{returns: returns, trial: "sum", prev: true, image: half}.device(t)
		if code, why, err := Decide(g); code != ExitReturn || why != ReasonTrialBack || inRecovery(t, g.p) != sum(oldImage) {
			t.Errorf("count %d: Decide = %d %q, %v", returns, code, why, err)
		}
		if bad := failedImages(g.p); (len(bad) > 0) != (returns >= maxTrialReturns) {
			t.Errorf("count %d: failed images %v", returns, bad)
		}
	}
	g := setup{trial: "sum", image: half}.device(t)
	if code, why, _ := Decide(g); code != ExitStay || why != ReasonNoImage {
		t.Errorf("without a previous image: %d %q", code, why)
	}
}

// The image that is put back finds TECHO5's own count at zero, or its init would not start a system.
func TestTrialBackClearsTheTries(t *testing.T) {
	g := setup{returns: 2, trial: "sum", prev: true}.device(t)
	if err := g.PutTries(5); err != nil {
		t.Fatal(err)
	}
	if code, why, err := Decide(g); code != ExitReturn || why != ReasonTrialBack {
		t.Fatalf("Decide = %d %q, %v", code, why, err)
	}
	if m := readMisc(t, g.p); m.Tries != 0 || m.Returns != 0 {
		t.Errorf("misc = %+v", m)
	}
}

// What was running is kept when the previous image is put back, so the way back is open; and it is put back
// itself when the other cannot be written.
func TestRestoreBootKeepsWhatWasThere(t *testing.T) {
	in := setup{returns: 4, prev: true, image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage) }}
	g := in.device(t)
	if err := g.RestoreBoot(); err != nil || inRecovery(t, g.p) != sum(oldImage) {
		t.Fatalf("RestoreBoot = %v", err)
	}
	if _, s, err := PrevBoot(g.p); err != nil || s != sum(newImage) {
		t.Errorf("the previous image is now %s, %v", short(s), err)
	}
	if m := readMisc(t, g.p); m.Returns != 0 || m.Tries != 0 {
		t.Errorf("misc = %+v", m)
	}
	if err := g.RestoreBoot(); err != nil || inRecovery(t, g.p) != sum(newImage) {
		t.Errorf("back again: %v", err)
	}

	g = in.device(t)
	spoilt := false
	g.afterWrite = func(op string) {
		if op != "boot image" || spoilt {
			return
		}
		spoilt = true
		f, err := os.OpenFile(g.p.Recovery, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_, _ = f.WriteAt([]byte("worn"), 7000)
	}
	if err := g.RestoreBoot(); !errors.Is(err, ErrReadBack) || inRecovery(t, g.p) != sum(newImage) {
		t.Errorf("a write that failed: %v, with %q in the partition", err, short(inRecovery(t, g.p)))
	}
	if _, s, err := PrevBoot(g.p); err != nil || s != sum(oldImage) {
		t.Errorf("the previous image is %s, %v", short(s), err)
	}

	// One that failed its trial is not worth keeping.
	g = setup{returns: 2, trial: "sum", prev: true}.device(t)
	if err := g.RestoreBoot(); err != nil || inRecovery(t, g.p) != sum(oldImage) {
		t.Fatalf("RestoreBoot = %v", err)
	}
	if _, s, _ := PrevBoot(g.p); s != sum(oldImage) || !slices.Contains(failedImages(g.p), sum(newImage)) || look(g.p).trial {
		t.Errorf("after a trial: previous %s, failed %v", short(s), failedImages(g.p))
	}
}
