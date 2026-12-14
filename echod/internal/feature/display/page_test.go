//go:build !dot && !spot

package display

import (
	"bytes"
	"cmp"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/feature/phone"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
)

// Step 1 of the Jarvis pages: the small ring at the bottom left (page_layout.go, page_ring.go) in the
// layout "command" the Jarvis pack names. These are the screen's side of it; the machine's is dock_rest_test.go.

var pageTestTime = time.Date(2026, 12, 14, 14, 7, 0, 0, time.Local)

// useCommand makes the screen a Show 8 in the Jarvis skin: the layout "command" is in force.
func useCommand(t *testing.T) {
	t.Helper()
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	keepPalette(t)
	was, wasPreview := show8Clock, skinPreview
	show8Clock = func() bool { return true }
	skinPreview = skinJarvis
	applyTheme(current())
	t.Cleanup(func() {
		show8Clock, skinPreview = was, wasPreview
		applyTheme(current())
		_ = config.Set().Screen().TextSize(0)
		_ = config.Set().Screen().ClockPosition("")
	})
}

// useClassic is the same screen with the skin's layout not asked for: a Show 8 in another skin.
func useClassic(t *testing.T) {
	t.Helper()
	useCommand(t)
	skinPreview = skinLCARS
	applyTheme(current())
}

func pageHome(style string) scene {
	return scene{now: pageTestTime, phase: "idle", weather: hassSunny(), style: styleFacts{kind: style, chosen: true}}
}

func pageWeather() scene {
	return scene{now: pageTestTime, phase: "idle", showWeather: true, weather: home.Weather{Condition: "sunny", Temp: "68°"},
		forecast: sampleForecast(pageTestTime)}
}

// pageRadar is the rain map on a plain grey map, with a town where the ring's field is and a note and a
// credit along the foot.
func pageRadar() scene {
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0x40, 0x40, 0x40, 255
	}
	return scene{now: pageTestTime, phase: "idle", showWeather: true, showRadar: true, weather: hassSunny(),
		radar: home.RadarView{
			Frames: []home.RadarFrame{{Image: img, At: pageTestTime}}, Home: image.Pt(640, 400),
			Places: []home.RadarPlace{{Name: "Omaha", At: image.Pt(110, 712), Pop: 480000}, {Name: "Lincoln", At: image.Pt(900, 300), Pop: 280000}},
			Credit: "Radar data: the national weather service, with a long credit that reaches across the foot of the map",
			Note:   "Showing the second source: the first has no picture for this place",
		}}
}

func pageDraw(s scene) (*image.RGBA, *renderer) {
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	r.draw(s)
	return img, r
}

// lit counts the pixels of b that are lit well above the ground: a ring, and no grid line, is.
func lit(img *image.RGBA, b image.Rectangle) int {
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if int(c.R)+int(c.G)+int(c.B) > int(walnut.R)+int(walnut.G)+int(walnut.B)+90 {
				n++
			}
		}
	}
	return n
}

// onlyGround is whether every pixel of b is the color given.
func onlyColor(img *image.RGBA, b image.Rectangle, c color.RGBA) (image.Point, bool) {
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != c {
				return image.Pt(x, y), false
			}
		}
	}
	return image.Point{}, true
}

// The layout is the pack's to name, and the Show 8's to wear: nothing in the code looks at a skin's name.
func TestPageTheLayoutIsThePacksAndTheShow8s(t *testing.T) {
	for _, tc := range []struct {
		skin  string
		show8 bool
		want  bool
	}{
		{skinJarvis, true, true}, {skinJarvis, false, false}, {skinLCARS, true, false}, {skinNone, true, false},
		{skinHAL, true, false}, {skinC64, true, false}, {skinEInk, true, false},
	} {
		useCommand(t)
		show8Clock = func() bool { return tc.show8 }
		skinPreview = tc.skin
		if got := commandOn(); got != tc.want {
			t.Errorf("skin %q on a Show 8 %v: command %v, want %v", tc.skin, tc.show8, got, tc.want)
		}
	}
	for _, id := range builtinSkinOrder {
		want := layoutClassic
		if id == skinJarvis {
			want = layoutCommand
		}
		if skinLayouts[id] != want {
			t.Errorf("%s: layout %q, want %q", id, skinLayouts[id], want)
		}
	}
	// An add-on's skin has none, whatever it is called.
	useCommand(t)
	skinPreview = addonSkinPrefix + "jarvis"
	if skinLayout() != layoutClassic || commandOn() {
		t.Errorf("an add-on's skin has layout %q", skinLayout())
	}
}

