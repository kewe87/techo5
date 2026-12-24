//go:build linux

package rescue

import (
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The networks, in wpa_supplicant's configuration format. TECHO5 keeps them on userdata; a copy in the store
// is for a device whose userdata is gone.

// saved is one network= block, by its keys, with the values as the supplicant reads them.
type saved struct {
	keys   []string
	values map[string]string
}

// networkKeys are the settings of a network taken over from Fire OS's file. Its supplicant writes some that
// this one does not know, and one unknown key loses the whole file. TECHO5's own file is taken as it is.
var networkKeys = map[string]bool{
	"ssid": true, "scan_ssid": true, "psk": true, "key_mgmt": true, "sae_password": true, "ieee80211w": true,
	"proto": true, "pairwise": true, "group": true, "auth_alg": true, "priority": true,
	"eap": true, "identity": true, "anonymous_identity": true, "password": true, "phase1": true, "phase2": true,
}

// networksIn reads the network= blocks of a configuration, a line at a time as the supplicant does.
func networksIn(text string) []saved {
	var out []saved
	var cur *saved
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		switch {
		case cur == nil:
			if strings.ReplaceAll(line, " ", "") == "network={" {
				cur = &saved{values: map[string]string{}}
			}
		case line == "}":
			if cur.ssid() != "" {
				out = append(out, *cur)
			}
			cur = nil
		default:
			if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(k, "#") {
				cur.set(strings.TrimSpace(k), strings.TrimSpace(v))
			}
		}
	}
	return out
}

// fromFireOS is a network with only the settings this supplicant knows for certain.
func (s saved) fromFireOS() saved {
	out := saved{values: map[string]string{}}
	for _, k := range s.keys {
		if networkKeys[k] {
			out.set(k, s.values[k])
		}
	}
	return out
}

func (s *saved) set(k, v string) {
	if _, had := s.values[k]; !had {
		s.keys = append(s.keys, k)
	}
	s.values[k] = v
}

// ssid is the network's name: hex, or between the first quote and the last.
func (s saved) ssid() string { return ssidValue(s.values["ssid"]) }

func ssidValue(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	if b, err := hex.DecodeString(v); err == nil {
		return string(b)
	}
	return ""
}

// secrets are the values of a network that must not get out.
func (s saved) secrets() []string {
	var out []string
	for _, k := range []string{"psk", "sae_password", "password"} {
		if v := s.values[k]; v != "" {
			out = append(out, strings.Trim(v, `"`))
		}
	}
	return out
}

