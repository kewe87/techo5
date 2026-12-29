package setup

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// The help while Home Assistant is away goes by what the page sends, and a page open since before an
// update, which sends no choice, leaves it as it is.
func TestSavingTheHelpWhileHomeAssistantIsAway(t *testing.T) {
	in(t)
	for _, tc := range []struct {
		send string
		off  bool
	}{
		{"off", true},
		{"", true},
		{"on", false},
		{"", false},
	} {
		v := url.Values{"followup": {"0"}, "followups": {"0"}}
		if tc.send != "" {
			v.Set("awayhelp", tc.send)
		}
		r := httptest.NewRequest("POST", "/setup/save", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if p := saveListening(r); p != "" {
			t.Fatalf("sent %q: %s", tc.send, p)
		}
		if got := config.Get().Wake.NoAwayHelp; got != tc.off {
			t.Errorf("sent %q: off %v, want %v", tc.send, got, tc.off)
		}
	}
}
