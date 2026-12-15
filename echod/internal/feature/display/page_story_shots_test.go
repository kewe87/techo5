//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The pictures of docs/fork-kw87.md and the README, made with the code the device draws with: the pages in
// English from made-up data, and the frames of the moving ones (a talk that ends with the ring in the corner,
// the rain map's loop, the skies). STORY_SHOTS is the directory they are written to, STORY_HELPER the real
// techo5-gpu built for this machine; docs/images/pages/README.md says how they are put together.

// storyTime is the moment of the pictures, the one of the other pages' tests.
var storyTime = pageTestTime

func storyWeather() home.Weather { return home.Weather{Condition: "rainy", Temp: "7°"} }

func storyForecast() []hass.Day {
	return []hass.Day{
		wxDay(storyTime, 0, "rainy", 8, 2, 80),
		wxDay(storyTime, 1, "partlycloudy", 9, 3, 20),
		wxDay(storyTime, 2, "lightning", 6, 0, 70),
		wxDay(storyTime, 3, "sunny", 5, -1, 5),
		wxDay(storyTime, 4, "snowy", 2, -4, 60),
		wxDay(storyTime, 5, "cloudy", 4, -2, 20),
	}
}

func storyEvents() []hass.Event {
	return []hass.Event{
		calTimed(calClub, "Parents' evening", time.December, 2, 19, 0, 90),
		calTimed(vcWork, "Workshop", time.December, 4, 16, 0, 120),
		calTimed(calHome, "Dentist", time.December, 9, 8, 30, 45),
		calTimed(vcWork, "Planning", time.December, 9, 14, 0, 60),
		calTimed(calHome, "Market", time.December, 12, 9, 0, 180),
		calTimed(vcWork, "Meeting", time.December, 14, 9, 30, 60),
		calTimed(calHome, "Lunch", time.December, 14, 12, 0, 60),
		calTimed(calClub, "Training", time.December, 14, 17, 30, 90),
		calTimed(vcWork, "Planning", time.December, 15, 10, 0, 60),
		calTimed(calClub, "Choir", time.December, 17, 19, 0, 90),
		calTimed(calHome, "Cinema", time.December, 18, 20, 0, 150),
		calTimed(vcWork, "Workshop", time.December, 22, 16, 0, 120),
		calAllDay(calHome, "Family visit", time.December, 25, 2),
		calAllDay(calClub, "New Year's Eve", time.December, 31, 1),
	}
}

func storyCalendar() scene {
	v := calViewOf(time.December, storyTime, storyEvents())
	v.names = map[string]string{calHome: "Family", vcWork: "Work", calClub: "Club"}
	return scene{now: storyTime, phase: "idle", showCalendar: true, cal: v, weather: storyWeather(), forecast: storyForecast()}
}

// storyMap is a made-up map with rain that has come by from the west: by is how far, in pixels.
func storyMap(img *image.RGBA, by float64) {
	blobs := []struct{ x, y, rx, ry, peak float64 }{{760, 300, 200, 110, 1}, {380, 520, 150, 80, 0.7}, {900, 600, 110, 60, 0.5}}
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			fx, fy := float64(x), float64(y)
			land := 0.5 + 0.25*math.Sin(fx/130+fy/90) + 0.2*math.Sin(fx/47-fy/61)
			c := lerp(color.RGBA{10, 28, 38, 255}, color.RGBA{34, 58, 52, 255}, max(0, min(1, land)))
			rain := 0.0
			for _, b := range blobs {
				d := math.Hypot((fx-b.x-by)/b.rx, (fy-b.y+by/4)/b.ry)
				rain = max(rain, b.peak*math.Exp(-d*d*1.6)*(0.86+0.14*math.Sin(fx/23+fy/31)))
			}
			if rain > 0.08 {
				stop := radarLegend[0].c
				switch {
				case rain > 0.75:
					stop = radarLegend[2].c
				case rain > 0.4:
					stop = radarLegend[1].c
				}
				c = lerp(c, stop, min(1, (rain-0.08)*1.5)*0.85)
			}
			img.SetRGBA(x, y, c)
		}
	}
}

