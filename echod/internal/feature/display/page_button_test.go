//go:build !dot && !spot

package display

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
)

// In the layout "command" the weather page's button is the key at the right end of the wide frame's foot,
// at 100% and at 150%, clear of the ring's field, and drawn where it is; in the other layout it is where
// it has always been.
func TestPageTheWeatherButtonIsTheFootsKey(t *testing.T) {
	useCommand(t)
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		img, r := pageDraw(pageWeather())
		b, f := r.weatherButton(), pageFrame(r.w, r.h, pageWide, true, pct)
		if b.Empty() || !b.In(f.Foot) || b.Max.X != f.Foot.Max.X || b.Overlaps(f.Ring) {
			t.Errorf("%d%%: the button %v, the foot %v, the ring's field %v", pct, b, f.Foot, f.Ring)
		}
		if d := b.Min.Y - f.Foot.Min.Y - (f.Foot.Max.Y - b.Max.Y); d < -1 || d > 1 {
			t.Errorf("%d%%: the button %v is not in the foot's middle %v", pct, b, f.Foot)
		}
		if lit(img, b) < 100 {
			t.Errorf("%d%%: the button is not drawn at %v: %d lit pixels", pct, b, lit(img, b))
		}
	}
	_ = config.Set().Screen().TextSize(0)

	useClassic(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	if want := image.Rect(r.w-r.margin-r.s(150), r.h-r.s(100), r.w-r.margin, r.h-r.s(52)); r.weatherButton() != want {
		t.Errorf("the classic layout's button is %v, want %v", r.weatherButton(), want)
	}
}

// A tap on the key in the foot turns the page between the forecast and the rain map, as the button always
// has.
func TestPageTheFootsKeyTurnsTheWeatherPage(t *testing.T) {
	useCommand(t)
	d := noticeDisplay(t, show8Wide, show8High)
	d.mu.Lock()
	d.weatherUntil = time.Now().Add(time.Minute)
	d.mu.Unlock()
	d.r.draw(pageWeather())
	at := mid(d.r.weatherButton())
	d.gesture(touch.Gesture{Kind: touch.Tap, X: at.X, Y: at.Y})
	d.mu.Lock()
	radar, up := d.radar, !d.weatherUntil.IsZero()
	d.mu.Unlock()
	if !radar || !up {
		t.Errorf("a tap on the key at %v: the rain map is %v, the page is up %v", at, radar, up)
	}
}

// With PAGES_FRAME_SHOTS set, the alert page is written there as a PNG, in the layout "command": to look at.
func TestVisuAlertShot(t *testing.T) {
	dir := os.Getenv("PAGES_FRAME_SHOTS")
	if dir == "" {
		t.Skip("PAGES_FRAME_SHOTS is not set")
	}
	useCommand(t)
	if err := config.Set().Screen().Language("de"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.Set().Screen().Language("") })
	a := home.Alert{ID: "a", Event: "Wind Advisory", Here: true, Headline: "Windwarnung bis heute Abend", Description: "Sturmböen bis 80 km/h. Lose Gegenstände sichern.\nÄste können abbrechen."}
	b := home.Alert{ID: "b", Event: "Flood Watch", Here: true, Headline: "Hochwasser möglich"}
	img, _ := pageDraw(scene{now: pageTestTime, phase: "idle", showAlert: true, alerts: home.AlertView{Here: []home.Alert{a, b}}})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alert.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The alert page keeps its Close in the same place, which is now the foot's key: Close and the arrows are on
// the screen, apart, clear of the ring's field and tapped where they are drawn, with one alert and with two,
// at 100% and at 150%.
func TestPageTheAlertPageKeepsItsButtons(t *testing.T) {
	useCommand(t)
	at := pageTestTime
	one := home.Alert{ID: "a", Event: "Wind Advisory", Here: true, Headline: "Wind Advisory until tonight", Description: "Gusts to 50 mph."}
	two := home.Alert{ID: "b", Event: "Flood Watch", Here: true, Headline: "Flood Watch"}
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		for _, here := range [][]home.Alert{{one}, {one, two}} {
			img, r := pageDraw(scene{now: at, phase: "idle", showAlert: true, alerts: home.AlertView{Here: here}})
			closeB, prev, next, ring := r.alertCloseButton(), r.alertPrevButton(), r.alertNextButton(), ringFieldFor(r.w, r.h)
			all := image.Rect(0, 0, r.w, r.h)
			if closeB.Empty() || !closeB.In(all) || closeB.Overlaps(ring) {
				t.Errorf("%d%% %d alerts: Close %v, the ring's field %v", pct, len(here), closeB, ring)
			}
			if prev.Max.X > next.Min.X || next.Max.X > closeB.Min.X || prev.Overlaps(ring) || !prev.In(all) {
				t.Errorf("%d%% %d alerts: ‹ %v, › %v and Close %v", pct, len(here), prev, next, closeB)
			}
			if got := r.alertTapped(mid(closeB), len(here), false); got != alertTapClose {
				t.Errorf("%d%% %d alerts: a tap on Close lands on %d", pct, len(here), got)
			}
			// Mark as read, where the alerts offer it, is on the same row.
			if read := r.alertReadButton(len(here)); read.Overlaps(ring) || !read.In(all) || read.Overlaps(closeB) {
				t.Errorf("%d%% %d alerts: Mark as read %v, the ring's field %v", pct, len(here), read, ring)
			}
			if lit(img, closeB) < 100 {
				t.Errorf("%d%% %d alerts: Close is not drawn at %v", pct, len(here), closeB)
			}
		}
	}
}
