package locale

import (
	"strings"
	"unicode"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

// writtenName is how the catalogs write the product's name. In productKeys it stands for the name of
// the build (layout.Product).
const writtenName = "TECHO5"

// productKeys are the messages in which TECHO5 means the software on this device. In every other one
// that names it, it is something of TECHO5's own that goes by that name in any build: its add-on
// catalog, a version an add-on asks for, TECHO5 Cast, TECHO5 Deck, TECHO5 Panel, a folder of its tools.
var productKeys = map[string]bool{
	"addonsrc_built_in":                 true,
	"firstrun_updates_ready":            true,
	"firstrun_updates_tonight":          true,
	"web_addon_cap_screen_standin":      true,
	"web_addons_fire_os_why":            true,
	"web_addons_found_note":             true,
	"web_addons_warning":                true,
	"web_addons_writes_much_s":          true,
	"web_firstrun_page_ready_system_s":  true,
	"web_firstrun_page_ready_tonight_s": true,
	"web_page_title":                    true,
}

// named is s, the message key in lang, with the build's name in it.
func named(lang, key, s string) string {
	if layout.Product == writtenName || !productKeys[key] {
		return s
	}
	if lang == "tr" {
		// A Turkish ending follows the sound of the word it is on.
		s = strings.ReplaceAll(s, turkishGenitive(writtenName), turkishGenitive(layout.Product))
	}
	return strings.ReplaceAll(s, writtenName, layout.Product)
}

// turkishGenitive is name with the Turkish "of" ending: by its last vowel, or, for a name that ends in a
// figure, by the figure's name ("5" is read beş).
func turkishGenitive(name string) string {
	runes := []rune(name)
	if len(runes) == 0 {
		return name
	}
	last := runes[len(runes)-1]
	if last >= '0' && last <= '9' {
		return name + "'" + []string{"ın", "in", "nin", "ün", "ün", "in", "nın", "nin", "in", "un"}[last-'0']
	}
	ending := "in"
	for i := len(runes) - 1; i >= 0; i-- {
		switch unicode.ToLower(runes[i]) {
		case 'a', 'ı':
			ending = "ın"
		case 'e', 'i':
			ending = "in"
		case 'o', 'u':
			ending = "un"
		case 'ö', 'ü':
			ending = "ün"
		default:
			continue
		}
		if i == len(runes)-1 {
			ending = "n" + ending
		}
		break
	}
	return name + "'" + ending
}
