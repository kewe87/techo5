package api

import (
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

func TestTheProjectIsNamedForTheProduct(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	layout.Product = "Reverbox"
	if got := projectName(); !strings.HasPrefix(got, "Reverbox.") {
		t.Errorf("project name %q", got)
	}
}
