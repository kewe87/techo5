package streaming

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
)

// firewallRules runs the image's firewall script against an iptables that only writes down what it is
// asked, with AirPlay 2's programs there and the kernel's range for ports it picks as given ("" for a
// kernel that does not say), and answers with every command.
func firewallRules(t *testing.T, portRange string) []string {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no shell to run the image's firewall with")
	}
	b, err := os.ReadFile("../../../../tools/linux/rootfs/usr/local/sbin/techo5-firewall")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Asked whether a rule is there, or to delete one, it says no, or the script would delete for ever.
	mock := "#!/bin/sh\n[ \"$1\" = -w ] && shift\necho \"${0##*/} $*\" >> \"$MOCK_LOG\"\ncase $1 in -C|-D) exit 1 ;; esac\n"
	for _, name := range []string{"iptables-legacy", "ip6tables-legacy"} {
		file(name, mock)
	}
	file("techo5-shairport-sync", "#!/bin/sh\n")
	file("techo5-nqptp", "#!/bin/sh\n")
	// As /proc/sys does it: the kernel gives an entry only to a read from its start, so the shell's read, a
	// byte at a time, does not get the range, and cat, which reads it whole, does. There is no file at the
	// name the script is given, and only this cat answers for it.
	ports := filepath.Join(dir, "range")
	if portRange != "" {
		file("range.whole", portRange+"\n")
	}
	file("cat", "#!/bin/sh\n[ \"$1\" = \""+ports+"\" ] && set -- \""+ports+".whole\"\nexec /bin/cat \"$@\"\n")

	script := string(b)
	for _, r := range [][2]string{
		{"\nPATH=/usr/local/sbin:", "\nPATH=" + dir + ":/usr/local/sbin:"},
		{"/usr/local/bin/techo5-", dir + "/techo5-"},
		{"/run/", dir + "/"},
	} {
		if !strings.Contains(script, r[0]) {
			t.Fatalf("the script no longer has %q", r[0])
		}
		script = strings.ReplaceAll(script, r[0], r[1])
	}
	script = strings.ReplaceAll(script, "/proc/sys/net/ipv4/ip_local_port_range", ports)

	cmd := exec.Command("sh", file("firewall", script))
	cmd.Env = append(os.Environ(), "MOCK_LOG="+filepath.Join(dir, "log"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the firewall script: %v\n%s", err, out)
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(log)), "\n")
}

// added is the rules appended to a chain.
func added(log []string, tool, chain string) []string {
	var out []string
	for _, l := range log {
		if rest, ok := strings.CutPrefix(l, tool+" -A "+chain+" "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// A sender seen on 7000 is let in to the ports the receiver can be given, those the kernel picks, and no
// others: never one of TECHO5's own services, however low the range was set.
func TestTheAirPlay2WindowIsTheKernelsOwnPorts(t *testing.T) {
	for _, c := range []struct{ say, portRange, want string }{
		{"the kernel's usual range", "32768\t60999", "32768:60999"},
		{"another range", "40000 50000", "40000:50000"},
		{"a range set low", "1024\t65535", "10000:65535"},
		{"no range to read", "", "32768:60999"},
		{"half a range", "32768", "32768:60999"},
		{"not numbers", "a b", "32768:60999"},
	} {
		t.Run(c.say, func(t *testing.T) {
			log := firewallRules(t, c.portRange)
			for tool, list := range map[string]string{
				"iptables-legacy":  "AIRPLAY",
				"ip6tables-legacy": "AIRPLAY6 --mask ffff:ffff:ffff:ffff::",
			} {
				seen := " -m recent --name " + list + " --rcheck --seconds 600 -j ACCEPT"
				want := []string{
					"-p tcp --dport 7000 -m recent --name " + list + " --set",
					"-p tcp --dport 7000 -j ACCEPT",
					"-p udp --dport 319:320 -j ACCEPT",
					"-p tcp --dport " + c.want + seen,
					"-p udp --dport " + c.want + seen,
				}
				if got := added(log, tool, airplay2Chain); !slices.Equal(got, want) {
					t.Errorf("%s: %q, want %q", tool, got, want)
				}
			}
			var lo, hi int
			if _, err := fmt.Sscanf(c.want, "%d:%d", &lo, &hi); err != nil {
				t.Fatal(err)
			}
			for _, p := range catalog.Reserved {
				from, to := p.Range()
				if from <= hi && to >= lo {
					t.Errorf("the window holds TECHO5's own %s", p)
				}
			}
		})
	}
}

// Classic AirPlay's ports, which the Wi-Fi chain lets in from anybody, are the ones both receivers are
// configured with.
func TestTheClassicAirPlayPortsAreTheOnesLetIn(t *testing.T) {
	log := firewallRules(t, "32768\t60999")
	want := fmt.Sprintf("-p udp --dport %d:%d -j ACCEPT", airplayUDPBase, airplayUDPBase+airplayUDPCount-1)
	for _, tool := range []string{"iptables-legacy", "ip6tables-legacy"} {
		if !slices.Contains(added(log, tool, "TECHO5-IN"), want) {
			t.Errorf("%s TECHO5-IN lacks %q", tool, want)
		}
	}
	for _, airplay2 := range []bool{false, true} {
		conf := shairportConf("Kitchen", "/run/x", airplay2, false)
		for _, line := range []string{fmt.Sprintf("udp_port_base = %d;", airplayUDPBase), fmt.Sprintf("udp_port_range = %d;", airplayUDPCount)} {
			if !strings.Contains(conf, line) {
				t.Errorf("airplay2=%v: the configuration lacks %q:\n%s", airplay2, line, conf)
			}
		}
	}
}
