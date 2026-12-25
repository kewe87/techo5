//go:build dot

package firmware

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// With no release published yet every check ends in a 404. Home Assistant's card then has the running
// version as the latest, so it says up to date and offers nothing; no failure is recorded, an install
// command does nothing, and the next look is the daily one.
func TestNoReleaseYetLeavesAQuietCard(t *testing.T) {
	u := Get()
	t.Cleanup(config.UseWithRestore(filepath.Join(t.TempDir(), "state.json")))
	savedFetch, savedInstall := fetchManifest, installUpdate
	t.Cleanup(func() {
		fetchManifest, installUpdate = savedFetch, savedInstall
		u.SourceChanged()
	})
	u.SourceChanged()

	fetched := 0
	fetchManifest = func(context.Context, update.Channel) (update.Manifest, error) {
		fetched++
		return update.Manifest{}, fmt.Errorf("update: fetching the manifest: %w", update.ErrNotFound)
	}
	installUpdate = func(context.Context, update.Manifest, func(float32), func(string)) error {
		t.Error("installed something with no release published")
		return nil
	}

	if err := u.CheckNow(context.Background()); !errors.Is(err, update.ErrNotFound) {
		t.Errorf("the check says %v, want not found", err)
	}
	u.Install(context.Background())

	state := u.state(u.kept())
	if state.LatestVersion != layout.Version || state.CurrentVersion != layout.Version || state.InProgress {
		t.Errorf("the card shows %q as latest beside %q (in progress %v), want up to date",
			state.LatestVersion, state.CurrentVersion, state.InProgress)
	}
	if u.Offered() != "" || u.Failed() != "" || u.SourceErr() != "" {
		t.Errorf("offers %q, failed %q, source %q, want none of them", u.Offered(), u.Failed(), u.SourceErr())
	}
	// Once for the check and once for the install's own re-read: nothing tries again by itself.
	if fetched != 2 {
		t.Errorf("the channel was fetched %d times, want 2", fetched)
	}
	if got := checkWait(config.Get().Update); got != checkEvery {
		t.Errorf("the next look is in %v, want %v", got, checkEvery)
	}
}
