// Package brand is what this fork calls itself where a person reads it: the product name with the
// edition under it. The technical names stay TECHO5 (paths, services, the add-on API, update checks),
// so that merges with the original and add-ons keep working; only what is drawn or written for a
// reader goes through here.
package brand

import (
	"strings"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// Edition is the line under the name wherever the name is drawn as a logo or a heading. It is written
// here and nowhere else (brand_test.go).
const Edition = "Jarvis Edition"

// Line is the edition as this build writes it: the edition is this fork's own build of TECHO5, so one
// that goes by another name (layout.Product) has none.
func Line() string {
	if layout.Product != "TECHO5" {
		return ""
	}
	return Edition
}

// Name is the product name with its edition, as one phrase.
func Name() string { return strings.TrimSpace(layout.Product + " " + Line()) }
