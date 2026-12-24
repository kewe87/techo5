//go:build linux

package rescue

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// TestName is the page in both languages, signed in and not, and the name of the device's own network: without
// a name in the image, with one, and with one that cannot be used, which is as without.
func TestName(t *testing.T) {
	const plain, plainAP = "Rescue Mode", "Rescue-Mode-BEEF"
	for _, c := range []struct {
		name, file     string
		title, ssid    string
		there, refused bool
	}{
		{"none", "", plain, plainAP, false, false},
		{"a name", "Lifeline\n", "Lifeline", "Lifeline-BEEF", true, false},
		{"spaces and a Windows line end", " Echo 2 - Hall \r\n", "Echo 2 - Hall", "Echo-2---Hall-BEEF", true, false},
		{"the longest", "Sixteen-letters1", "Sixteen-letters1", "Sixteen-letters1-BEEF", true, false},
		{"letters of two bytes", "Küche", "Küche", "Küche-BEEF", true, false},
		{"too long", "Seventeen-letters", plain, plainAP, true, true},
		{"two lines", "One\nTwo\n", plain, plainAP, true, true},
		{"markup", "<b>x</b>", plain, plainAP, true, true},
		{"a tab", "One\tTwo", plain, plainAP, true, true},
		{"not text", "a\xffb", plain, plainAP, true, true},
		{"only hyphens", "- -", plain, plainAP, true, true},
		{"empty", "\n", plain, plainAP, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := device(t)
			if c.there {
				put(t, g.p.Name, []byte(c.file))
			}
			v := visitor(t, g)
			look := func() {
				t.Helper()
				for _, lang := range []string{"en", "de"} {
					_, b := v.do(http.MethodGet, "/", "", nil, func(r *http.Request) { r.Header.Set("Accept-Language", lang) })
					if !strings.Contains(b, `<html lang="`+lang+`">`) || !strings.Contains(b, "<title>"+c.title+"</title>") || !strings.Contains(b, "<h1>"+c.title+"</h1>") {
						t.Errorf("%s: the page is not called %q", lang, c.title)
					}
				}
			}
			look()
			v.signIn()
			look()
			if got := apName(v.s.Conn.Name, "02:00:00:00:be:ef\n"); got != c.ssid {
				t.Errorf("the network is called %q, want %q", got, c.ssid)
			}
			if said := strings.Contains(v.out.String(), "name for this system is not used"); said != c.refused {
				t.Errorf("logged as not used: %v, want %v", said, c.refused)
			}
			if text := strings.TrimSpace(c.file); c.refused && len(text) > 3 && strings.Contains(v.out.String(), text) {
				t.Error("the log has the text of a name that is not used")
			}
		})
	}
}

// A network's name has 32 bytes and no more, and is cut between letters.
func TestOwnNetworkNameFits(t *testing.T) {
	for name, want := range map[string]string{
		strings.Repeat("ü", 16): strings.Repeat("ü", 13) + "-BEEF",
		strings.Repeat("字", 16): strings.Repeat("字", 9) + "-BEEF",
	} {
		if n, err := nameIn(name); err != nil || n != name {
			t.Errorf("nameIn(%q) = %q, %v", name, n, err)
		}
		if got := apName(name, "02:00:00:00:be:ef"); got != want || len(got) > maxSSID {
			t.Errorf("apName(%q) = %q, %d bytes", name, got, len(got))
		}
	}
	if got := apName(defaultName, ""); got != "Rescue-Mode" {
		t.Errorf("with no address: %q", got)
	}
}

// The network the device puts up has the name from the file.
func TestOwnNetworkHasTheName(t *testing.T) {
	c, a, _ := wifiDevice(t)
	put(t, c.Guard.p.Name, []byte("Lifeline\n"))
	c.Name = ReadName(c.Guard.p)
	start(t, c)
	waitFor(t, "the device's own network", netIs(c, NetAP))
	if n := networksIn(a.apConf); len(n) != 1 || n[0].ssid() != "Lifeline-BEEF" || c.Status().SSID != "Lifeline-BEEF" {
		t.Errorf("the network is set up as %q", a.apConf)
	}
}

func TestNamePath(t *testing.T) {
	if got := DefaultPaths("/x").Name; got != filepath.FromSlash("/x/etc/techo5/rescue-name") {
		t.Errorf("the name is read from %s", got)
	}
}
