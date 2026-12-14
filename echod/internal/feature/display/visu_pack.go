//go:build !dot

package display

import (
	"bytes"
	"encoding/json"
	"fmt"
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

// skinPages is the pages part.
type skinPages struct {
	Layout string `json:"layout"`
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
	var p skinPages
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, "", fmt.Errorf("pages: %w", err)
	}
	switch p.Layout {
	case "", layoutClassic:
		layout = layoutClassic
	case layoutCommand:
		layout = layoutCommand
	default:
		return nil, "", fmt.Errorf("pages: layout %q is not one of %q, %q", p.Layout, layoutClassic, layoutCommand)
	}
	delete(top, "pages")
	rest, err = json.Marshal(top)
	if err != nil {
		return nil, "", err
	}
	return rest, layout, nil
}
