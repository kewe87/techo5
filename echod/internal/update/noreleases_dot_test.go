//go:build dot

package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A test build can be on a device before the first release is published, or before the repository it
// publishes in exists: every file there answers 404. A check asks once, says the file is not there, and
// leaves the rest to the next scheduled one.
func TestNoReleaseYetIsAskedForOnce(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	restoreClock, restoreURL, restoreSource := clockSet, channelURL, source
	t.Cleanup(func() { clockSet, channelURL, source = restoreClock, restoreURL, restoreSource })
	clockSet = func() bool { return true }
	source = func() string { return "" }
	channelURL = func(Channel) string { return srv.URL + "/releases/latest/download/manifest.json" }

	for _, c := range Channels() {
		if got := c.URL(); !strings.HasPrefix(got, "https://github.com/kewe87/reverbox/releases/") {
			t.Errorf("%s channel URL is %q, want reverbox releases", c.Label(), got)
		}
		asked.Store(0)
		m, err := Fetch(context.Background(), c)
		if !errors.Is(err, ErrNotFound) || errors.Is(err, ErrSource) {
			t.Errorf("%s: got error %v, want a plain not found", c.Label(), err)
		}
		if m.Version != "" {
			t.Errorf("%s: a release %q out of a 404", c.Label(), m.Version)
		}
		if n := asked.Load(); n != 1 {
			t.Errorf("%s: asked %d times, want once", c.Label(), n)
		}
	}
}
