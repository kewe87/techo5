package addons

import (
	"runtime"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// A build that numbers its versions its own way is checked against min_techo5 by the TECHO5 release it
// is made from (layout.TECHO5Base), and without one by its version, as before.
func TestMinTECHO5GoesByTheBase(t *testing.T) {
	version, base := layout.Version, layout.TECHO5Base
	t.Cleanup(func() { layout.Version, layout.TECHO5Base = version, base })

	runs := func(min string) bool {
		v := catalog.Version{
			Version:   "v1.0.0",
			MinTECHO5: map[string]string{family: min},
			Binaries:  map[string]update.Binary{runtime.GOARCH: {}},
			Manifest:  &update.Binary{},
		}
		ok, why := v.RunsOn(thisDevice())
		t.Logf("version %s, base %q, min %s: %v %s", layout.Version, layout.TECHO5Base, min, ok, why)
		return ok
	}

	layout.Version, layout.TECHO5Base = "v1.0.114", ""
	if !runs("1.0.100") || runs("1.0.200") {
		t.Error("without a base, the version is not what is checked")
	}
	layout.Version = "v0.1.0"
	if runs("1.0.100") {
		t.Error("without a base, v0.1.0 passed for 1.0.100")
	}
	layout.TECHO5Base = "v1.0.114"
	if !runs("1.0.100") {
		t.Error("with base v1.0.114, an add-on for 1.0.100 is refused")
	}
	if runs("1.0.200") {
		t.Error("with base v1.0.114, an add-on for 1.0.200 is taken")
	}
	if got := thisDevice().Running; got != "v1.0.114" || layout.Version != "v0.1.0" {
		t.Errorf("checked against %s, reporting %s", got, layout.Version)
	}
}
