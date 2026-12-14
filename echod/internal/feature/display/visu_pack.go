//go:build !dot

package display

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
)

// The pages part of a built-in skin pack: how the pages (the forecast, the rain map, the calendar) and the
// ring are laid out. It is not part of the format an add-on writes (internal/lib/skinpack refuses it as an
// unknown field, and pkg/addonapi says why): the format is not open yet, so the built-in packs' own
// loader takes it out of the JSON before the rest goes through skinpack.Parse.

// The layouts a pack's pages part names. "classic" is every page as it has been; "command" puts the small
// ring at the bottom left, where it stays after a talk (visu_layout.go).
const (
	layoutClassic = "classic"
	layoutCommand = "command"
)

// visuPageBlocks are the blocks each page of the layout "command" has, which a pack's pages part may name
// in the order and the choice it wants (visu_blocks.go): {"pages": {"blocks": {"weather": ["now", "rain"]}}}.
// A name not here is an error when the pack is loaded, so a typo is found by the first test run and not by
// a blank column. The pages put their blocks together in their own files and use these names; a page that
// needs one more adds it to its line here, and to nothing else.
var visuPageBlocks = map[string][]string{
	// The forecast's column.
	"weather": {"now", "temp", "condition", "range", "rain", "warnings"},

	// The rain map's: "state" is what the column says while there is no picture (being loaded, or why not).
	"radar": {"time", "legend", "warnings", "state"},

	// The calendar's.
	"calendar": {"day", "count", "next", "upcoming"},
}

// visuAnimSlots are the places for animations the pages name (pg.Slot, visu_blocks.go), which a pack's
// pages part may give an animation: {"pages": {"anims": {"weather.now": "sky"}}}. visuAnimNames are the
// animations the device has (visu_anim.go, one shader each). A name that is not here is an error when the
// pack is loaded. The places are what the pages call; a page that names one more adds it here.
var (
	visuAnimSlots = []string{
		"weather.now", "weather.day.1", "weather.day.2", "weather.day.3", "weather.day.4", "weather.day.5",
		"radar.home", "calendar.next",
	}
	visuAnimNames = []string{"glow", "pulse", "sky"}
)

// skinPages is the pages part.
type skinPages struct {
	Layout string `json:"layout"`
	// Blocks is, for a page, the blocks its column has and the order they come in: the names of
	// visuPageBlocks. A page not here keeps the blocks and the order it has by itself.
	Blocks map[string][]string `json:"blocks"`
	// Anims is, for a place for an animation (visuAnimSlots), the animation that runs there (visuAnimNames).
	// A place not here stays a still picture.
	Anims map[string]string `json:"anims"`
}

// decodeSkinPages reads the pages part, checks it, and says the layout it names (layoutClassic where it
// names none). A layout the device does not know, a field it does not know, a page or a block it does not
// have, a block named twice and a page left without any block are errors, each with what is wrong.
func decodeSkinPages(raw []byte) (skinPages, string, error) {
	var p skinPages
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, "", fmt.Errorf("pages: %w", err)
	}
	layout := layoutClassic
	switch p.Layout {
	case "", layoutClassic:
	case layoutCommand:
		layout = layoutCommand
	default:
		return p, "", fmt.Errorf("pages: layout %q is not one of %q, %q", p.Layout, layoutClassic, layoutCommand)
	}
	pages := make([]string, 0, len(p.Blocks))
	for page := range p.Blocks {
		pages = append(pages, page)
	}
	sort.Strings(pages)
	for _, page := range pages {
		known, ok := visuPageBlocks[page]
		if !ok {
			return p, "", fmt.Errorf("pages: blocks: %q is not a page with blocks (%s)", page, quoted(sortedKeys(visuPageBlocks)))
		}
		names := p.Blocks[page]
		if len(names) == 0 {
			return p, "", fmt.Errorf("pages: blocks: %s: the list has no block", page)
		}
		for i, name := range names {
			if !slices.Contains(known, name) {
				return p, "", fmt.Errorf("pages: blocks: %s: there is no block %q (the blocks are %s)", page, name, quoted(known))
			}
			if slices.Contains(names[:i], name) {
				return p, "", fmt.Errorf("pages: blocks: %s: block %q is listed twice", page, name)
			}
		}
	}
	for _, slot := range sortedKeys(p.Anims) {
		if !slices.Contains(visuAnimSlots, slot) {
			return p, "", fmt.Errorf("pages: anims: %q is not a place for an animation (the places are %s)", slot, quoted(visuAnimSlots))
		}
		if name := p.Anims[slot]; !slices.Contains(visuAnimNames, name) {
			return p, "", fmt.Errorf("pages: anims: %s: there is no animation %q (the animations are %s)", slot, name, quoted(visuAnimNames))
		}
	}
	return p, layout, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func quoted(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(q, ", ")
}

// splitSkinPages takes the optional "pages" part out of a built-in pack's JSON, and says the layout it
// names (layoutClassic where the pack has none). The rest is what skinpack.Parse is given. A layout the
// device does not know, or a field it does not know in the part, is an error.
func splitSkinPages(data []byte) (rest []byte, layout string, err error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		// Not an object: skinpack.Parse says what is wrong with it.
		return data, layoutClassic, nil
	}
	raw, ok := top["pages"]
	if !ok {
		return data, layoutClassic, nil
	}
	_, layout, err = decodeSkinPages(raw)
	if err != nil {
		return nil, "", err
	}
	delete(top, "pages")
	rest, err = json.Marshal(top)
	if err != nil {
		return nil, "", err
	}
	return rest, layout, nil
}

// packPages is the pages part each built-in pack has, by pack id, read from the embedded pack the first
// time it is asked for (the loader keeps only the layout).
var packPages sync.Map // string -> skinPages

// skinPagesPart is the pages part of the skin in force, empty where the pack has none (or is no built-in one).
func skinPagesPart() skinPages {
	id := skin()
	if v, ok := packPages.Load(id); ok {
		return v.(skinPages)
	}
	var part skinPages
	if data, err := fs.ReadFile(embeddedSkinPacks, path.Join("skinpacks", id+".json")); err == nil {
		var top map[string]json.RawMessage
		if json.Unmarshal(data, &top) == nil {
			if raw, ok := top["pages"]; ok {
				if p, _, err := decodeSkinPages(raw); err == nil {
					part = p
				}
			}
		}
	}
	packPages.Store(id, part)
	return part
}

// skinPageBlocks is the blocks the skin in force names for page, in its order, or nil where the pack names
// none (the page keeps its own). It is the one way a pack reaches the pages' blocks.
func skinPageBlocks(page string) []string {
	return skinPagesPart().Blocks[page]
}

// skinAnims is the animation the skin in force gives each place (visuAnimSlots), or nil where the pack gives
// none: for every pack but a built-in one with the part, no place is animated. There is no look at the
// skin's name: the pack says.
func skinAnims() map[string]string {
	return skinPagesPart().Anims
}
