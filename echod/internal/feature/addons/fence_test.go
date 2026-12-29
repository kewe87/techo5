package addons

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
)

// The image's fence around the add-ons on the device itself (techo5-firewall), run for real against an
// iptables that keeps its chains in files, and the daemon's one way through it (firewall.go).

const firewallScript = "../../../../tools/linux/rootfs/usr/local/sbin/techo5-firewall"

// mockIPTables is enough of iptables for the script: a chain is a file, a rule a line of it. With
// NO_OWNER set, a rule that uses the owner match fails, as on a kernel built without it.
const mockIPTables = `#!/bin/sh
d="$MOCK/${0##*/}"
[ "$1" = -w ] && shift
[ "$1" = -t ] && shift 2
op=$1 c=$2
shift 2
[ -n "$NO_OWNER" ] && case " $* " in *" owner "*) exit 2 ;; esac
case $op in
-N) [ -e "$d/$c" ] && exit 1; : > "$d/$c" ;;
-F) [ -e "$d/$c" ] || exit 1; : > "$d/$c" ;;
-X) [ -e "$d/$c" ] && [ ! -s "$d/$c" ] || exit 1; rm "$d/$c" ;;
-E) [ -e "$d/$c" ] || exit 1; mv "$d/$c" "$d/$1" ;;
-C) [ -e "$d/$c" ] && grep -qxF -e "$*" "$d/$c" ;;
-A) [ -e "$d/$c" ] || exit 1; printf '%s\n' "$*" >> "$d/$c" ;;
-I) [ -e "$d/$c" ] || exit 1
	case $1 in [0-9]*) shift ;; esac
	{ printf '%s\n' "$*"; cat "$d/$c"; } > "$d/$c.new" && mv "$d/$c.new" "$d/$c" ;;
-D) [ -e "$d/$c" ] && grep -qxF -e "$*" "$d/$c" || exit 1
	awk -v r="$*" '$0 == r && !done { done = 1; next } { print }' "$d/$c" > "$d/$c.new" && mv "$d/$c.new" "$d/$c" ;;
*) exit 2 ;;
esac
`

type scriptRig struct {
	dir, script string
	env         []string
}

func newScriptRig(t *testing.T, env ...string) scriptRig {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil || wasmHost {
		t.Skip("no shell to run the image's firewall with, or a Panel, which has none")
	}
	b, err := os.ReadFile(firewallScript)
	if err != nil {
		t.Fatal(err)
	}
	r := scriptRig{dir: t.TempDir()}
	bin := filepath.Join(r.dir, "bin")
	script := string(b)
	if !strings.Contains(script, "\nPATH=/usr/local/sbin:") {
		t.Fatal("the script no longer sets PATH as the mock expects")
	}
	script = strings.Replace(script, "\nPATH=/usr/local/sbin:", "\nPATH="+bin+":/usr/local/sbin:", 1)
	script = strings.ReplaceAll(script, "/run/", r.dir+"/run/")
	r.script = filepath.Join(r.dir, "techo5-firewall")
	for _, d := range []string{bin, filepath.Join(r.dir, "run")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(r.script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(mockIPTables), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(r.dir, tool), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, c := range []string{"INPUT", "OUTPUT"} {
			if err := os.WriteFile(filepath.Join(r.dir, tool, c), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.env = append(append(os.Environ(), "MOCK="+r.dir), env...)
	return r
}

func (r scriptRig) run(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("sh", r.script)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the firewall script: %v\n%s", err, out)
	}
	return string(out)
}

// rules is a chain's rules, and whether the chain is there.
func (r scriptRig) rules(t *testing.T, tool, name string) ([]string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, tool, name))
	if os.IsNotExist(err) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		return nil, true
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), true
}

// refused is what the fence has to refuse: every TCP port TECHO5 keeps for itself but SSH's.
func refused() []string {
	var ports []int
	for _, p := range catalog.Reserved {
		if p.Proto == "tcp" && p.Port != 22 {
			ports = append(ports, p.Port)
		}
	}
	slices.Sort(ports)
	want := []string{"-j " + localChain}
	for _, p := range ports {
		want = append(want, "-p tcp --dport "+strconv.Itoa(p)+" -j REJECT --reject-with tcp-reset")
	}
	return want
}

var fenceJump = "-o lo -p tcp -m owner --uid-owner " + strconv.Itoa(firstUID) + "-" + strconv.Itoa(lastUID) + " -j " + fenceChain