// Both of the ring's places are one function's: the dock's corner and the home screen's are the same square,
// at the bottom left in the layout "command" and at the top right, as they were, in every other.
func TestPageTheRingFieldIsOneFunction(t *testing.T) {
	useCommand(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	field := ringFieldFor(show8Wide, show8High)
	if want := image.Rect(r.margin, show8High-r.s(20)-2*r.s(44), r.margin+2*r.s(44), show8High-r.s(20)); field != want {
		t.Errorf("the field is %v, want %v", field, want)
	}
	if got, home := r.dockCorner(), r.jarvisCornerAt(pageHome(styleAnalog)); got != field || home != field {
		t.Errorf("the dock's corner %v, the home screen's %v, the field %v", got, home, field)
	}
	if alt := ringFieldAltFor(show8Wide, show8High); alt.Dx() != field.Dx() || alt.Max.X != show8Wide-r.margin || alt.Min.Y != field.Min.Y {
		t.Errorf("the other field is %v", alt)
	}

	useClassic(t)
	d, right := 2*r.s(44), show8Wide-r.margin
	top := image.Rect(right-d, r.s(20), right, r.s(20)+d)
	if got, home := r.dockCorner(), r.jarvisCornerAt(pageHome(styleAnalog)); got != top || home != top {
		t.Errorf("classic: the dock's corner %v, the home screen's %v, want %v", got, home, top)
	}
}

// The pages part: a built-in pack names its layout, and what it names it must be one the device has.
func TestPageThePagesPart(t *testing.T) {
	for _, tc := range []struct {
		json   string
		layout string
		ok     bool
	}{
		{`{"skin":1}`, layoutClassic, true},
		{`{"skin":1,"pages":{}}`, layoutClassic, true},
		{`{"skin":1,"pages":{"layout":"classic"}}`, layoutClassic, true},
		{`{"skin":1,"pages":{"layout":"command"}}`, layoutCommand, true},
		{`{"skin":1,"pages":{"layout":"orbit"}}`, "", false},
		{`{"skin":1,"pages":{"layout":"command","dock":"left"}}`, "", false},
		{`{"skin":1,"pages":"command"}`, "", false},
	} {
		rest, layout, err := splitSkinPages([]byte(tc.json))
		if (err == nil) != tc.ok || layout != tc.layout {
			t.Errorf("%s: layout %q, err %v; want %q, ok %v", tc.json, layout, err, tc.layout, tc.ok)
		}
		if tc.ok && string(rest) != "" {
			if _, again, err := splitSkinPages(rest); err != nil || again != layoutClassic {
				t.Errorf("%s: what is left still has a pages part (%q, %v)", tc.json, again, err)
			}
		}
	}
}

// An add-on's pack has no pages part: the device's parser (which the add-on's pack goes through) refuses it as
// a field it does not know, and the add-on library gives the reason before it gets there.
func TestPageAnAddonsPackHasNoPagesPart(t *testing.T) {
	pack := `{"skin": 1, "id": "harbor", "name": "Harbor",
		"colors": {"ground": "#0f1c26", "accent": "#e0b45c", "text": "#eef3f6", "dim": "#a9b8c4", "rules": "#2c4152"}}`
	if _, _, err := skinpack.Parse([]byte(pack), nil, skinpack.Options{}); err != nil {
		t.Fatalf("the pack without the part: %v", err)
	}
	with := strings.Replace(pack, `"name": "Harbor",`, `"name": "Harbor", "pages": {"layout": "command"},`, 1)
	if _, _, err := skinpack.Parse([]byte(with), nil, skinpack.Options{}); err == nil {
		t.Error("the parser took a pages part")
	}
}

// On the home screen the ring is in the first of its two fields that the page has left free: the bottom
// left, the bottom right where the clock is in the first, none where both are in use; and it keeps the
// eye's exceptions, and the ring in the middle that some clocks have.
func TestPageTheHomeScreensRingDodgesTheClock(t *testing.T) {
	useCommand(t)
	left, right := ringFieldFor(show8Wide, show8High), ringFieldAltFor(show8Wide, show8High)

	check := func(name string, s scene, want image.Rectangle) {
		t.Helper()
		img, r := pageDraw(s)
		got := r.restSeenAt()
		if got != want {
			t.Errorf("%s: the ring is in %v, want %v", name, got, want)
		}
		if !want.Empty() && lit(img, want) < 100 {
			t.Errorf("%s: the ring is not on the screen: %d lit pixels", name, lit(img, want))
		}
	}
	check("a dial", pageHome(styleAnalog), left)

	_ = config.Set().Screen().ClockPosition("bottom-left")
	check("a dial in the bottom left", pageHome(styleAnalog), right)
	_ = config.Set().Screen().ClockPosition("bottom-right")
	check("a dial in the bottom right", pageHome(styleAnalog), left)
	_ = config.Set().Screen().ClockPosition("")

	// The music strip takes the foot, and the timers' line sits in the way of both.
	strip := pageHome(styleAnalog)
	strip.strip = true
	check("the music strip", strip, image.Rectangle{})

	// The eye's exceptions: a weather alert's badge, and the style whose figures reach up into the corner.
	alerted := pageHome(styleAnalog)
	alerted.alerts = home.AlertView{Here: []home.Alert{{ID: "a", Event: "Wind Advisory", Here: true}}}
	check("an alert", alerted, image.Rectangle{})
	check("overlap", pageHome(styleOverlap), image.Rectangle{})

	// The clocks with the ring in the middle have it there, and nothing in the corner.
	_, rc := pageDraw(pageHome(styleClassic))
	if got := rc.restSeenAt(); !got.Empty() {
		t.Errorf("the classic clock: a ring in %v", got)
	}
}

// In the other layout the home screen is what it was: the ring at the top right, nothing seen as the small ring.
func TestPageClassicHomeIsAsItWas(t *testing.T) {
	useClassic(t)
	skinPreview = skinJarvis // the skin, on a screen that is no Show 8
	show8Clock = func() bool { return false }
	applyTheme(current())
	img, r := pageDraw(pageHome(styleAnalog))
	top := r.dockCorner()
	if top.Min.Y != r.s(20) || top.Max.X != show8Wide-r.margin {
		t.Fatalf("the corner is %v", top)
	}
	if lit(img, top) < 100 {
		t.Errorf("the ring is not at the top right: %d lit pixels", lit(img, top))
	}
	if got := r.restSeenAt(); !got.Empty() {
		t.Errorf("a small ring is seen at %v", got)
	}
}

// The ring at rest is worked out once a minute, for a size and a night's colors, and a frame in between lays
// the picture over the page: the same picture, pixel for pixel, as drawing the ring would give.
func TestPageTheRingAtRestIsCachedPerMinute(t *testing.T) {
	useCommand(t)
	img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
	r := newRenderer(img)
	field := ringFieldFor(show8Wide, show8High)
	ground := func() {
		fillCanvas(img, walnut)
	}
	ground()
	r.restRing(field, pageTestTime, false)
	first := r.restCache.pix
	if first == nil || !r.restCache.set {
		t.Fatal("nothing is kept")
	}
	// The same minute, a second later: not worked out again.
	ground()
	r.restRing(field, pageTestTime.Add(45*time.Second), false)
	if r.restCache.pix != first {
		t.Error("the ring was worked out again inside the minute")
	}
	cached := image.NewRGBA(img.Rect)
	copy(cached.Pix, img.Pix)

	// As the ring drawn straight is.
	direct := image.NewRGBA(img.Rect)
	fillCanvas(direct, walnut)
	cx, cy := (field.Min.X+field.Max.X)/2, (field.Min.Y+field.Max.Y)/2
	jarvisAtRest(&renderer{paint: paint{dst: direct}}, pageTestTime.Add(45*time.Second), cx, cy, float64(field.Dx())/2/jarvisReach, jarvisRestGain)
	if string(direct.Pix) != string(cached.Pix) {
		t.Error("the picture laid over the page is not the ring drawn on it")
	}

	// The next minute, another size, the night: each is worked out again, and only those.
	for name, f := range map[string]func(){
		"the next minute": func() { r.restRing(field, pageTestTime.Add(time.Minute), false) },
		"another size":    func() { r.restRing(field.Inset(8), pageTestTime.Add(time.Minute), false) },
		"night":           func() { r.restRing(field.Inset(8), pageTestTime.Add(time.Minute), true) },
	} {
		before := r.restCache.pix
		ground()
		f()
		if r.restCache.pix == before {
			t.Errorf("%s: not worked out again", name)
		}
	}
	// Night is red: no blue to speak of.
	ground()
	r.restRing(field, pageTestTime, true)
	var blue, red int
	for y := field.Min.Y; y < field.Max.Y; y++ {
		for x := field.Min.X; x < field.Max.X; x++ {
			c := img.RGBAAt(x, y)
			blue, red = max(blue, int(c.B)-int(walnut.B)), max(red, int(c.R)-int(walnut.R))
		}
	}
	if red < 40 || blue > red/2 {
		t.Errorf("the night's ring: red up to %d, blue up to %d", red, blue)
	}
	// And it stands a little further around each minute.
	ground()
	r.restRing(field, pageTestTime, false)
	a := append([]byte(nil), img.Pix...)
	ground()
	r.restRing(field, pageTestTime.Add(time.Minute), false)
	if string(a) == string(img.Pix) {
		t.Error("the ring stood still from one minute to the next")
	}
}

// Nothing of the pages is in the ring's field: no text and no tap area on the forecast and the rain map, at
// every text size, and the foot's lines begin right of it.
func TestPageTheRingFieldIsFreeOnTheForecastAndTheRainMap(t *testing.T) {
	for _, size := range []int{0, 100, 125, 150} {
		for name, s := range map[string]scene{"forecast": pageWeather(), "rain map": pageRadar()} {
			useCommand(t)
			_ = config.Set().Screen().TextSize(size)
			// With the ring held off: only what the page draws is looked at.
			s.dock = dockView{layer: true}
			img, r := pageDraw(s)
			field := ringFieldFor(show8Wide, show8High)
			want := walnut
			// (The rain map of this layout has the ground there too: page_radar.go.)
			if at, ok := onlyColor(img, field, want); !ok {
				t.Errorf("%s at %d%%: the page has drawn in the ring's field, at %v: %v", name, size, at, img.RGBAAt(at.X, at.Y))
			}
			if b := r.weatherButton(); b.Overlaps(field) {
				t.Errorf("%s at %d%%: the button %v is in the field", name, size, b)
			}
			// The same page in another skin is as it was: the foot starts at the margin.
			if r.footStart() != field.Max.X+r.s(16) {
				t.Errorf("the foot starts at %d", r.footStart())
			}
		}
	}
	useClassic(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	if r.footStart() != r.margin || footStartFor(show8Wide, show8High) != 0 {
		t.Errorf("classic: the foot starts at %d", r.footStart())
	}
}

// On the forecast, the rain map and the calendar the ring is drawn at rest in its field, and is what a finger
// finds there; and not over what no turn's light goes over.
func TestPageThePagesHaveTheRing(t *testing.T) {
	useCommand(t)
	field := ringFieldFor(show8Wide, show8High)
	cal := calendarScenes()["calendar-month"]
	for name, s := range map[string]scene{"forecast": pageWeather(), "rain map": pageRadar(), "calendar": cal} {
		img, r := pageDraw(s)
		if got := r.restSeenAt(); got != field {
			t.Errorf("%s: the ring is seen in %v", name, got)
		}
		if lit(img, field) < 100 {
			t.Errorf("%s: no ring in the field (%d lit)", name, lit(img, field))
		}
		// Not over the settings, a camera, an alert, the drawer, a call.
		blocked := s
		blocked.showDrawer = true
		if _, rb := pageDraw(blocked); !rb.restSeenAt().Empty() {
			t.Errorf("%s: a ring over the drawer", name)
		}
		// Not while the dock's compositor has the page in its layer: the ring is the GPU's then.
		layered := s
		layered.dock = dockView{layer: true}
		if _, rl := pageDraw(layered); !rl.restSeenAt().Empty() {
			t.Errorf("%s: a CPU ring over the compositor's page", name)
		}
	}
	// A page of another layout has none.
	useClassic(t)
	_, rk := pageDraw(pageWeather())
	if got := rk.restSeenAt(); !got.Empty() {
		t.Errorf("classic: a ring seen in %v", got)
	}
}

// The strips along the foot (the announcement, the volume) begin right of the field, and the volume bar
// leaves the ring as it is.
func TestPageTheStripsBeginRightOfTheField(t *testing.T) {
	useCommand(t)
	field := ringFieldFor(show8Wide, show8High)
	if b := announceBox(show8Wide, show8High); b.Min.X < field.Max.X {
		t.Errorf("the announcement strip is %v, the field %v", b, field)
	}
	if onAnnounceStrip(field.Min.X+10, field.Min.Y+10, show8Wide, show8High) {
		t.Error("a tap in the ring's field is the announcement's")
	}
	plain, _ := pageDraw(pageWeather())
	s := pageWeather()
	s.showVolume, s.volume = true, 7
	loud, _ := pageDraw(s)
	for _, b := range []image.Rectangle{field, image.Rect(0, 0, show8Wide, show8High-150)} {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if plain.RGBAAt(x, y) != loud.RGBAAt(x, y) {
					t.Fatalf("the volume bar changed %v of the page and ring", image.Pt(x, y))
				}
			}
		}
	}
	// It is there, along the foot.
	// (Not at one pixel: what the page has behind the bar is its own, and the forecast's has nothing there.)
	along := 0
	for y := show8High - 150; y < show8High; y++ {
		for x := field.Max.X; x < show8Wide; x++ {
			if plain.RGBAAt(x, y) != loud.RGBAAt(x, y) {
				along++
			}
		}
	}
	if along == 0 {
		t.Error("no volume bar")
	}

	useClassic(t)
	if b := announceBox(show8Wide, show8High); b.Min.X != stripPaint(show8Wide, show8High).s(announceInset) {
		t.Errorf("classic: the announcement strip is %v", b)
	}
}

