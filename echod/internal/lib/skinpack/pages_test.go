package skinpack

import (
	"slices"
	"strings"
	"testing"
)

const pagesBase = `{"skin":1,"id":"harbor","name":"Harbor","colors":{"ground":"#0f1c26","accent":"#e0b45c","text":"#eef3f6","dim":"#a9b8c4","rules":"#2c4152"}`

// A pack's pages part: what there is not is refused with what there is, and the rest is kept as given.
func TestPages(t *testing.T) {
	for _, tc := range []struct {
		name, pages string
		want        string // "" is ok, else what the error says
	}{
		{"layout", `{"layout":"command"}`, ""},
		{"null", `null`, ""},
		{"unknown layout", `{"layout":"spiral"}`, `"spiral" is not one of "classic", "command"`},
		{"not an object", `"command"`, `invalid manifest`},
		{"unknown field", `{"speed":2}`, `unknown field`},
		{"choice and order", `{"layout":"command","blocks":{"weather":["rain","now"],"calendar":["next"]}}`, ""},
		{"classic with blocks", `{"blocks":{"radar":["legend"]}}`, ""},
		{"unknown block", `{"blocks":{"weather":["now","sunshine"]}}`, `weather: there is no block "sunshine" (the blocks are "now", "temp", "condition"`},
		{"unknown page", `{"blocks":{"tides":["now"]}}`, `"tides" is not a page with blocks ("calendar", "radar", "weather")`},
		{"twice", `{"blocks":{"radar":["time","time"]}}`, `block "time" is listed twice`},
		{"empty list", `{"blocks":{"radar":[]}}`, `radar: the list has no block`},
		{"not a list", `{"blocks":{"radar":"time"}}`, `invalid manifest`},
		{"the device's", `{"anims":{"weather.day.5":"sky","radar.home":"pulse","calendar.next":"glow"}}`, ""},
		{"its own", `{"anims":{"weather.now":{"shader":"glimmer","params":[0.4,-2]},"radar.home":"pulse"}}`, ""},
		{"unknown place", `{"anims":{"weather.tomorrow":"sky"}}`, `"weather.tomorrow" is not a place for an animation (the places are "weather.now", "weather.day.1"`},
		{"unknown animation", `{"anims":{"weather.now":"snowglobe"}}`, `weather.now: there is no animation "snowglobe" (the animations are "glow", "pulse", "sky")`},
		{"no shader", `{"anims":{"weather.now":{"params":[1]}}}`, `there is no animation ""`},
		{"an animation's unknown field", `{"anims":{"weather.now":{"shader":"a","speed":1}}}`, `unknown field`},
		{"a number", `{"anims":{"weather.now":3}}`, `an animation is a name`},
		{"too many params", `{"anims":{"weather.now":{"shader":"a","params":[1,2,3,4]}}}`, `at most 3 params`},
		{"a param out of range", `{"anims":{"weather.now":{"shader":"a","params":[1001]}}}`, `from -1000 to 1000`},
		{"too many animations", `{"anims":{"weather.now":"sky","weather.day.1":"glow","weather.day.2":"pulse","weather.day.3":{"shader":"a"},"weather.day.4":{"shader":"b"}}}`, `at most 4 different animations, got 5`},
	} {
		_, _, err := Parse([]byte(pagesBase+`,"pages":`+tc.pages+`}`), nil, Options{})
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: error %v, want one saying %q", tc.name, err, tc.want)
		}
	}
}

// A pack without the part is classic, and one with it says what it has.
func TestPagesKept(t *testing.T) {
	p, _, err := Parse([]byte(pagesBase+`}`), nil, Options{})
	if err != nil || p.Pages.Layout != LayoutClassic || p.Pages.Blocks != nil || p.Pages.Anims != nil {
		t.Errorf("without the part: %+v, %v", p, err)
	}
	p, _, err = Parse([]byte(pagesBase+`,"pages":{"layout":"command","blocks":{"weather":["rain","now"]},"anims":{
		"weather.now":{"shader":"b","params":[0.5]},"weather.day.1":{"shader":"b"},"radar.home":{"shader":"a"},"calendar.next":"glow"}}}`), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Pages.Layout != LayoutCommand || !slices.Equal(p.Pages.Blocks["weather"], []string{"rain", "now"}) {
		t.Errorf("the pages are %+v", p.Pages)
	}
	if a := p.Pages.Anims["weather.now"]; a.Shader != "b" || !slices.Equal(a.Params, []float64{0.5}) {
		t.Errorf("weather.now has %+v", a)
	}
	if got := p.Pages.Shaders(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("the shaders are %v", got)
	}
}
