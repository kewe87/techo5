package locale

import (
	"slices"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

func product(t *testing.T, name string) {
	t.Helper()
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	layout.Product = name
}

func languages() []string {
	out := []string{"en"}
	for lang := range uiTranslations {
		out = append(out, lang)
	}
	slices.Sort(out)
	return out
}

// Without a name of its own a build says the catalogs' words as they are.
func TestAPlainBuildSaysTheCatalogsWords(t *testing.T) {
	product(t, "TECHO5")
	for _, lang := range languages() {
		for key := range uiEnglish {
			want := translated(lang, key, uiTranslations, uiEnglish[key])
			if got := Text(lang, key); got != want {
				t.Errorf("%s %s = %q, want %q", lang, key, got, want)
			}
		}
	}
}

func TestAProductsNameInEveryLanguage(t *testing.T) {
	product(t, "Reverbox")
	for _, lang := range languages() {
		for key := range productKeys {
			got := Text(lang, key)
			// Not every translation names the product where English does.
			named := strings.Contains(translated(lang, key, uiTranslations, uiEnglish[key]), "TECHO5")
			if strings.Contains(got, "TECHO5") || strings.Contains(got, "Reverbox") != named {
				t.Errorf("%s %s = %q", lang, key, got)
			}
		}
	}
	for lang, want := range map[string]string{"en": "Reverbox setup", "de": "Reverbox-Einrichtung"} {
		if got := Text(lang, "web_page_title"); got != want {
			t.Errorf("%s title = %q, want %q", lang, got, want)
		}
	}
	if got := Text("tr", "web_addons_fire_os_why"); !strings.Contains(got, "Reverbox'un") {
		t.Errorf("Turkish ending: %q", got)
	}
}

// What names TECHO5 in the catalogs is either this product (productKeys) or something of TECHO5's that
// keeps its name in any build. A new message that names it has to be put in one of the two.
func TestEveryMessageNamingTECHO5IsDecided(t *testing.T) {
	kept := []string{
		"cast_pair_steps", "cast_scan_it_in_the_app", // TECHO5 Cast
		"web_deck_computers_intro", "web_settingsfile_part_deck", // TECHO5 Deck
		"web_addons_panel_empty", "web_privacy_panel_not_here", // TECHO5 Panel
		"web_addons_intro", "web_addons_own_warning", "web_addons_withdrawn_s", // TECHO5's add-on catalog
		"web_addons_needs_s",    // a TECHO5 version
		"web_brain_reader_note", // tools/page-reader of TECHO5's
	}
	for key := range uiEnglish {
		for _, lang := range languages() {
			s := translated(lang, key, uiTranslations, uiEnglish[key])
			if strings.Contains(s, "TECHO5") && !productKeys[key] && !slices.Contains(kept, key) {
				t.Errorf("%s (%s) names TECHO5 and is in neither list: %q", key, lang, s)
				break
			}
		}
	}
}

func TestTurkishGenitive(t *testing.T) {
	for name, want := range map[string]string{
		"TECHO5": "TECHO5'in", "Reverbox": "Reverbox'un", "Kutu": "Kutu'nun", "Ev": "Ev'in", "Box 6": "Box 6'nın",
	} {
		if got := turkishGenitive(name); got != want {
			t.Errorf("turkishGenitive(%q) = %q, want %q", name, got, want)
		}
	}
}