// A finger on the ring starts the listening, before a page has it: on the forecast and the rain map a tap
// elsewhere puts the page away.
func TestPageATapOnTheRingStartsListening(t *testing.T) {
	useCommand(t)
	var started int
	was := ringStartListening
	ringStartListening = func() { started++ }
	t.Cleanup(func() { ringStartListening = was })

	field := ringFieldFor(show8Wide, show8High)
	inField := image.Pt((field.Min.X+field.Max.X)/2, (field.Min.Y+field.Max.Y)/2)
	for _, radar := range []bool{false, true} {
		d := noticeDisplay(t, show8Wide, show8High)
		d.mu.Lock()
		d.weatherUntil, d.radar = time.Now().Add(time.Minute), radar
		d.mu.Unlock()
		s := pageWeather()
		s.showRadar = radar
		if radar {
			s = pageRadar()
		}
		d.r.draw(s)

		started = 0
		d.gesture(touch.Gesture{Kind: touch.Tap, X: inField.X, Y: inField.Y})
		d.mu.Lock()
		still := !d.weatherUntil.IsZero()
		d.mu.Unlock()
		if started != 1 || !still {
			t.Errorf("radar %v: a tap on the ring started %d listenings, the page up %v", radar, started, still)
		}
		// A tap on the page, where it is nothing, puts it away as it did.
		d.gesture(touch.Gesture{Kind: touch.Tap, X: 640, Y: 300})
		d.mu.Lock()
		gone := d.weatherUntil.IsZero()
		d.mu.Unlock()
		if started != 1 || !gone {
			t.Errorf("radar %v: a tap elsewhere started %d listenings, the page gone %v", radar, started, gone)
		}
	}

	// Where there is no ring on the screen it is nothing: the forecast's tap is the forecast's.
	d := noticeDisplay(t, show8Wide, show8High)
	d.mu.Lock()
	d.weatherUntil = time.Now().Add(time.Minute)
	d.mu.Unlock()
	s := pageWeather()
	s.dock = dockView{layer: true}
	d.r.draw(s)
	started = 0
	d.gesture(touch.Gesture{Kind: touch.Tap, X: inField.X, Y: inField.Y})
	if started != 0 {
		t.Error("a tap where no ring is started a listening")
	}

	// The calendar: a tap on free ground does nothing, but on the ring it listens.
	d = noticeDisplay(t, show8Wide, show8High)
	d.mu.Lock()
	d.calUntil, d.calMonth = time.Now().Add(time.Minute), firstOfMonth(pageTestTime)
	d.mu.Unlock()
	d.r.draw(calendarScenes()["calendar-month"])
	started = 0
	d.gesture(touch.Gesture{Kind: touch.Tap, X: inField.X, Y: inField.Y})
	if started != 1 {
		t.Errorf("the calendar: a tap on the ring started %d listenings", started)
	}

	// The home screen: before the clock's own tap (which may be set to nothing).
	d = noticeDisplay(t, show8Wide, show8High)
	_ = config.Set().Screen().ClockTap("nothing")
	d.r.draw(pageHome(styleAnalog))
	started = 0
	d.gesture(touch.Gesture{Kind: touch.Tap, X: inField.X, Y: inField.Y})
	if started != 1 {
		t.Errorf("the home screen: a tap on the ring started %d listenings", started)
	}
}

