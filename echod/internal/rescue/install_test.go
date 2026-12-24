//go:build linux

package rescue

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/update"
)

func TestBootImage(t *testing.T) {
	big := testImage("radar", 3, partSize) // more than the partition
	other := testImage("crumpet", 3, 60000)
	changed := bytes.Clone(newImage)
	changed[4000] ^= 1
	for _, c := range []struct {
		name string
		send []byte
		sign func(t *testing.T) (m, sig []byte)
		want error
	}{
		{name: "good", send: newImage},
		{name: "too large", send: big, want: errFile},
		{name: "another board", send: other, want: errBoard},
		{name: "changed", send: changed, sign: func(t *testing.T) ([]byte, []byte) {
			return testSigner(t).release(t, "v1.0.20", nil, newImage)
		}, want: errFile},
		{name: "signed by another key", send: newImage, sign: func(t *testing.T) ([]byte, []byte) {
			s := testSigner(t)
			testSigner(t) // the key believed is this one
			return s.release(t, "v1.0.20", nil, newImage)
		}, want: errManifest},
		{name: "cut off", send: newImage[:len(newImage)-1], sign: func(t *testing.T) ([]byte, []byte) {
			return testSigner(t).release(t, "v1.0.20", nil, newImage)
		}, want: errFile},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := device(t)
			if c.sign == nil {
				c.sign = func(t *testing.T) ([]byte, []byte) { return testSigner(t).release(t, "v1.0.20", nil, c.send) }
			}
			m, sig := c.sign(t)
			fw, err := g.Take(m, sig, bytes.NewReader(c.send))
			if !errors.Is(err, c.want) {
				t.Fatalf("Take: %v, want %v", err, c.want)
			}
			if err != nil {
				if inRecovery(t, g.p) != sum(oldImage) {
					t.Error("the partition changed")
				}
				if exists(filepath.Join(g.p.Store, stageName)) {
					t.Error("the refused file is still there")
				}
				return
			}
			if fw.Kind != KindBoot || fw.Version != "v1.0.20" || fw.Older {
				t.Errorf("%+v", fw)
			}
			done, err := g.Install(t.Context(), fw)
			if err != nil || done != "done_boot" {
				t.Fatalf("Install = %q, %v", done, err)
			}
			if inRecovery(t, g.p) != sum(newImage) {
				t.Error("the new image is not in the partition")
			}
			if _, s, err := PrevBoot(g.p); err != nil || s != sum(oldImage) {
				t.Errorf("the previous image: %s, %v", s, err)
			}
			if st := look(g.p); !st.trial || st.trialSum != sum(newImage) {
				t.Error("the new image is not on trial")
			}
			// And if it never becomes healthy, the old one is back after two starts.
			setMisc(t, g.p, 2, "")
			if code, why, err := Decide(g); code != ExitReturn || why != ReasonTrialBack || inRecovery(t, g.p) != sum(oldImage) {
				t.Errorf("Decide = %d %q, %v", code, why, err)
			}
		})
	}
}

// The image does not say which board it is for. Then the signed release's name for it decides, and the page and
// the log say so.
func TestBootImageThatNamesNoBoard(t *testing.T) {
	silent := namedImage("", "mt8163", 6, 60000)
	g := device(t)
	key := testSigner(t)
	m, sig := key.releaseFor(t, "biscuit", "v1.0.20", nil, silent)
	if _, err := g.Take(m, sig, bytes.NewReader(silent)); !errors.Is(err, errFile) {
		t.Errorf("another board's boot image of the same release: %v", err)
	}
	m, sig = key.release(t, "v1.0.20", nil, silent)
	v := visitor(t, g)
	v.signIn()
	if _, b := v.send(v.token(), m, sig, silent); !strings.Contains(b, say(en, "ready_unsure")) || !strings.Contains(b, say(en, "ready_go")) {
		t.Error("the page does not say that the image names no board")
	}
	if !strings.Contains(v.get("/log"), "does not say which board") {
		t.Error("the log does not say that the image names no board")
	}
	fw := *v.s.staged
	if done, err := g.Install(t.Context(), fw); err != nil || done != "done_boot" || inRecovery(t, g.p) != sum(silent) {
		t.Errorf("Install = %q, %v", done, err)
	}

	m, sig = key.release(t, "v1.0.21", nil, newImage)
	if fw, err := g.Take(m, sig, bytes.NewReader(newImage)); err != nil || fw.Unsure {
		t.Errorf("an image that names this board: %+v, %v", fw, err)
	}
}

