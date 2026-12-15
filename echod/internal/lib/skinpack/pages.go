package skinpack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

// The layouts a pack's pages part may name. LayoutClassic is every page as it has always been;
// LayoutCommand puts what matters now in a column at the left and the rest on a board beside it, with a
// field at the bottom left for the turn look's small picture. A device whose screen has no room for a
// layout draws LayoutClassic.
const (
	LayoutClassic = "classic"
	LayoutCommand = "command"
)

// PageBlocks are the blocks each page's column has in LayoutCommand, which a pack may name in the order
// and the choice it wants. The device fills them: a pack never sees what is in them.
var PageBlocks = map[string][]string{
	// The forecast's column.
	"weather": {"now", "temp", "condition", "range", "rain", "warnings"},
	// The rain map's: "state" is what the column says while there is no picture (being loaded, or why not).
	"radar": {"time", "legend", "warnings", "state"},
	// The calendar's.
	"calendar": {"day", "count", "next", "upcoming"},
}

// AnimSlots are the places on the pages a pack may have an animation run over, and Anims the animations
// every device that draws them has.
var (
	AnimSlots = []string{
		"weather.now", "weather.day.1", "weather.day.2", "weather.day.3", "weather.day.4", "weather.day.5",
		"radar.home", "calendar.next",
	}
	Anims = []string{"glow", "pulse", "sky"}
)

const (
	// MaxAnims is how many different animations a pack may use, the device's and its own together.
	MaxAnims = 4
	// MaxAnimParams is how many numbers a pack's own animation may be given, MaxAnimParam the most each
	// may be, either way.
	MaxAnimParams = 3
	MaxAnimParam  = 1000

	maxShaderName = 32
)

// Pages is how the pack lays out the device's own pages (the forecast, the rain map, the calendar). The
// zero value is LayoutClassic with nothing moving.
type Pages struct {
	// Layout is LayoutClassic or LayoutCommand; Parse never leaves it empty.
	Layout string
	// Blocks is, for a page, the blocks its column has and their order (PageBlocks). A page not here keeps
	// its own.
	Blocks map[string][]string
	// Anims is, for a place (AnimSlots), the animation that runs there. A place not here stays still.
	Anims map[string]Anim
}

// Anim is an animation over a place of a page: one of the device's by Name, or the pack's own drawing
// program by Shader, with the Params it is given.
type Anim struct {
	Name   string
	Shader string
	Params []float64
}

// Shaders is the names of the drawing programs the pack's pages use, each once, sorted.
func (p Pages) Shaders() []string {
	var out []string
	for _, a := range p.Anims {
		if a.Shader != "" && !slices.Contains(out, a.Shader) {
			out = append(out, a.Shader)
		}
	}
	sort.Strings(out)
	return out
}

// UnmarshalJSON reads an animation: a name ("sky"), or {"shader": "glimmer", "params": [0.4]}.
func (a *Anim) UnmarshalJSON(b []byte) error {
	*a = Anim{}
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &a.Name)
	}
	if len(b) == 0 || b[0] != '{' {
		return errors.New(`an animation is a name, or {"shader": ..., "params": [...]}`)
	}
	var raw struct {
		Shader string    `json:"shader"`
		Params []float64 `json:"params"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("something follows the animation")
	}
	a.Shader, a.Params = raw.Shader, raw.Params
	return nil
}

type rawPages struct {
	Layout string              `json:"layout"`
	Blocks map[string][]string `json:"blocks"`
	Anims  map[string]Anim     `json:"anims"`
}

// validatePages checks the pages part: a layout, a page, a block, a place or an animation there is not, a
// block named twice and a page left without any are errors, each with what there is.
func validatePages(raw *rawPages) (Pages, []error) {
	p := Pages{Layout: LayoutClassic}
	if raw == nil {
		return p, nil
	}
	var errs []error
	switch raw.Layout {
	case "", LayoutClassic:
	case LayoutCommand:
		p.Layout = LayoutCommand
	default:
		errs = append(errs, fmt.Errorf("pages.layout %q is not one of %q, %q", raw.Layout, LayoutClassic, LayoutCommand))
	}
	for _, page := range sortedKeys(raw.Blocks) {
		known, ok := PageBlocks[page]
		if !ok {
			errs = append(errs, fmt.Errorf("pages.blocks: %q is not a page with blocks (%s)", page, quoted(sortedKeys(PageBlocks))))
			continue
		}
		names := raw.Blocks[page]
		if len(names) == 0 {
			errs = append(errs, fmt.Errorf("pages.blocks.%s: the list has no block", page))
		}
		for i, name := range names {
			if !slices.Contains(known, name) {
				errs = append(errs, fmt.Errorf("pages.blocks.%s: there is no block %q (the blocks are %s)", page, name, quoted(known)))
			} else if slices.Contains(names[:i], name) {
				errs = append(errs, fmt.Errorf("pages.blocks.%s: block %q is listed twice", page, name))
			}
		}
	}
	p.Blocks = raw.Blocks

	used := map[string]bool{}
	for _, slot := range sortedKeys(raw.Anims) {
		a := raw.Anims[slot]
		if !slices.Contains(AnimSlots, slot) {
			errs = append(errs, fmt.Errorf("pages.anims: %q is not a place for an animation (the places are %s)", slot, quoted(AnimSlots)))
			continue
		}
		if a.Shader == "" {
			if !slices.Contains(Anims, a.Name) {
				errs = append(errs, fmt.Errorf("pages.anims.%s: there is no animation %q (the animations are %s)", slot, a.Name, quoted(Anims)))
			}
			used[a.Name] = true
			continue
		}
		used["shader "+a.Shader] = true
		if len(a.Shader) > maxShaderName {
			errs = append(errs, fmt.Errorf("pages.anims.%s: a shader's name has at most %d characters", slot, maxShaderName))
		}
		if len(a.Params) > MaxAnimParams {
			errs = append(errs, fmt.Errorf("pages.anims.%s: at most %d params, got %d", slot, MaxAnimParams, len(a.Params)))
		}
		for _, v := range a.Params {
			if !inRange(v, -MaxAnimParam, MaxAnimParam) {
				errs = append(errs, fmt.Errorf("pages.anims.%s: a param is from -%d to %d, got %v", slot, MaxAnimParam, MaxAnimParam, v))
			}
		}
	}
	if len(used) > MaxAnims {
		errs = append(errs, fmt.Errorf("pages.anims: at most %d different animations, got %d", MaxAnims, len(used)))
	}
	p.Anims = raw.Anims
	return p, errs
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