// The ring the screen drew is the screen's renderer's: a preview's renderer (the skin pictures, the add-on
// cards) drawing between the frame and a finger does not change what the finger finds or what the dock begins
// from.
func TestPageAPreviewDoesNotMoveTheRing(t *testing.T) {
	useCommand(t)
	var started int
	was := ringStartListening
	ringStartListening = func() { started++ }
	t.Cleanup(func() { ringStartListening = was })
	field := ringFieldFor(show8Wide, show8High)
	inField := image.Pt((field.Min.X+field.Max.X)/2, (field.Min.Y+field.Max.Y)/2)
	preview := func(s scene) {
		newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))).draw(s)
	}

	// The screen's frame has the ring; a preview that has none draws after it: the finger still finds the ring.
	d := noticeDisplay(t, show8Wide, show8High)
	d.mu.Lock()
	d.weatherUntil = time.Now().Add(time.Minute)
	d.mu.Unlock()
	d.r.draw(pageWeather())
	preview(pageHome(styleClassic))
	if got := d.r.restSeenAt(); got != field {
		t.Fatalf("a preview moved the screen's ring: %v", got)
	}
	d.gesture(touch.Gesture{Kind: touch.Tap, X: inField.X, Y: inField.Y})
	if started != 1 {
		t.Errorf("a tap on the ring after a preview started %d listenings, want 1", started)
	}
	d.mu.Lock()
	still := !d.weatherUntil.IsZero()
	d.mu.Unlock()
	if !still {
		t.Error("a tap on the ring after a preview put the page away")
	}

	// The screen's frame has none (the compositor has the page); a preview with one draws after it: no ring.
	started = 0
	layered := pageWeather()
	layered.dock = dockView{layer: true}
	d.r.draw(layered)
	preview(pageWeather())
	if got := d.r.restSeenAt(); !got.Empty() {
		t.Fatalf("a preview put a ring on the screen: %v", got)
	}
	if d.ringTapped(inField) || started != 0 {
		t.Error("a tap where the screen has no ring is the ring's after a preview drew one")
	}
}

