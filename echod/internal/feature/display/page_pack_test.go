//go:build !dot && !spot

package display

import (
	"image"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addonhost"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// The Jarvis pack gives the places their animations, and the others give none: the code asks the pack, not the
// skin's name.
func TestPageTheBuiltInPacksAnims(t *testing.T) {
	was := skinPreview
	t.Cleanup(func() { skinPreview = was })
	skinPreview = skinJarvis
	got := skinAnims()
	for _, slot := range skinpack.AnimSlots {
		if got[slot].Name == "" {
			t.Errorf("jarvis gives %s no animation", slot)
		}
	}
	if got["weather.now"].Name != "sky" || got["radar.home"].Name != "pulse" || got["calendar.next"].Name != "glow" {
		t.Errorf("jarvis's animations are %v", got)
	}
	for _, id := range builtinSkinOrder {
		if id == skinJarvis {
			continue
		}
		skinPreview = id
		if a := skinAnims(); len(a) != 0 {
			t.Errorf("skin %s has animations %v", id, a)
		}
	}
}

// commandSkin is an add-on's skin that lays the pages out, with an animation of its own among the device's.
const commandSkin = `{"skin":1,"id":"harbor","name":"Harbor",
	"colors":{"ground":"#0f1c26","accent":"#e0b45c","text":"#eef3f6","dim":"#a9b8c4","rules":"#2c4152"},
	"clock":{"backdrop":"grid"},
	"pages":{"layout":"command","blocks":{"weather":["rain","now"]},
		"anims":{"weather.now":{"shader":"glimmer","params":[0.4,-2]},"radar.home":"pulse","calendar.next":{"shader":"gone"}}}}`

// An add-on's skin lays the pages out as a built-in one does: its layout, its blocks, the device's animations and
// its own, and without the pack everything is as it was.
func TestPageAnAddonsSkinLaysOutThePages(t *testing.T) {
	useCommand(t)
	h, _ := useSkinHost(t)
	pack, _, err := skinpack.Parse([]byte(commandSkin), nil, skinpack.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h.addons = []addonhost.SkinAddon{{ID: "kit", Name: "Kit"}}
	h.packs["kit"] = addonhost.SkinPacked{Pack: pack, Gen: 1, Shaders: map[string]string{"glimmer": "vec4 shade(vec2 p) { return vec4(0.0); }"}}
	refreshAddonSkins()
	skinPreview = addonSkinPrefix + "kit"
	if !commandOn() {
		t.Error("the add-on's skin does not lay out the pages")
	}
	if got := skinPageBlocks("weather"); !slices.Equal(got, []string{"rain", "now"}) {
		t.Errorf("the forecast's blocks are %v", got)
	}
	anims := skinAnims()
	own := anims["weather.now"]
	if own.Name != "glimmer" || own.Addon != "kit" || own.Source == "" || own.Params != [3]float64{0.4, -2, 0} {
		t.Errorf("weather.now has %+v", own)
	}
	if anims["radar.home"] != (pageAnim{Name: "pulse"}) {
		t.Errorf("radar.home has %+v", anims["radar.home"])
	}
	if a, ok := anims["calendar.next"]; ok {
		t.Errorf("a program that was not put has a place: %+v", a)
	}
	look := animLook(gpu.AddonSlot0+3, own, skyRain, 7, image.Rect(0, 0, 100, 100), pageInks(false), false, time.Second, 1)
	if look.Program.Src != own.Source || look.Program.Slot != gpu.AddonSlot0+3 || look.Params[0] != skyRain || look.Params[7] != 0.4 || look.Params[11] != -2 {
		t.Errorf("the program is given %+v", look)
	}

	delete(h.packs, "kit")
	refreshAddonSkins()
	if commandOn() || skinAnims() != nil || skinPageBlocks("weather") != nil {
		t.Error("without its pack the skin still lays out the pages")
	}
}

// The animator checks an add-on's program under the add-on's name, and the device's under its own; a program put
// again with another source is checked anew.
func TestPageAnAddonsProgramIsCheckedAsItsOwn(t *testing.T) {
	a := newAnimator(animatorSeams{})
	first := map[string]pageAnim{"weather.now": {Name: "sky", Addon: "kit", Source: "one"}, "weather.day.1": {Name: "sky"},
		"weather.day.2": {Name: "sky", Addon: "kit", Source: "one", Params: [3]float64{1}}}
	a.skinLocked("addon:kit", first)
	if len(a.reg) != 2 {
		t.Fatalf("%d programs for two", len(a.reg))
	}
	slots := map[int]bool{}
	for _, r := range a.reg {
		slots[r.slot] = true
	}
	if len(slots) != 2 {
		t.Errorf("the programs share a slot: %v", slots)
	}
	a.reg[first["weather.now"].program()].ok = true
	second := maps.Clone(first)
	second["weather.now"] = pageAnim{Name: "sky", Addon: "kit", Source: "two"}
	a.skinLocked("addon:kit", second)
	if r := a.reg[second["weather.now"].program()]; r == nil || r.ok {
		t.Errorf("another source is %+v", r)
	}
}

// What a look rests with has its corner on the home screen over any ground of the skin's, not only the grid, and
// not behind a clock that fills the middle.
func TestPageAStillRestsOnAPlainHomeScreen(t *testing.T) {
	k := useDockLook(t, nil, &addonapi.TurnDock{Rest: "still"}, false)
	useCommandKeep(t)
	h, _ := useSkinHost(t)
	if err := config.Set().Screen().TurnStyle(shaderTestStyle); err != nil {
		t.Fatal(err)
	}
	pack, _, err := skinpack.Parse([]byte(strings.Replace(commandSkin, `"backdrop":"grid"`, `"backdrop":""`, 1)), nil, skinpack.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h.addons = []addonhost.SkinAddon{{ID: "kit", Name: "Kit"}}
	h.packs["kit"] = addonhost.SkinPacked{Pack: pack, Gen: 1}
	refreshAddonSkins()
	skinPreview = addonSkinPrefix + "kit"
	applyTheme(current())
	for style, want := range map[string]bool{styleWords: true, styleClassic: false} {
		img, _ := pageDraw(scene{now: k.now, phase: "idle", style: styleFacts{kind: style, chosen: true}})
		if got := lit(img, ringFieldFor(show8Wide, show8High)) > 0; got != want {
			t.Errorf("%s: the still is there: %v", style, got)
		}
	}
}
