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

// The pages part's anims: a pack gives a place for an animation one of the animations the device has; a place or
// an animation it has not is an error when the pack is loaded, and says which, and what there is.
func TestVisuPagesPartAnims(t *testing.T) {
	for _, tc := range []struct {
		name, json string
		want       string // "" is ok, else what the error says
	}{
		{"none", `{"pages":{"layout":"command"}}`, ""},
		{"empty", `{"pages":{"anims":{}}}`, ""},
		{"one", `{"pages":{"layout":"command","anims":{"weather.now":"sky"}}}`, ""},
		{"all", `{"pages":{"anims":{"weather.day.5":"sky","radar.home":"pulse","calendar.next":"glow"}}}`, ""},
		{"with blocks", `{"pages":{"blocks":{"radar":["time"]},"anims":{"radar.home":"pulse"}}}`, ""},
		{"unknown place", `{"pages":{"anims":{"weather.tomorrow":"sky"}}}`, `"weather.tomorrow" is not a place for an animation (the places are "weather.now", "weather.day.1"`},
		{"unknown animation", `{"pages":{"anims":{"weather.now":"snowglobe"}}}`, `weather.now: there is no animation "snowglobe" (the animations are "glow", "pulse", "sky")`},
		{"not a map", `{"pages":{"anims":["sky"]}}`, `pages:`},
		{"not a name", `{"pages":{"anims":{"weather.now":3}}}`, `pages:`},
		{"a field of its own", `{"pages":{"anims":{"weather.now":"sky"},"speed":2}}`, `pages:`},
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

// The Jarvis pack gives the places their animations, and the others give none: the code asks the pack, not the
// skin's name.
func TestVisuTheBuiltInPacksAnims(t *testing.T) {
	was := skinPreview
	t.Cleanup(func() { skinPreview = was })
	skinPreview = skinJarvis
	got := skinAnims()
	for _, slot := range visuAnimSlots {
		if got[slot] == "" {
			t.Errorf("jarvis gives %s no animation", slot)
		}
	}
	if got["weather.now"] != "sky" || got["radar.home"] != "pulse" || got["calendar.next"] != "glow" {
		t.Errorf("jarvis's animations are %v", got)
	}
	for _, id := range builtinSkinOrder {
		if id == skinJarvis {
			continue
		}
		skinPreview = id
		if a := skinAnims(); len(a) != 0 {
			t.Errorf("skin %s has animations %v", id, a)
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
