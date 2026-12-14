//go:build !dot

package display

import (
	"slices"
	"strings"
	"testing"
)

// The pages part's blocks: a pack may name, for a page, the blocks it keeps and their order; a name the device
// has no block by is an error when the pack is loaded, and says which name, on which page, and what there is.
func TestVisuPagesPartBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, json string
		want       string // "" is ok, else what the error says
	}{
		{"none", `{"pages":{"layout":"command"}}`, ""},
		{"choice and order", `{"pages":{"layout":"command","blocks":{"weather":["rain","now"],"calendar":["next"]}}}`, ""},
		{"classic with blocks", `{"pages":{"blocks":{"radar":["legend"]}}}`, ""},
		{"unknown block", `{"pages":{"blocks":{"weather":["now","sunshine"]}}}`, `weather: there is no block "sunshine" (the blocks are "now", "temp", "condition"`},
		{"unknown page", `{"pages":{"blocks":{"tides":["now"]}}}`, `"tides" is not a page with blocks ("calendar", "radar", "weather")`},
		{"twice", `{"pages":{"blocks":{"radar":["time","time"]}}}`, `block "time" is listed twice`},
		{"empty list", `{"pages":{"blocks":{"radar":[]}}}`, `radar: the list has no block`},
		{"not a list", `{"pages":{"blocks":{"radar":"time"}}}`, `pages:`},
	} {
		_, _, err := splitSkinPages([]byte(`{"skin":1,` + strings.TrimPrefix(tc.json, "{")))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: error %v, want one saying %q", tc.name, err, tc.want)
		}
	}
}

// Every name a page has is a name the pack may use, and the pages' lists are not empty.
func TestVisuPageBlocksAreListed(t *testing.T) {
	if got := sortedKeys(visuPageBlocks); !slices.Equal(got, []string{"calendar", "radar", "weather"}) {
		t.Errorf("the pages with blocks are %v", got)
	}
	for page, names := range visuPageBlocks {
		if len(names) == 0 {
			t.Errorf("page %s has no blocks listed", page)
		}
	}
}