// Nothing is the ring's while something is up that no ring goes over: the home screen under a call (the
// setting that has the call over the page) has no ring, and a finger on its place is not the ring's.
func TestPageNoRingOverACall(t *testing.T) {
	useCommand(t)
	var started int
	was := ringStartListening
	ringStartListening = func() { started++ }
	t.Cleanup(func() { ringStartListening = was })
	field := ringFieldFor(show8Wide, show8High)
	inField := image.Pt((field.Min.X+field.Max.X)/2, (field.Min.Y+field.Max.Y)/2)

	for name, s := range map[string]scene{"home": pageHome(styleAnalog), "forecast": pageWeather(), "calendar": calendarScenes()["calendar-month"]} {
		img, r := pageDraw(s)
		if r.restSeenAt() != field {
			t.Fatalf("%s: no ring to begin with", name)
		}
		s.call = phone.State{Phase: phone.Talking}
		after, r2 := pageDraw(s)
		if got := r2.restSeenAt(); !got.Empty() {
			t.Errorf("%s with a call: the ring is seen in %v", name, got)
		}
		if name == "home" && string(after.Pix) == string(img.Pix) {
			t.Error("home with a call is the home screen with its ring")
		}
		for _, other := range []func(*scene){
			func(s *scene) { s.showDrawer = true }, func(s *scene) { s.setupAsking = true }, func(s *scene) { s.announceRecording = true },
		} {
			o := s
			o.call = phone.State{}
			other(&o)
			if _, r := pageDraw(o); !r.restSeenAt().Empty() {
				t.Errorf("%s: a ring over what blocks it", name)
			}
		}
	}

	// A finger: the last frame saw something up (the dock's list), or a call began since.
	d := noticeDisplay(t, show8Wide, show8High)
	d.r.draw(pageHome(styleAnalog))
	d.mu.Lock()
	d.dock.blocked = true
	d.mu.Unlock()
	if d.ringTapped(inField) {
		t.Error("a tap on the place of the ring is the ring's while a frame has seen something block it")
	}
	d.mu.Lock()
	d.dock.blocked = false
	d.mu.Unlock()
	if !d.ringTapped(inField) {
		t.Error("the ring is not found when nothing blocks it")
	}
}

