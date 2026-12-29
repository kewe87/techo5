package addons

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
)

// The firewall: each running add-on's ports, opened on Wi-Fi in a chain of the daemon's own, and only
// while it runs.
//
// The image's firewall (tools/linux/rootfs/usr/local/sbin/techo5-firewall, and the Dot's) drops on
// Wi-Fi anything it does not name, and it runs at boot before the daemon. So the add-ons' chain is
// jumped to from the top of INPUT, ahead of TECHO5's own chain and the drop it ends in, as the Plex
// add-on's README does by hand. The legacy tools are the ones that work (the kernel has no nftables),
// and it has no multiport match, so each port, or range of ports, is a rule of its own. Only wlan0: a
// tailnet reaches the device through a chain of its own, which is for TECHO5's own ports only.
//
// The Dot's firewall flushes INPUT when it is run again, which takes the jump with it, and so does
// anybody running the Show's by hand. check puts the jump and the rules back, and the supervisor calls
// it every minute while an add-on runs.
//
// The other way, over the device itself, the image's firewall refuses every add-on TECHO5's ports, and
// the daemon lets one through to the web port where it needs it (letThrough).

const (
	chain = "TECHO5-ADDONS"
	iface = "wlan0"

	// The image's firewall refuses the add-ons' users TECHO5's own ports over the device itself
	// (fenceChain). localChain is the one way through it: the image makes it and jumps to it first, and
	// only the daemon puts rules in it. An image without the fence (an older one, or a kernel without
	// the owner match) has neither, and then there is nothing to let anybody through.
	fenceChain = "TECHO5-ADDON-LO"
	localChain = "TECHO5-ADDON-OK"

	// webPort is the daemon's web port (feature/web), where the DLNA renderer is.
	webPort = "8181"
)

var tools = []string{"iptables-legacy", "ip6tables-legacy"}