func (s saved) block() string {
	var b strings.Builder
	b.WriteString("network={\n")
	for _, k := range s.keys {
		b.WriteString("\t" + k + "=" + s.values[k] + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// configFor is a whole configuration with its control socket in ctrl.
func configFor(ctrl string, networks []saved) string {
	var b strings.Builder
	b.WriteString("ctrl_interface=" + ctrl + "\nupdate_config=0\n")
	for _, n := range networks {
		b.WriteString(n.block())
	}
	return b.String()
}

// Network is one a person gave: its name and, unless it is open, its password.
type Network struct{ SSID, Password string }

func (n Network) check() error {
	switch {
	case n.SSID == "" || len(n.SSID) > 32:
		return errors.New("rescue: a network's name has 1 to 32 characters")
	case n.Password != "" && (len(n.Password) < 8 || len(n.Password) > 64):
		return errors.New("rescue: a Wi-Fi password has 8 to 63 characters")
	}
	return nil
}

// saved is the network with its key worked out, so that the password itself is written nowhere, and both name
// and key in hex, the one form that nothing has to unquote. 64 hex digits are such a key already.
func (n Network) saved() saved {
	s := saved{values: map[string]string{}}
	s.set("ssid", hex.EncodeToString([]byte(n.SSID)))
	s.set("scan_ssid", "1")
	if n.Password == "" {
		s.set("key_mgmt", "NONE")
		return s
	}
	s.set("psk", pskOf(n.SSID, n.Password))
	return s
}

// pskOf is the key WPA makes of a password and a network's name (IEEE 802.11i).
func pskOf(ssid, password string) string {
	if len(password) == 64 {
		if _, err := hex.DecodeString(password); err == nil {
			return strings.ToLower(password)
		}
	}
	key, err := pbkdf2.Key(sha1.New, password, []byte(ssid), 4096, 32)
	if err != nil { // only a wrong count or length, and both are right there
		return ""
	}
	return hex.EncodeToString(key)
}

// knownNetworks are the networks this device has been on: from userdata as techo5-net finds them, or from the
// store's copy.
func knownNetworks(p Paths) []saved {
	read := func(file string) []saved {
		b, err := os.ReadFile(file)
		if err != nil || len(b) > 1<<20 {
			return nil
		}
		return networksIn(string(b))
	}
	set := func() []saved {
		// wifi-set's file: ssid=<hex> and psk=<hex> with no block around them.
		b, _ := os.ReadFile(filepath.Join(p.Data, dataWifiSet))
		return networksIn("network={\n" + string(b) + "\n}\n")
	}
	kept, own := filepath.Join(p.Data, dataWifi), filepath.Join(p.Data, dataWifiSet)
	if n := read(kept); len(n) > 0 {
		if s := set(); len(s) > 0 && newer(own, kept) {
			return append(s, n...)
		}
		return n
	}
	fire := read(filepath.Join(p.Data, dataWifiFire))
	for i := range fire {
		fire[i] = fire[i].fromFireOS()
	}
	for _, n := range [][]saved{set(), fire, read(filepath.Join(p.Store, wifiCopy))} {
		if len(n) > 0 {
			return n
		}
	}
	return nil
}

func newer(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err != nil || x.ModTime().After(y.ModTime())
}

// keepNetwork writes a network that worked down for TECHO5 and for the next rescue, before the others. Either
// place may be missing.
func (g *Guard) keepNetwork(n saved) error {
	all := []saved{n}
	for _, o := range knownNetworks(g.p) {
		if o.ssid() != n.ssid() {
			all = append(all, o)
		}
	}
	for i := range all {
		c := saved{keys: append([]string(nil), all[i].keys...), values: map[string]string{}}
		for k, v := range all[i].values {
			c.values[k] = v
		}
		if len(all) > 1 {
			c.set("priority", strconv.Itoa(len(all)-i))
		}
		all[i] = c
	}
	// The socket techo5-net and the daemon talk to the supplicant through.
	conf := []byte(configFor("/run/wpa", all))
	var errs []error
	if exists(filepath.Join(g.p.Data, filepath.Dir(dataWifi))) {
		// Newer than wifi-set's file whatever this clock says, or techo5-net would build it again from that.
		at := time.Now()
		if st, err := os.Stat(filepath.Join(g.p.Data, dataWifiSet)); err == nil && !at.After(st.ModTime()) {
			at = st.ModTime().Add(2 * time.Second)
		}
		errs = append(errs, g.PutWifi(conf, at))
	}
	if exists(filepath.Join(g.p.Store, storeMarker)) {
		errs = append(errs, g.Put(wifiCopy, conf, 0o600))
	}
	if len(errs) == 0 {
		return errors.New("rescue: there is neither userdata nor a store to keep the network in")
	}
	return errors.Join(errs...)
}

// copyNetworks keeps the store's copy of the networks up to date, for a rescue without userdata.
func (g *Guard) copyNetworks() error {
	known := knownNetworks(g.p)
	if len(known) == 0 || !exists(filepath.Join(g.p.Store, storeMarker)) {
		return nil
	}
	conf := configFor("/run/wpa", known)
	if have, err := os.ReadFile(filepath.Join(g.p.Store, wifiCopy)); err == nil && string(have) == conf {
		return nil
	}
	return g.Put(wifiCopy, []byte(conf), 0o600)
}

// Found is a network in reach.
type Found struct {
	SSID   string
	Signal int // dBm
	Open   bool
}

// scanned reads wpa_cli's scan_results: the strongest of each name, in that order.
func scanned(out string) []Found {
	best := map[string]int{}
	var list []Found
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) < 5 {
			continue
		}
		signal, err := strconv.Atoi(f[2])
		name := unescape(f[4])
		if err != nil || strings.Trim(name, "\x00") == "" {
			continue // the heading, or a network that keeps its name to itself
		}
		n := Found{name, signal, !strings.Contains(f[3], "WPA") && !strings.Contains(f[3], "WEP") && !strings.Contains(f[3], "RSN")}
		if i, had := best[name]; had {
			if signal > list[i].Signal {
				list[i] = n
			}
			continue
		}
		best[name] = len(list)
		list = append(list, n)
	}
	for i := 1; i < len(list); i++ { // a handful of entries
		for j := i; j > 0 && list[j].Signal > list[j-1].Signal; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	return list[:min(len(list), 40)]
}

// unescape undoes the supplicant's way of printing a name: \xNN, \", \\, \e, \n, \r and \t.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'e':
			b.WriteByte(0x1b)
		case 'x':
			if i+2 < len(s) {
				if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			b.WriteString(`\x`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// statusOf reads wpa_cli's status: key=value lines.
func statusOf(out string) map[string]string {
	m := map[string]string{}
	for line := range strings.Lines(out) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			m[k] = v
		}
	}
	return m
}

// apConfig is the supplicant's configuration for the device's own network: WPA2 with the device's password as
// a key, on channel 6, as TECHO5's sign-in hotspot is set up on this driver (feature/portal, supplicantConfig).
func apConfig(ctrl, ssid, password string) string {
	return fmt.Sprintf("ctrl_interface=%s\nap_scan=2\nap_isolate=1\nnetwork={\n\tssid=%s\n\tmode=2\n\tfrequency=2437\n"+
		"\tkey_mgmt=WPA-PSK\n\tproto=RSN\n\tpairwise=CCMP\n\tgroup=CCMP\n\tpsk=%s\n}\n",
		ctrl, hex.EncodeToString([]byte(ssid)), pskOf(ssid, password))
}

// apName is the device's own network: TECHO5-Rescue- and the last four digits of its Wi-Fi address.
func apName(mac string) string {
	digits := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(mac), ":", ""))
	if len(digits) < 4 {
		return "TECHO5-Rescue"
	}
	return "TECHO5-Rescue-" + digits[len(digits)-4:]
}
