package setup

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// Wake word during replies from the page: on to begin with, saved both ways, and left alone by a page
// that does not send it.
func TestWakeWordDuringRepliesFromThePage(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))

	save := func(choice string) {
		t.Helper()
		v := url.Values{"followup": {"0"}, "followups": {"0"}}
		if choice != "" {
			v.Set("wakeinreplies", choice)
		}
		r := httptest.NewRequest(http.MethodPost, "/setup/save", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if problem := saveListening(r); problem != "" {
			t.Fatal(problem)
		}
	}
	for _, c := range []struct {
		choice string
		deaf   bool
	}{{"", false}, {"off", true}, {"", true}, {"on", false}} {
		save(c.choice)
		if got := config.Get().Wake.DeafInReplies; got != c.deaf {
			t.Fatalf("after %q the wake word is kept out: %v, want %v", c.choice, got, c.deaf)
		}
		w := httptest.NewRecorder()
		listeningSection(w, "")
		want := `value="on" selected`
		if c.deaf {
			want = `value="off" selected`
		}
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("after %q the page does not show %s", c.choice, want)
		}
	}
}
