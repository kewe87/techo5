package setup

import (
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// A build under another name has no edition: not in the tab's title, not under the device's name.
func TestAnotherProductHasNoEdition(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	layout.Product = "Reverbox"
	for _, got := range []string{pageTitle(), setupSub()} {
		if !strings.Contains(got, "Reverbox") || strings.Contains(got, "Edition") || strings.HasSuffix(got, "· ") {
			t.Errorf("%q", got)
		}
	}
}
