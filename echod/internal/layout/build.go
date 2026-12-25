package layout

import (
	"cmp"
	"fmt"
)

// Set with -ldflags at build time.
//
// Version has to stay something Home Assistant can rank, stamped or not: it is what a device reports
// as running, and Home Assistant offers an update whenever that differs from what a release says it
// carries, without asking which is newer. A bare "dev" differs from every release forever, so an
// unstamped daemon would show an update card no install could clear. "v0.0.0-dev" ranks below every
// release instead, which is what an unstamped build is — see update.ValidVersion for the rule.
var (
	Version   = "v0.0.0-dev"
	GitCommit = "unknown"
	BuildDate = "unknown"

	// TECHO5Base is the TECHO5 release a build with a version numbering of its own is made from, and ""
	// for TECHO5's own builds. Only what asks for a TECHO5 release goes by it (TECHO5): the device still
	// reports, and is updated by, Version.
	TECHO5Base = ""

	// Product is the name a build goes by where a person reads or hears it: the manufacturer Home
	// Assistant shows, the sign-in hotspot, the setup page. What machines go by (paths, services,
	// headers, the add-on API, TECHO5's add-on catalog and versions) keeps its name.
	Product = "TECHO5"
)

// TECHO5 is the TECHO5 release this build has the features of.
func TECHO5() string { return cmp.Or(TECHO5Base, Version) }

// VersionString is what a --version flag prints.
func VersionString() string {
	return fmt.Sprintf("%s (%s, %s)", Version, GitCommit, BuildDate)
}