// The new image does not read back: the old one is put back, and that is read back too.
func TestBootImageThatDoesNotReadBack(t *testing.T) {
	g := device(t)
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, newImage)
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
		if _, err := f.WriteAt([]byte("worn"), 7000); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.InstallBoot(file, sum(newImage)); !errors.Is(err, ErrReadBack) {
		t.Errorf("InstallBoot = %v", err)
	}
	if inRecovery(t, g.p) != sum(oldImage) {
		t.Error("the old image is not back")
	}
	if exists(filepath.Join(g.p.Store, trialFile)) {
		t.Error("an image that was not installed is on trial")
	}
}

// A power cut at any write of an installation: the next start finds either a whole image or no whole one, and
// then stays in the rescue system, with a whole image to put back.
func TestBootImagePowerCuts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, newImage)
	g := device(t)
	seen := cut(g, 0, false)
	if _, err := g.InstallBoot(file, sum(newImage)); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= *seen; n++ {
		for _, torn := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", n, torn), func(t *testing.T) {
				g := device(t)
				setMisc(t, g.p, 0, "")
				cut(g, n, torn)
				// With the image in place, what is left is notes in the store, and no error stops it there.
				if _, err := g.InstallBoot(file, sum(newImage)); !errors.Is(err, errPower) && inRecovery(t, g.p) != sum(newImage) {
					t.Fatalf("InstallBoot = %v", err)
				}
				g.fault = nil
				if m := readMisc(t, g.p); m.Message != "" {
					t.Fatalf("message %q", m.Message)
				}
				code, why, err := Decide(g)
				switch got := inRecovery(t, g.p); {
				case err != nil:
					t.Fatal(err)
				case code == ExitReturn && got != sum(oldImage) && got != sum(newImage):
					t.Fatalf("TECHO5 is started from %q", got)
				case code == ExitStay && why != ReasonNoImage:
					t.Fatalf("stays because %q", why)
				case code == ExitStay:
					if err := g.RestoreBoot(); err != nil || inRecovery(t, g.p) != sum(oldImage) {
						t.Fatalf("the previous image could not be put back: %v", err)
					}
				}
			})
		}
	}
}

// An image that is itself on trial or failed does not push the last good one out.
func TestKeepBootKeepsTheGoodOne(t *testing.T) {
	third := testImage("radar", 5, 70000)
	file := filepath.Join(t.TempDir(), "image")
	put(t, file, third)
	for name, in := range map[string]setup{
		"on trial": {trial: "sum", prev: true},
		"broken":   {prev: true, image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage[:9000]) }},
		"failed before": {prev: true, image: func(t *testing.T, p Paths) {
			partition(t, p.Recovery, partSize, newImage)
			put(t, filepath.Join(p.Store, failedFile), []byte(sum(newImage)+"\n"))
		}},
	} {
		g := in.device(t)
		if _, err := g.InstallBoot(file, sum(third)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, s, err := PrevBoot(g.p); err != nil || s != sum(oldImage) {
			t.Errorf("%s: the previous image is %s, %v", name, s, err)
		}
		if st := look(g.p); st.sum != sum(third) || st.trialSum != sum(third) {
			t.Errorf("%s: %+v", name, st)
		}
	}
}

func TestBootImageWithoutAStore(t *testing.T) {
	g := setup{noStore: true}.device(t)
	m, sig := testSigner(t).release(t, "v1.0.20", system(t), newImage)
	if _, err := g.Take(m, sig, bytes.NewReader(system(t))); err == nil {
		t.Error("a system was taken with nowhere to put it")
	}
	fw, err := g.Take(m, sig, bytes.NewReader(newImage))
	if err != nil {
		t.Fatal(err)
	}
	if done, err := g.Install(t.Context(), fw); err != nil || done != "done_boot_memory" || inRecovery(t, g.p) != sum(newImage) {
		t.Errorf("Install = %q, %v", done, err)
	}
	if exists(g.p.Store) {
		t.Error("a store was made")
	}
}

