//go:build !dot && !spot

package display

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hass"
)

// The forecast page of the layout "command" (page_weather.go): what is on it, that nothing of it is in the
// ring's field or runs out of its place, that every tap area is what is drawn, and the pictures to look at.

// wxDay is a day of a forecast with all its values given.
func wxDay(at time.Time, n int, cond string, high, low float64, rain int) hass.Day {
	return hass.Day{When: at.AddDate(0, 0, n), Condition: cond, High: high, Low: low, Rain: rain, HasHigh: true, HasLow: true}
}

// wxDraft is the forecast of Entwurf C: today and the five days after it.
func wxDraft(at time.Time) []hass.Day {
	return []hass.Day{
		wxDay(at, 0, "partlycloudy", 8, 2, 0),
		wxDay(at, 1, "rainy", 7, 1, 60),
		wxDay(at, 2, "lightning", 6, 0, 80),
		wxDay(at, 3, "sunny", 5, -1, 5),
		wxDay(at, 4, "snowy", 4, -2, 40),
		wxDay(at, 5, "cloudy", 3, -3, 20),
	}
}

// wxScene is the forecast page up at pageTestTime, with the reading and the forecast given.
func wxScene(cond, temp string, days []hass.Day) scene {
	return scene{now: pageTestTime, phase: "idle", showWeather: true, weather: home.Weather{Condition: cond, Temp: temp}, forecast: days}
}

// wxShift is days with every temperature moved by by degrees.
func wxShift(days []hass.Day, by float64) []hass.Day {
	out := append([]hass.Day(nil), days...)
	for i := range out {
		out[i].High += by
		out[i].Low += by
	}
	return out
}

// wxScenes are the pictures asked for, by name: the draft's weather, rain, a storm with a warning, below
// zero, Fahrenheit, values missing, and a night.
func wxScenes() map[string]scene {
	draft := wxScene("partlycloudy", "7°", wxDraft(pageTestTime))

	rain := wxScene("rainy", "4°", wxDraft(pageTestTime))
	rain.forecast[0].Condition, rain.forecast[0].Rain = "rainy", 90
	rain.sky = fxRain

	storm := wxScene("lightning-rainy", "11°", wxDraft(pageTestTime))
	storm.forecast[0].Condition, storm.forecast[0].Rain = "lightning-rainy", 85
	storm.sky = fxStorm
	storm.alerts = home.AlertView{Here: []home.Alert{
		{Event: "Severe Thunderstorm Warning", Color: color.RGBA{0xe6, 0x39, 0x46, 0xff}, Here: true},
		{Event: "Flood Watch", Color: color.RGBA{0x2e, 0x8b, 0x57, 0xff}, Here: true},
	}}

	cold := wxScene("snowy", "-12°", wxShift(wxDraft(pageTestTime), -14))
	cold.forecast[0].Condition = "snowy"

	fahrenheit := wxScene("sunny", "104°", wxShift(wxDraft(pageTestTime), 96))
	fahrenheit.forecast[0].Condition = "sunny"

	missing := wxScene("cloudy", "", wxDraft(pageTestTime))
	missing.forecast[0].HasHigh, missing.forecast[0].HasLow, missing.forecast[0].Rain = false, false, -1
	missing.forecast[2].HasHigh = false
	missing.forecast[3].HasLow, missing.forecast[3].Rain = false, -1
	missing.forecast[4].HasHigh, missing.forecast[4].HasLow = false, false
	missing.forecast[5].Condition = ""

	night := wxScene("clear-night", "1°", wxDraft(pageTestTime))
	night.forecast[0].Condition = "clear-night"
	night.now = time.Date(2026, 12, 14, 23, 7, 0, 0, time.Local)

	return map[string]scene{"normal": draft, "regen": rain, "gewitter-warnung": storm, "negativ": cold, "fahrenheit": fahrenheit,
		"fehlend": missing, "nacht": night}
}

// wxDraw is the frame of a scene as the screen draws it, the ring at rest and all.
func wxDraw(t *testing.T, s scene) (*image.RGBA, *renderer) {
	t.Helper()
	img, r := pageDraw(s)
	return img, r
}

func wxPNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// With PAGES_WEATHER_SHOTS set, the pictures of the page are written there as PNGs, in the Jarvis skin on a
// Show 8, 24 hours, the ring at rest: German, and at 150% and in Polish (long words) besides.
func TestPageWeatherShots(t *testing.T) {
	dir := os.Getenv("PAGES_WEATHER_SHOTS")
	if dir == "" {
		t.Skip("PAGES_WEATHER_SHOTS is not set")
	}
	useCommand(t)
	setLang := func(l string) {
		if err := config.Set().Screen().Language(l); err != nil {
			t.Fatal(err)
		}
	}
	setLang("de")
	was := clock24.Load()
	clock24.Store(true)
	t.Cleanup(func() {
		clock24.Store(was)
		_ = config.Set().Screen().Language("")
		_ = config.Set().Screen().Night("")
	})
	if err := config.Set().Screen().Night("22-6"); err != nil {
		t.Fatal(err)
	}
	for name, s := range wxScenes() {
		img, _ := wxDraw(t, s)
		wxPNG(t, filepath.Join(dir, name+".png"), img)
	}
	_ = config.Set().Screen().TextSize(150)
	for _, name := range []string{"normal", "gewitter-warnung", "fahrenheit"} {
		img, _ := wxDraw(t, wxScenes()[name])
		wxPNG(t, filepath.Join(dir, name+"-150.png"), img)
	}
	_ = config.Set().Screen().TextSize(0)
	// Long words: French has the widest weekdays and the long "Partiellement nuageux", English the longest
	// single word of the sky ("Thunderstorms").
	setLang("fr")
	img, _ := wxDraw(t, wxScenes()["normal"])
	wxPNG(t, filepath.Join(dir, "normal-lang-fr.png"), img)
	setLang("en")
	img, _ = wxDraw(t, wxScenes()["gewitter-warnung"])
	wxPNG(t, filepath.Join(dir, "gewitter-warnung-lang-en.png"), img)
	_ = config.Set().Screen().TextSize(150)
	img, _ = wxDraw(t, wxScenes()["gewitter-warnung"])
	wxPNG(t, filepath.Join(dir, "gewitter-warnung-lang-en-150.png"), img)
}