// runTool runs one iptables command; a variable, for tests.
var runTool = func(tool string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool, append([]string{"-w"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", tool, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

type firewall struct {
	run func(tool string, args ...string) error

	// disabled is whether the firewall does nothing at all: on a Panel there are no iptables to ask,
	// and a wasm module has no sockets to listen on anyway — its only stream is the one to the API.
	disabled bool

	mu     sync.Mutex
	open   map[string][]catalog.Port // by add-on id: what is open for it now
	local  map[string]uint32         // by add-on id: the user let through to the web port
	broken string                    // what check last could not put back, said once
}

func newFirewall(run func(string, ...string) error) *firewall {
	return &firewall{run: run, disabled: wasmHost, open: map[string][]catalog.Port{}, local: map[string]uint32{}}
}

// localRule is the rule that lets an add-on's user through to the web port, after the chain name.
func localRule(uid uint32) []string {
	return []string{"-p", "tcp", "--dport", webPort, "-m", "owner", "--uid-owner", strconv.FormatUint(uint64(uid), 10), "-j", "ACCEPT"}
}

// fenced is whether the image's firewall made the way through, which it does only with the fence.
func (f *firewall) fenced(tool string) bool { return f.run(tool, "-S", localChain) == nil }

// letThrough lets an add-on's user reach the web port over the device itself, for one that drives the
// DLNA renderer there. Where the image has no fence there is nothing to do, and nothing to say.
func (f *firewall) letThrough(id string, uid uint32) error {
	if f.disabled {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.local[id] = uid
	var failed []string
	for _, t := range tools {
		if !f.fenced(t) {
			continue
		}
		r := append([]string{localChain}, localRule(uid)...)
		if f.run(t, append([]string{"-C"}, r...)...) == nil {
			continue
		}
		if err := f.run(t, append([]string{"-A"}, r...)...); err != nil {
			failed = append(failed, err.Error())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("the firewall did not let it reach the device's web port: %s", strings.Join(failed, "; "))
	}
	return nil
}

// shutThrough takes an add-on's way through out again.
func (f *firewall) shutThrough(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	uid, ok := f.local[id]
	if !ok {
		return
	}
	delete(f.local, id)
	for _, t := range tools {
		r := append([]string{"-D", localChain}, localRule(uid)...)
		for range 4 { // every copy, should one have gone in twice
			if f.run(t, r...) != nil {
				break
			}
		}
	}
}

// rule is the rule for one port entry, after the chain name.
func rule(p catalog.Port) []string {
	lo, hi := p.Range()
	port := strconv.Itoa(lo)
	if hi != lo {
		port += ":" + strconv.Itoa(hi)
	}
	return []string{"-p", p.Proto, "--dport", port, "-j", "ACCEPT"}
}

func jump() []string { return []string{"INPUT", "-i", iface, "-j", chain} }

// reset empties the chains of whatever a daemon that went down without closing them left open.
func (f *firewall) reset() {
	if f.disabled {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range tools {
		_ = f.run(t, "-F", chain)
		_ = f.run(t, "-F", localChain)
	}
	f.open = map[string][]catalog.Port{}
	f.local = map[string]uint32{}
}

// ensure makes the chain and puts the jump to it at the top of INPUT, where they are missing.
func (f *firewall) ensure(tool string) error {
	_ = f.run(tool, "-N", chain) // there already, as often as not
	if f.run(tool, append([]string{"-C"}, jump()...)...) == nil {
		return nil
	}
	return f.run(tool, append([]string{"-I", "INPUT", "1"}, jump()[1:]...)...)
}

// openFor opens an add-on's ports. Every rule is tried, and what failed is said: an add-on whose ports
// could not all be opened still runs, reachable from the device itself, and the card says why it may
// not be from elsewhere.
func (f *firewall) openFor(id string, ports []catalog.Port) error {
	if len(ports) == 0 || f.disabled {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var failed []string
	for _, t := range tools {
		if err := f.ensure(t); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		for _, p := range ports {
			r := append([]string{chain}, rule(p)...)
			if f.run(t, append([]string{"-C"}, r...)...) == nil {
				continue
			}
			if err := f.run(t, append([]string{"-A"}, r...)...); err != nil {
				failed = append(failed, err.Error())
			}
		}
	}
	f.open[id] = ports
	if len(failed) > 0 {
		return fmt.Errorf("the firewall did not open every port: %s", strings.Join(failed, "; "))
	}
	return nil
}

// closeFor takes an add-on's ports out again. Ports are never shared between add-ons (install refuses
// one that asks for another's), so a rule removed here is nobody else's.
func (f *firewall) closeFor(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ports := f.open[id]
	delete(f.open, id)
	for _, t := range tools {
		for _, p := range ports {
			r := append([]string{"-D", chain}, rule(p)...)
			for range 4 { // every copy, should one have gone in twice
				if f.run(t, r...) != nil {
					break
				}
			}
		}
	}
}

// check puts back what something else took out: the jump, which the Dot's firewall takes with it when
// it flushes INPUT, and the rules, should the chain have been flushed. It reports whether anything was
// put back, and what could not be, which is said once (the caller logs it) and not again every minute
// until it changes: a tool missing from an image is missing for good.
func (f *firewall) check() (repaired bool, broken string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.open) == 0 && len(f.local) == 0 {
		return false, ""
	}
	var failed []string
	put := func(t string, check, fix func() error, what string) {
		if check() == nil {
			return
		}
		if fix() == nil && check() == nil {
			repaired = true
			return
		}
		failed = append(failed, t+" "+what)
	}
	for _, t := range tools {
		if len(f.local) > 0 && f.fenced(t) {
			for _, uid := range f.local {
				r := append([]string{localChain}, localRule(uid)...)
				put(t, func() error { return f.run(t, append([]string{"-C"}, r...)...) },
					func() error { return f.run(t, append([]string{"-A"}, r...)...) }, "the way to the web port")
			}
		}
		if len(f.open) == 0 {
			continue
		}
		put(t, func() error { return f.run(t, append([]string{"-C"}, jump()...)...) },
			func() error { return f.ensure(t) }, "jump to "+chain)
		for _, ports := range f.open {
			for _, p := range ports {
				r := append([]string{chain}, rule(p)...)
				put(t, func() error { return f.run(t, append([]string{"-C"}, r...)...) },
					func() error { return f.run(t, append([]string{"-A"}, r...)...) }, p.String())
			}
		}
	}
	now := strings.Join(failed, ", ")
	if now == f.broken {
		return repaired, ""
	}
	f.broken = now
	return repaired, now
}
