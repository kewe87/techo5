//go:build !panel

package setup

import (
	"html"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
)

// The device's screen asks for the same as the card, line for line, and shows no markup, in every language.
func TestTheScreenAsksTheSameAsTheCard(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	l := addons.Listing{
		Addon: catalog.Addon{ID: "a", Name: "One & more", Author: "Some One"},
		Version: catalog.Version{Version: "1.0.0", MemoryMB: 10, DiskMB: 5,
			Ports:        []catalog.Port{{Port: 80, Proto: "tcp", Why: "its <page>"}},
			Capabilities: []string{"mic.listen", "ha.read"}},
		Files:  []catalog.File{{Name: "model.bin", Size: 3 << 20}},
		AsRoot: true,
	}
	for _, lang := range []string{"en", "ca", "ca-valencia", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		addonsAsk(w, l.Version, l.Files, l.AsRoot)
		card := html.UnescapeString(strings.ReplaceAll(w.Body.String(), "&lt;", "&amp;lt;"))
		c := ConsentFor(l)
		for _, a := range c.Asks {
			if want := strings.ReplaceAll(a.Text, "<", "&lt;"); !strings.Contains(untagged(card), untagged(want)) {
				t.Errorf("%s: the card does not say %q:\n%s", lang, a.Text, card)
			}
		}
		if strings.Count(card, "<li>") != len(c.Asks) {
			t.Errorf("%s: %d lines on the screen, the card: %s", lang, len(c.Asks), card)
		}
		for _, s := range []string{c.Warning, c.Box} {
			if s == "" || strings.Contains(s, "strong") || strings.Contains(s, "%") {
				t.Errorf("%s: %q", lang, s)
			}
		}
		if !strings.Contains(c.Box, "One & more") || !strings.Contains(c.Box, "Some One") {
			t.Errorf("%s: the box does not name the add-on and its author: %q", lang, c.Box)
		}
	}
}