func storyRadar() scene {
	s := radarScene(radarFrames(6, show8Wide, show8High, nil), false, home.AlertView{})
	for i, f := range s.radar.Frames {
		storyMap(f.Image, float64(i)*34-100)
	}
	for i, n := range []string{"Sampleton", "Exampleburg", "Testville", "Nowhere"} {
		s.radar.Places[i].Name = n
	}
	s.radar.Credit = "Made-up map and rain, for this picture"
	s.weather, s.forecast = storyWeather(), storyForecast()
	return s
}

func storyForecastPage() scene {
	return scene{now: storyTime, phase: "idle", showWeather: true, weather: storyWeather(), forecast: storyForecast(), sky: fxRain}
}

func storySetup(t *testing.T) {
	t.Helper()
	useLanguage(t, "en")
	useClock(t, true)
	_ = config.Set().Calendar().MondayFirst(true)
}

// The stills, in this edition's layout and in TECHO5's own look (no skin) from the same data, the clock in the
// same style: the styles are the same in both.
func TestStoryStills(t *testing.T) {
	dir := os.Getenv("STORY_SHOTS")
	if dir == "" {
		t.Skip("STORY_SHOTS is not set")
	}
	useCommand(t)
	storySetup(t)
	for _, look := range []struct{ name, skin string }{{"jarvis", skinJarvis}, {"techo5", skinNone}} {
		skinPreview = look.skin
		applyTheme(current())
		home := scene{now: storyTime, phase: "idle", weather: storyWeather(), forecast: storyForecast(),
			style: styleFacts{kind: styleWords, chosen: true}}
		for name, s := range map[string]scene{"home": home, "weather": storyForecastPage(), "radar": storyRadar(), "calendar": storyCalendar()} {
			img, _ := pageDraw(s)
			wxPNG(t, dir+"/"+look.name+"-"+name+".png", img)
		}
	}
}

// storyVoice is a made-up voice's bands at t seconds.
func storyVoice(t float64, seed int) *eqView {
	l, p := eqVoice(0.25+0.7*math.Abs(math.Sin(t*5.3)*math.Sin(t*1.7+0.4)), seed)
	return &eqView{level: l, peak: p}
}