func TestSystem(t *testing.T) {
	g := device(t)
	put(t, filepath.Join(g.p.Store, "slots/b.state"), []byte("bad\n"))
	put(t, filepath.Join(g.p.Store, "slots/b.flash"), []byte("1\n"))
	sys := system(t)
	m, sig := testSigner(t).release(t, "v1.0.5", sys, nil)
	fw, err := g.Take(m, sig, bytes.NewReader(sys))
	if err != nil || fw.Kind != KindSystem {
		t.Fatalf("Take = %+v, %v", fw, err)
	}
	if !fw.Older || fw.Expired {
		t.Errorf("v1.0.5 beside v1.0.10: %+v", fw)
	}
	if done, err := g.Install(t.Context(), fw); err != nil || done != "done_system" {
		t.Fatalf("Install = %q, %v", done, err)
	}
	slots, err := Slots(g.p)
	if err != nil {
		t.Fatal(err)
	}
	if b := slots[1]; b.State != "trial 2" || !b.Active || b.Release != "techo5 v1.0.20 radar" {
		t.Errorf("slot b = %+v", b)
	}
	if a := slots[0]; a.State != "good" || a.Active {
		t.Errorf("slot a = %+v", a)
	}
	b := filepath.Join(g.p.Store, "slots/b")
	if st, err := os.Stat(filepath.Join(b, "usr/local/bin/setuid")); err != nil || st.Mode()&os.ModeSetuid == 0 {
		t.Errorf("setuid is gone: %v, %v", st, err)
	}
	if st, err := os.Stat(filepath.Join(b, "etc/inittab")); err != nil || st.Mode().Perm() != 0o644 || st.ModTime().Unix() != 1_700_000_000 {
		t.Errorf("mode or time: %v, %v", st, err)
	}
	if to, err := os.Readlink(filepath.Join(b, "sbin/init")); err != nil || to != "/bin/busybox" {
		t.Errorf("sbin/init -> %q, %v", to, err)
	}
	x, _ := os.Stat(filepath.Join(b, "usr/local/bin/echod"))
	if y, err := os.Stat(filepath.Join(b, "usr/local/bin/again")); err != nil || !os.SameFile(x, y) {
		t.Errorf("the hard link is not one: %v", err)
	}
	for _, name := range []string{"slots/b.flash", stageName} {
		if exists(filepath.Join(g.p.Store, name)) {
			t.Errorf("%s is still there", name)
		}
	}
}

func TestSystemRefused(t *testing.T) {
	good := system(t)
	key := testSigner(t)
	m, sig := key.release(t, "v1.0.20", good, nil)
	testSigner(t) // another key is believed now
	g := device(t)
	if _, err := g.Take(m, sig, bytes.NewReader(good)); !errors.Is(err, errManifest) {
		t.Errorf("signed by another key: %v", err)
	}
	changed := bytes.Clone(good)
	changed[len(changed)/2] ^= 1
	m, sig = testSigner(t).release(t, "v1.0.20", good, nil)
	if _, err := g.Take(m, sig, bytes.NewReader(changed)); !errors.Is(err, errFile) {
		t.Errorf("changed: %v", err)
	}
	// More than the manifest says is not even read.
	endless := &counting{}
	if _, err := g.Take(m, sig, endless); !errors.Is(err, errFile) || endless.n > int64(len(good))+64<<10 {
		t.Errorf("an endless upload: %v after %d bytes", err, endless.n)
	}
	for _, gate := range []string{"migrating-618", "slot-volumes-618", "inplace.pending"} {
		g := device(t)
		put(t, filepath.Join(g.p.Store, gate), nil)
		file := filepath.Join(t.TempDir(), "system")
		put(t, file, good)
		if _, err := g.InstallRootfs(t.Context(), file, sum(good)); err == nil {
			t.Errorf("installed with %s", gate)
		}
	}
}

type counting struct{ n int64 }

