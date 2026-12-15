//go:build !dot

package display

import (
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
)

// The pages part of the skin in force (skinpack.Pages): how the pages (the forecast, the rain map, the
// calendar) and the ring are laid out. A built-in skin and an add-on's are read the same way.

const (
	layoutClassic = skinpack.LayoutClassic
	layoutCommand = skinpack.LayoutCommand
)

// pageAnim is an animation over a place of a page: one of the device's by name, or an add-on's own program.
type pageAnim struct {
	// Name is the device's animation, or what the add-on calls its program.
	Name string
	// Addon and Source are the add-on and its program's source; both are empty for the device's own.
	Addon, Source string
	// Params are the numbers the pack gives the add-on's program.
	Params [skinpack.MaxAnimParams]float64
}

// program is what the animator keeps a program by: the same at every place, whatever its numbers.
func (a pageAnim) program() animProgram { return animProgram{a.Name, a.Addon, a.Source} }

// animProgram is a program the animator has checked and drawn.
type animProgram struct{ Name, Addon, Source string }

// own is whether the program is an add-on's.
func (p animProgram) own() bool { return p.Addon != "" }

// packAnims is the animation the pack gives each place, with the programs an add-on has put for it (sources, by
// name), or nil where it gives none. A program that is not there leaves its place still.
func packAnims(p *skinpack.Pack, addon string, sources map[string]string) map[string]pageAnim {
	if p == nil || len(p.Pages.Anims) == 0 {
		return nil
	}
	out := make(map[string]pageAnim, len(p.Pages.Anims))
	for slot, a := range p.Pages.Anims {
		if a.Shader == "" {
			out[slot] = pageAnim{Name: a.Name}
			continue
		}
		if addon == "" || sources[a.Shader] == "" {
			continue
		}
		own := pageAnim{Name: a.Shader, Addon: addon, Source: sources[a.Shader]}
		copy(own.Params[:], a.Params)
		out[slot] = own
	}
	return out
}

// skinPageBlocks is the blocks the skin in force gives the page, or nil where it leaves the page its own.
func skinPageBlocks(page string) []string {
	if p := skinPack(); p != nil {
		return p.Pages.Blocks[page]
	}
	return nil
}

// skinAnims is the animation the skin in force gives each place, or nil where it gives none.
func skinAnims() map[string]pageAnim { return skinAnimsOf(skin()) }
