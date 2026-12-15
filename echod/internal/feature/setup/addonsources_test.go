//go:build !panel

package setup

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
)

func testSource(name string, key byte) addons.Source {
	return addons.Source{ID: "00112233aabbccdd", Name: name, Address: "github.com/someone/addons",
		Key: base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(rune(key)), 32)))}
}

func sourceForm(what string, v url.Values) string {
	r := httptest.NewRequest("POST", "/setup/save", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return saves[what](r)
}

// stubSources stands in for the supervisor; it returns what was trusted.
func stubSources(t *testing.T, found addons.Asked, lookErr, trustErr error, have []addons.SourceState) *[]addons.Asked {
	t.Helper()
	look, trust, now := lookSource, trustSource, sourcesNow
	t.Cleanup(func() { lookSource, trustSource, sourcesNow = look, trust, now; dropSourceAsk() })
	dropSourceAsk()
	var trusted []addons.Asked
	lookSource = func(context.Context, string) (addons.Asked, error) { return found, lookErr }
	trustSource = func(_ context.Context, a addons.Asked) error { trusted = append(trusted, a); return trustErr }
	sourcesNow = func() []addons.SourceState { return have }
	return &trusted
}

func sourcesPage(list ...addons.SourceState) string {
	w := httptest.NewRecorder()
	addonsSources(w, "tok", list)
	return strings.Join(strings.Fields(w.Body.String()), " ")
}

// Looking a source up adds nothing: the page asks first, and only the answer to that question, about
// that source and that key, trusts it.
func TestASourceIsTrustedOnlyAfterTheQuestion(t *testing.T) {
	a := addons.Asked{Source: testSource("Some <One>", 'k'), Addons: 3}
	trusted := stubSources(t, a, nil, nil, nil)
	yes := url.Values{"source": {a.ID}, "key": {a.Fingerprint()}}

	if p := sourceForm("addon-source-trust", yes); p == "" {
		t.Error("a source nobody looked up was trusted")
	}
	if p := sourceForm("addon-source-look", url.Values{"address": {a.Address}}); p != "" {
		t.Fatal(p)
	}
	if len(*trusted) != 0 {
		t.Fatal("looking a source up trusted it")
	}
	body := sourcesPage()
	for _, want := range []string{"Trust Some &lt;One&gt;?", "<strong>github.com/someone/addons</strong>", spaced(a.Fingerprint()),
		"The key was not checked", "Add-ons: 3", `value="addon-source-trust"`, `value="addon-source-drop"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the question lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "addon-source-look") {
		t.Error("the form for another address is there beside the question")
	}
	if p := sourceForm("addon-source-trust", url.Values{"source": {a.ID}, "key": {"other"}}); p == "" || len(*trusted) != 0 {
		t.Error("a yes to another key was taken")
	}
	if p := sourceForm("addon-source-trust", yes); p != "" || len(*trusted) != 1 || (*trusted)[0].Key != a.Key {
		t.Errorf("the yes: %q, trusted %v", p, *trusted)
	}
	if p := sourceForm("addon-source-trust", yes); p == "" || len(*trusted) != 1 {
		t.Error("the same yes was taken twice")
	}
}

func TestASourceQuestionRunsOutAndIsDropped(t *testing.T) {
	a := addons.Asked{Source: testSource("One", 'k')}
	stubSources(t, a, nil, nil, nil)
	askSource(a)
	sourceAsk.until = time.Now().Add(-time.Second)
	if p := sourceForm("addon-source-trust", url.Values{"source": {a.ID}, "key": {a.Fingerprint()}}); p == "" {
		t.Error("an old question was still answered")
	}
	askSource(a)
	sourceForm("addon-source-drop", nil)
	if _, ok := askedSource(); ok {
		t.Error("Cancel left the question up")
	}
}

func TestASourceErrorIsSaid(t *testing.T) {
	a := addons.Asked{Source: testSource("One", 'k')}
	stubSources(t, a, addons.ErrSourceKey, nil, nil)
	if p := sourceForm("addon-source-look", url.Values{"address": {"x"}}); !strings.Contains(p, "not the one in the link") {
		t.Errorf("another key is said as %q", p)
	}
	if _, ok := askedSource(); ok {
		t.Error("a source that failed is asked about")
	}
	// Added, with its first catalog still to come: not an error. Not added: one.
	yes := url.Values{"source": {a.ID}, "key": {a.Fingerprint()}}
	stubSources(t, a, nil, errors.New("addons: no network"), []addons.SourceState{{Source: a.Source}})
	askSource(a)
	if p := sourceForm("addon-source-trust", yes); p != "" {
		t.Errorf("a source that was added is called a failure: %q", p)
	}
	stubSources(t, a, nil, addons.ErrSourcesFull, nil)
	askSource(a)
	if p := sourceForm("addon-source-trust", yes); !strings.Contains(p, "Remove one first") {
		t.Errorf("a full list is said as %q", p)
	}
}

func TestTheSourcesListed(t *testing.T) {
	stubSources(t, addons.Asked{}, nil, nil, nil)
	own := addons.Source{ID: addons.OriginalSource, Name: "TECHO5", Address: "github.com/HuskerMinion/techo5", BuiltIn: true}
	body := sourcesPage(addons.SourceState{Source: own, Have: true, Addons: 7},
		addons.SourceState{Source: testSource("One", 'k'), OtherKey: true, Problem: "x"})
	for _, want := range []string{"Add-ons: 7 · came with TECHO5", "Switch off", "Its key has changed", `class="danger"`, `value="addon-source-look"`} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q:\n%s", want, body)
		}
	}
	own.Off = true
	if body := sourcesPage(addons.SourceState{Source: own}); !strings.Contains(body, `name="on" value="yes"`) || strings.Contains(body, "addon-source-remove") {
		t.Errorf("a built-in source switched off:\n%s", body)
	}
}

// The add-on's row says whose it is, and the install form carries it.
func TestAnAddonSaysItsSource(t *testing.T) {
	l := plexListing(true, "", false)
	l.Source, l.Elsewhere, l.DropsKept = testSource("One", 'k'), "TECHO5", true
	w := httptest.NewRecorder()
	addonsAvailable(w, "tok", []addons.Listing{l})
	for _, want := range []string{"From One (github.com/someone/addons).", `name="source" value="00112233aabbccdd"`,
		"TECHO5 lists an add-on of the same name too", "Installing it deletes what"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("lacks %q:\n%s", want, w.Body.String())
		}
	}
	w = httptest.NewRecorder()
	addonInstalledFrom(w, addons.Source{ID: "gone"})
	if !strings.Contains(w.Body.String(), "gets no updates") {
		t.Errorf("a source that is gone: %s", w.Body.String())
	}
}

func TestTheSourceFormsComeBackToTheCard(t *testing.T) {
	for _, what := range []string{"look", "trust", "drop", "remove", "switch"} {
		what = "addon-source-" + what
		if sectionOf(what) != "addons" || tabFor[what] != "system" || saves[what] == nil {
			t.Errorf("%s comes back to %s on %s", what, sectionOf(what), tabFor[what])
		}
	}
}