func (c *counting) Read(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// What a tarball may not have. Each is signed, so only the unpacking is between it and the device.
func TestUnpackRefuses(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	put(t, outside, []byte("mine"))
	dots := strings.Repeat("../", 12)
	for name, more := range map[string][]entry{
		"a name upwards":               {{name: "../../active", body: "x"}},
		"a name upwards in the middle": {{name: "./etc/../../../x", body: "x"}},
		"an absolute name":             {{name: outside, body: "x"}},
		"a file through a link": {
			{name: "./way", kind: tar.TypeSymlink, link: filepath.Dir(outside)}, {name: "./way/outside", body: "x"}},
		"a hard link out of it":    {{name: "./hard", kind: tar.TypeLink, link: dots + outside[1:]}},
		"a hard link to a link":    {{name: "./hard", kind: tar.TypeLink, link: "./sbin/init"}},
		"a hard link to nothing":   {{name: "./hard", kind: tar.TypeLink, link: "./nowhere"}},
		"a block device":           {{name: "./dev/mmcblk0", kind: tar.TypeBlock}},
		"a character device":       {{name: "./dev/null", kind: tar.TypeChar}},
		"a pipe":                   {{name: "./pipe", kind: tar.TypeFifo}},
		"a file twice":             {{name: "./etc/inittab", body: "again"}},
		"a file where a link is":   {{name: "./sbin/init", body: "x"}},
		"a file below a file":      {{name: "./etc/inittab/x", body: "x"}},
		"a name with a line in it": {{name: "./a\nb", body: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := device(t)
			put(t, filepath.Join(g.p.Store, "slots/b.state"), []byte("bad\n"))
			file := filepath.Join(t.TempDir(), "system")
			b := system(t, more...)
			put(t, file, b)
			if _, err := g.InstallRootfs(t.Context(), file, sum(b)); err == nil {
				t.Fatal("it was installed")
			} else if !strings.Contains(err.Error(), "unpacking") {
				t.Fatalf("refused for another reason: %v", err)
			}
			if got, _ := os.ReadFile(outside); string(got) != "mine" {
				t.Error("a file outside changed")
			}
			slots, err := Slots(g.p)
			if err != nil || slots[1].There || slots[1].State != "none" || !slots[0].Active || slots[0].State != "good" {
				t.Errorf("the slots are %+v, %v", slots, err)
			}
		})
	}
}

// Power cuts while a system is installed: slot a, the good one, is what starts, or b is whole and on trial.
func TestSystemPowerCuts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "system")
	b := system(t)
	put(t, file, b)
	g := device(t)
	seen := cut(g, 0, false)
	if _, err := g.InstallRootfs(t.Context(), file, sum(b)); err != nil {
		t.Fatal(err)
	}
	if *seen < 5 {
		t.Fatalf("%d steps seen", *seen)
	}
	for n := 1; n <= *seen; n++ {
		g := device(t)
		cut(g, n, true)
		if _, err := g.InstallRootfs(t.Context(), file, sum(b)); !errors.Is(err, errPower) {
			t.Fatalf("cut %d: %v", n, err)
		}
		slots, err := Slots(g.p)
		if err != nil {
			t.Fatal(err)
		}
		if a := slots[0]; a.State != "good" || !a.There {
			t.Errorf("cut %d: slot a = %+v", n, a)
		}
		if x := slots[1]; x.Active && x.State != "trial 2" {
			t.Errorf("cut %d: slot b is active and %+v", n, x)
		}
		g.fault = nil
		if _, err := g.InstallRootfs(t.Context(), file, sum(b)); err != nil {
			t.Errorf("after cut %d: %v", n, err)
		}
	}
}

func TestSwitch(t *testing.T) {
	g := device(t)
	put(t, filepath.Join(g.p.Store, "slots/b.state"), []byte("bad\n"))
	if err := g.Switch("b"); err != nil {
		t.Fatal(err)
	}
	slots, _ := Slots(g.p)
	if !slots[1].Active || slots[1].State != "trial 2" {
		t.Errorf("slot b = %+v", slots[1])
	}
	if err := g.Switch("a"); err != nil {
		t.Fatal(err)
	}
	if slots, _ = Slots(g.p); !slots[0].Active || slots[0].State != "good" {
		t.Errorf("slot a = %+v", slots[0])
	}
	for _, s := range []string{"", "c", "../a"} {
		if err := g.Switch(s); err == nil {
			t.Errorf("switched to %q", s)
		}
	}
	if err := g.Remove("slots/b"); err != nil {
		t.Fatal(err)
	}
	if err := g.Switch("b"); err == nil {
		t.Error("switched to an empty slot")
	}
}

func TestSpare(t *testing.T) {
	for _, c := range []struct{ a, b, active, want string }{
		{"good", "good", "a", "b"}, {"good", "good", "b", "a"}, {"good", "bad", "b", "b"}, {"bad", "good", "b", "a"},
		{"good", "trial 1", "b", "b"}, {"bad", "bad", "a", "b"}, {"none", "none", "", "a"},
	} {
		if got := spare([]Slot{{Name: "a", State: c.a, Active: c.active == "a"}, {Name: "b", State: c.b, Active: c.active == "b"}}); got != c.want {
			t.Errorf("a %s, b %s, active %q: %s, want %s", c.a, c.b, c.active, got, c.want)
		}
	}
}

// Fetch holds the release address to the release key, and hands the clock's fault on.
func TestFetch(t *testing.T) {
	g := device(t)
	was := fetchRelease
	defer func() { fetchRelease = was }()
	var key string
	fetchRelease = func(_ context.Context, k string) (update.Manifest, error) {
		key = k
		return update.Manifest{Version: "v9.9.9"}, nil
	}
	if _, err := g.Fetch(t.Context(), KindSystem, nil); err == nil || key != releaseKey || key == "" {
		t.Errorf("Fetch asked with key %q: %v", key, err)
	}
	fetchRelease = func(context.Context, string) (update.Manifest, error) { return update.Manifest{}, update.ErrClock }
	if _, err := g.Fetch(t.Context(), KindBoot, nil); !errors.Is(err, update.ErrClock) {
		t.Errorf("Fetch without a clock: %v", err)
	}
}