// The add-ons' users are refused TECHO5's ports over loopback, and nothing else; run again, nothing is
// doubled, and what the daemon let through stays.
func TestTheImageFencesAddonsOffTheDaemon(t *testing.T) {
	r := newScriptRig(t)
	r.run(t)
	through := "-p tcp --dport 8181 -m owner --uid-owner 30000 -j ACCEPT"
	for _, tool := range tools {
		if err := os.WriteFile(filepath.Join(r.dir, tool, localChain), []byte(through+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := r.run(t)
	if !strings.Contains(out, "add-ons kept off TECHO5's ports") {
		t.Errorf("not said:\n%s", out)
	}
	for _, tool := range tools {
		if got, _ := r.rules(t, tool, "OUTPUT"); !slices.Equal(got, []string{fenceJump}) {
			t.Errorf("%s OUTPUT: %q", tool, got)
		}
		if got, _ := r.rules(t, tool, fenceChain); !slices.Equal(got, refused()) {
			t.Errorf("%s %s: %q, want %q", tool, fenceChain, got, refused())
		}
		if got, _ := r.rules(t, tool, localChain); !slices.Equal(got, []string{through}) {
			t.Errorf("%s %s after a second run: %q", tool, localChain, got)
		}
	}
}

// A kernel without the owner match says so, leaves no chain for the daemon to fill, and the rest of the
// firewall stands.
func TestTheFenceWithoutTheOwnerMatch(t *testing.T) {
	r := newScriptRig(t, "NO_OWNER=1")
	out := r.run(t)
	out += r.run(t)
	if !strings.Contains(out, "add-ons could not be fenced") || strings.Contains(out, "a rule failed") {
		t.Errorf("said:\n%s", out)
	}
	for _, tool := range tools {
		in, _ := r.rules(t, tool, "TECHO5-IN")
		if len(in) == 0 || in[len(in)-1] != "-j DROP" {
			t.Errorf("%s TECHO5-IN is not whole: %q", tool, in)
		}
		if got, _ := r.rules(t, tool, "OUTPUT"); len(got) != 0 {
			t.Errorf("%s OUTPUT: %q", tool, got)
		}
		for _, c := range []string{fenceChain, localChain} {
			if _, there := r.rules(t, tool, c); there {
				t.Errorf("%s: %s is left behind", tool, c)
			}
		}
	}
}

// mediaRig has an add-on that plays media installed and running, on an image with the fence's chain, or
// without it.
func mediaRig(t *testing.T, fenced bool) *rig {
	t.Helper()
	if wasmHost {
		t.Skip("a Panel has no firewall")
	}
	r := newRig(t)
	if fenced {
		for _, tool := range tools {
			if err := r.tables.run(tool, "-N", localChain); err != nil {
				t.Fatal(err)
			}
		}
	}
	v := r.version("techo5-plex", "0.1.0", nil)
	v.API, v.Capabilities, v.Requires = 1, []string{"media"}, []string{"api1"}
	m := r.assets.put("/techo5-plex/0.1.0/addon.json", manifestFor("techo5-plex", v))
	v.Manifest = &m
	r.serve(catalog.Catalog{Format: 2, Serial: 1, Addons: []catalog.Addon{entry("techo5-plex", v)}})
	r.run()
	if err := r.m.Install(context.Background(), "techo5-plex", "0.1.0", r.shown("techo5-plex", "0.1.0"), true); err != nil {
		t.Fatal(err)
	}
	r.waitState("techo5-plex", StateRunning)
	return r
}

// An add-on that plays media is let through to the web port, where the DLNA renderer is, for its own
// user alone and only while it is kept running.
func TestAMediaAddonReachesTheRenderer(t *testing.T) {
	r := mediaRig(t, true)
	want := []string{"-p tcp --dport 8181 -m owner --uid-owner " + strconv.Itoa(firstUID) + " -j ACCEPT"}
	has := func(when string, want []string) {
		t.Helper()
		for _, tool := range tools {
			if got := r.tables.rules(tool, localChain); !slices.Equal(got, want) {
				t.Errorf("%s %s %s: %q, want %q", tool, localChain, when, got, want)
			}
		}
	}
	has("while it runs", want)
	_ = r.tables.run(tools[0], "-F", localChain)
	if repaired, _ := r.m.fw.check(); !repaired {
		t.Error("nothing was said to be missing")
	}
	has("after the repair", want)
	if err := r.m.Remove("techo5-plex", false); err != nil {
		t.Fatal(err)
	}
	has("after it was removed", nil)
}

// What a daemon that went down without closing left through is taken out again.
func TestTheWayThroughIsEmptiedAtStart(t *testing.T) {
	if wasmHost {
		t.Skip("a Panel has no firewall")
	}
	r := newRig(t)
	for _, tool := range tools {
		_ = r.tables.run(tool, "-N", localChain)
		_ = r.tables.run(tool, "-A", localChain, "-p", "tcp", "--dport", "8181", "-j", "ACCEPT")
	}
	r.m.fw.reset()
	for _, tool := range tools {
		if got := r.tables.rules(tool, localChain); len(got) != 0 {
			t.Errorf("%s %s: %q", tool, localChain, got)
		}
	}
}

// No other add-on is let through, and on an image without the fence nothing is made or complained of.
func TestNothingElseIsLetThrough(t *testing.T) {
	t.Run("no media capability", func(t *testing.T) {
		if wasmHost {
			t.Skip("a Panel has no firewall")
		}
		r, _ := plexRig(t)
		for _, tool := range tools {
			_ = r.tables.run(tool, "-N", localChain)
		}
		if err := r.m.Install(context.Background(), "techo5-plex", "0.1.0", r.shown("techo5-plex", "0.1.0"), true); err != nil {
			t.Fatal(err)
		}
		r.waitState("techo5-plex", StateRunning)
		for _, tool := range tools {
			if got := r.tables.rules(tool, localChain); len(got) != 0 {
				t.Errorf("%s %s: %q", tool, localChain, got)
			}
		}
	})
	t.Run("no fence in the image", func(t *testing.T) {
		r := mediaRig(t, false)
		for _, tool := range tools {
			if r.tables.there(tool, localChain) {
				t.Errorf("%s: %s was made", tool, localChain)
			}
		}
		if s := r.state("techo5-plex"); s.Firewall != "" {
			t.Errorf("said: %q", s.Firewall)
		}
	})
}