// The moving ones, as the real helper draws them.
func TestStoryFrames(t *testing.T) {
	dir, helper := os.Getenv("STORY_SHOTS"), os.Getenv("STORY_HELPER")
	if dir == "" || helper == "" {
		t.Skip("STORY_SHOTS and STORY_HELPER are not set")
	}
	t.Setenv("PAGES_ANIM_HELPER", helper)

	// A talk, played through the display: the question, the answer with the page behind it, the ring at rest.
	h := newComposeFrames(t)
	commandSeams(t)
	storySetup(t)
	_ = config.Set().Screen().ClockStyle(styleWords)
	rig := newShotRig(t, dir)
	h.d.r = newRenderer(rig.canvas)
	h.now = storyTime
	start := h.now
	n := 0
	play := func(secs float64, lit int) {
		for range int(secs * 1000 / 40) {
			fxOverlayBegin(true)
			s := h.frame(40 * time.Millisecond)
			at := h.now.Sub(start).Seconds()
			s.weather, s.forecast, s.sky = storyWeather(), storyForecast(), fxRain
			if s.style.kind == "" {
				s.style = styleFacts{kind: styleWords, chosen: true}
			}
			for _, v := range []*eqView{s.eq, s.dock.ring} {
				if v != nil && lit > 0 {
					e := storyVoice(at, lit)
					v.level, v.peak, v.quiet = e.level, e.peak, false
				}
			}
			h.d.r.draw(s)
			o := fxOverlayTake()
			if o == nil {
				o = &gpu.Overlay{Frame: animPass}
			}
			if err := rig.disp.FxPresent(rig.canvas, o); err != nil {
				t.Fatal(err)
			}
			if n%2 == 0 {
				rig.save(rig.panel(), fmt.Sprintf("talk/%03d.png", n/2))
			}
			n++
		}
	}
	play(0.8, 0)
	h.voice(voice.State{Phase: "listening"})
	play(2.6, 1)
	h.voice(voice.State{Phase: "thinking", Heard: h.heard})
	play(1.8, 0)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain today."})
	play(0.3, 0)
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Rain today.", Audio: true})
	play(3.6, 7)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Rain today."})
	play(2.6, 0)
	t.Logf("the talk ends in state %s", h.state())

	// The rain map's loop, the pulse at home on it.
	r := newRenderer(rig.canvas)
	ink := pageInks(false)
	radar := storyRadar()
	from := radar.now
	for k := range 48 { // six pictures of 600 ms and the pause of the loop
		at := time.Duration(k) * 100 * time.Millisecond
		radar.now = from.Add(at)
		r.draw(radar)
		img, _ := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: "pulse"}, 0, 7, slotAt(t, r, "radar.home"), ink, false, 20*time.Second+at, 1))
		rig.save(img, fmt.Sprintf("radar/%02d.png", k))
	}

	// The small ring's turn on the home screen.
	still := scene{now: from, phase: "idle", weather: storyWeather(), forecast: storyForecast(),
		style: styleFacts{kind: styleWords, chosen: true}}
	var rest *image.RGBA
	for k := range 45 { // half a second of the ring at rest on both sides, 12.5 pictures a second
		at := time.Duration(k-6) * 80 * time.Millisecond
		still.spin = spinView{on: at >= 0 && at < ringSpinTime, t: at}
		fxOverlayBegin(true)
		r.draw(still)
		o := fxOverlayTake()
		if o == nil {
			o = &gpu.Overlay{Frame: animPass}
		}
		if err := rig.disp.FxPresent(rig.canvas, o); err != nil {
			t.Fatal(err)
		}
		rig.save(rig.panel(), fmt.Sprintf("spin/%02d.png", k))
		// The GPU's first picture of the turn is the CPU's last.
		if now := rig.panel(); at == 0 {
			most, sum := 0, 0
			for i := range now.Pix {
				d := int(now.Pix[i]) - int(rest.Pix[i])
				most, sum = max(most, d, -d), sum+max(d, -d)
			}
			t.Logf("from the CPU's ring to the GPU's: at most %d of 255, %d in all", most, sum)
			if most > 24 {
				t.Error("the ring jumps as the turn begins")
			}
		} else if at < 0 {
			rest = now
		}
	}

	// Every sky on its own, in the place for now.
	for _, c := range []struct {
		name, cond string
		state      int
	}{{"clear", "sunny", skyClear}, {"cloudy", "cloudy", skyCloudy}, {"rain", "rainy", skyRain}, {"snow", "snowy", skySnow},
		{"fog", "fog", skyFog}, {"storm", "lightning", skyStorm}} {
		s := storyForecastPage()
		s.weather.Condition, s.forecast[0].Condition = c.cond, c.cond
		r.draw(s)
		at := slotAt(t, r, "weather.now")
		for k := range 36 {
			img, _ := rig.show(animLook(gpu.AddonSlot0, pageAnim{Name: "sky"}, c.state, 7, at, ink, false, 23*time.Second+time.Duration(k)*100*time.Millisecond, 1))
			out := image.NewRGBA(image.Rect(0, 0, at.Dx()+24, at.Dy()+24))
			draw.Draw(out, out.Rect, img, at.Min.Sub(image.Pt(12, 12)), draw.Src)
			rig.save(out, fmt.Sprintf("sky/%s-%02d.png", c.name, k))
		}
	}
}
