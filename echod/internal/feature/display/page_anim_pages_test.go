//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The animations on the real pages of the layout "command" (the forecast, the rain map, the calendar), not on a
// sample page: each names its places, the selection takes them, and what is selected lies where the page drew
// its picture (the icon, the home mark, the next appointment) and nowhere in the ring's field: by day, by night
// and at 150%.

// groundDiffers counts the pixels of b that are not the ground.
func groundDiffers(img *image.RGBA, b image.Rectangle, ground color.RGBA) int {
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != ground {
				n++
			}
		}
	}
	return n
}

func TestAnimOnTheRealPages(t *testing.T) {
	weatherAnimation.Store(true)
	t.Cleanup(func() { weatherAnimation.Store(false) })

	type page struct {
		name  string
		want  []string // the places the selection takes, in order
		areas func(r *renderer, pct int) []image.Rectangle
		draw  func() (scene, *image.RGBA, *renderer)
	}
	pages := []page{
		{"forecast", []string{"weather.now", "weather.day.1"}, func(r *renderer, pct int) []image.Rectangle {
			a := pageFrame(r.w, r.h, pageWide, true, pct)
			return []image.Rectangle{a.Column, a.Board}
		},
			func() (scene, *image.RGBA, *renderer) {
				s := wxScene("rainy", "7°", wxDraft(pageTestTime))
				for i := range s.forecast {
					s.forecast[i].Condition = []string{"cloudy", "snowy", "rainy", "fog", "windy", "sunny"}[i%6]
				}
				img, r, _ := wxPage(s)
				return s, img, r
			}},
		{"rain map", []string{"radar.home"}, func(r *renderer, pct int) []image.Rectangle {
			return []image.Rectangle{pageFrame(r.w, r.h, pageWide, true, pct).Board}
		},
			func() (scene, *image.RGBA, *renderer) {
				s := radarScene(radarFrames(2, show8Wide, show8High, nil), false, home.AlertView{})
				img, r := radarDraw(s)
				return s, img, r
			}},
		{"calendar", []string{"calendar.next"}, func(r *renderer, pct int) []image.Rectangle {
			return []image.Rectangle{pageFrame(r.w, r.h, pageNarrow, false, pct).Column}
		},
			func() (scene, *image.RGBA, *renderer) {
				v := calViews()["month"]
				img, r := calBare(v)
				return scene{now: v.now, phase: "idle", showCalendar: true, cal: v}, img, r
			}},
	}
	for _, night := range []bool{false, true} {
		for _, pct := range []int{0, 150} {
			wxSetup(t, "de", pct, true)
			if night {
				if err := config.Set().Screen().Night("13-15"); err != nil { // the sample time is 14:07
					t.Fatal(err)
				}
			}
			for _, p := range pages {
				s, img, r := p.draw()
				id := p.name
				if night {
					id += " night"
				}
				if nightNow(s.now) != night {
					t.Errorf("%s %d%%: nightNow is %v at %v", id, pct, nightNow(s.now), s.now)
					continue
				}
				ground := pageInks(night).Ground
				if p.name == "calendar" {
					ground = walnut // the bare page is drawn on it (calBare)
				}
				ring := ringFieldFor(r.w, r.h)
				in := animIn{
					Now: s.now, Skin: skin(), Anims: skinAnims(), Slots: r.pageSlotsAt(), Ring: ring, W: r.w, H: r.h,
					Night: night, Ink: pageInks(night),
					State: func(slot string, anim pageAnim) int { return animStateOf(s, slot, anim) },
				}
				sel := animSelect(in)
				var got []string
				for _, c := range sel {
					got = append(got, c.Slot)
				}
				if !slices.Equal(got, p.want) {
					t.Errorf("%s %d%%: selected %v of the places %v, want %v", id, pct, got, r.pageSlotsAt(), p.want)
					continue
				}
				areas := p.areas(r, pct)
				for _, c := range sel {
					switch {
					case c.At.Overlaps(ring):
						t.Errorf("%s %d%%: %s at %v is in the ring's field %v", id, pct, c.Slot, c.At, ring)
					case !slices.ContainsFunc(areas, func(a image.Rectangle) bool { return c.At.In(a) }):
						t.Errorf("%s %d%%: %s at %v is in none of the areas %v", id, pct, c.Slot, c.At, areas)
					case groundDiffers(img, c.At, ground) < 30:
						t.Errorf("%s %d%%: %s at %v holds no picture of the page", id, pct, c.Slot, c.At)
					}
				}
				// What the animator makes of them: a look for each, on the canvas, clear of one another.
				rg := buildAnimRig(t)
				rg.in = in
				rg.register()
				rg.now = rg.now.Add(1)
				rg.in.Idle = 0
				looks := rg.step()
				if len(looks) != len(p.want) {
					t.Errorf("%s %d%%: %d looks, want %d", id, pct, len(looks), len(p.want))
				}
				for i, l := range looks {
					if l.Rect.Overlaps(ring) || !l.Rect.In(image.Rect(0, 0, r.w, r.h)) || (i > 0 && l.Rect.Overlaps(looks[0].Rect)) {
						t.Errorf("%s %d%%: look %d at %v", id, pct, i, l.Rect)
					}
				}
				// At night the page is drawn in its night colors and nothing runs over it.
				if night && !animBlocked(scene{phase: "idle"}, true, true) {
					t.Errorf("%s: night does not block", id)
				}
			}
		}
	}
}
