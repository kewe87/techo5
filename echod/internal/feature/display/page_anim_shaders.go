//go:build !dot && !spot

package display

import (
	"embed"
	"strings"
)

// The animations the device has, one shader of the class `addon` each (hardware/gpu fx_addon.go), held to
// the same rules and the same check as an add-on's: no exception for being built in. The files are in
// pageanim/, one to an animation; the names are those a pack's pages part may use (skinpack.Anims).

//go:embed pageanim/*.glsl
var pageAnimFiles embed.FS

// pageAnimSource is the source of the animation name, its line ends as a checkout on Linux has them (a
// checkout on Windows has others, and the guard's key hangs on the text); "" for a name there is no shader for.
func pageAnimSource(name string) string {
	b, err := pageAnimFiles.ReadFile("pageanim/" + name + ".glsl")
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}
