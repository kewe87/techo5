package firmware

import (
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

func TestTheUpdateCardNamesTheProduct(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	layout.Product = "Reverbox"
	got := Get().state(update.Manifest{Version: layout.Version})
	if !strings.HasPrefix(got.Title, "Reverbox (") {
		t.Errorf("Title = %q", got.Title)
	}
}