// With PAGES_SHOTS set, the pages with the ring at rest are written there as PNGs, in the Jarvis skin on a
// Show 8, in German: to look at.
func TestPageShots(t *testing.T) {
	dir := os.Getenv("PAGES_SHOTS")
	if dir == "" {
		t.Skip("PAGES_SHOTS is not set")
	}
	useCommand(t)
	if err := config.Set().Screen().Language("de"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
	write := func(name string, s scene) {
		t.Helper()
		img, _ := pageDraw(s)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("weather", pageWeather())
	write("radar", pageRadar())
	write("calendar-month", calendarScenes()["calendar-month"])
	for _, pos := range []string{"", "bottom-left", "bottom-right"} {
		_ = config.Set().Screen().ClockPosition(pos)
		for _, st := range []string{styleAnalog, styleBig} {
			write("start-"+st+"-"+cmp.Or(pos, "middle"), pageHome(st))
		}
	}
	for _, pos := range []string{"", "bottom-left"} {
		_ = config.Set().Screen().ClockPosition(pos)
		write("start-words-"+cmp.Or(pos, "middle"), pageHome(styleWords))
	}
	_ = config.Set().Screen().ClockPosition("")
	_ = config.Set().Screen().TextSize(150)
	write("weather-150", pageWeather())
	write("radar-150", pageRadar())
}
