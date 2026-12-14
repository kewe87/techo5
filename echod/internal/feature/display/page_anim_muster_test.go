//go:build !dot && !spot

package display

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/font"
)

// The sample pages (Musterseiten) the animations are tried on: pages of the frame that name the places as the
// real pages do (weather.now, weather.day.1 to .5, radar.home, calendar.next) and draw a still in each, in
// the manner the pages will: a sun, a cloud, a dot, a card. The real pages are made in other branches; their
// stills decide what the animations lie over, so these are for the tests and the shots, not a promise of them.

// animDisc is a filled circle in the page's colors.
func animDisc(pg *pageBuilder, cx, cy, rad float64, c pageRole, a float64) {
	var pts []pagePt
	for t := 0.0; t < 2*math.Pi; t += math.Pi / 24 {
		pts = append(pts, pagePt{cx + rad*math.Cos(t), cy + rad*math.Sin(t)})
	}
	pg.r.pagePoly(pts, pg.In.of(c), a)
}

// animCloud is a cloud in the upper half of at: its foot at the middle of the place's height.
func animCloud(pg *pageBuilder, at image.Rectangle) {
	w, h := float64(at.Dx()), float64(at.Dy())
	x, y := float64(at.Min.X), float64(at.Min.Y)
	for _, b := range []struct{ cx, cy, r float64 }{{0.34, 0.40, 0.13}, {0.50, 0.32, 0.17}, {0.66, 0.40, 0.12}} {
		animDisc(pg, x+b.cx*w, y+b.cy*h, b.r*min(w, h), inkHot, 1)
	}
	pg.r.pageFill(image.Rect(int(x+0.34*w), int(y+0.40*h), int(x+0.66*w), int(y+0.52*h)), pg.In.Hot, 1)
}

// animStill is the weather's still for a state: a sun alone in the clear, a cloud for the rest.
func animStill(state int) func(pg *pageBuilder, at image.Rectangle) {
	return func(pg *pageBuilder, at image.Rectangle) {
		cx, cy := float64(at.Min.X+at.Dx()/2), float64(at.Min.Y+at.Dy()/2)
		if state == skyClear {
			animDisc(pg, cx, cy, float64(min(at.Dx(), at.Dy()))*0.26, inkWarm, 1)
			return
		}
		animCloud(pg, at)
	}
}

// animMusterWeather is the forecast's sample page: the place for now in the column, and the five days in the
// board, each with the still of its state.
func animMusterWeather(r *renderer, states [6]int) *pageBuilder {
	pg := newPageBuilder(r, pageWide, true, false)
	fillCanvas(r.dst, pg.In.Ground)
	pg.Head("Muster")
	pg.Frame()
	title := func(r *renderer) font.Face { return r.title }
	small := func(r *renderer) font.Face { return r.small }
	pg.Column("weather", []pageBlock{
		pageSlotBlock("now", "weather.now", 9, 120, animStill(states[0])),
		pageTextBlock("temp", 9, inkHot, 1, title, "7°"),
		pageTextBlock("condition", 7, inkWarm, 2, small, "Muster"),
	})
	in := pg.F.Inner
	rowH := in.Dy() / 5
	for i := 0; i < 5; i++ {
		row := image.Rect(in.Min.X, in.Min.Y+i*rowH, in.Max.X, in.Min.Y+(i+1)*rowH)
		if i > 0 {
			r.pageFill(image.Rect(row.Min.X, row.Min.Y, row.Max.X, row.Min.Y+1), pg.In.Faint, 1)
		}
		r.pageRow(row.Inset(r.s(10)), r.small, r.small, []string{"Di", "Mi", "Do", "Fr", "Sa"}[i], fmt.Sprintf("%d° / %d°", 7-i, 1-i), pg.In)
		side := min(rowH-r.s(8), r.s(120))
		icon := image.Rect(row.Min.X+r.s(150), row.Min.Y+(rowH-side)/2, row.Min.X+r.s(150)+side, row.Min.Y+(rowH-side)/2+side)
		pg.Slot(fmt.Sprintf("weather.day.%d", i+1), icon)
		animStill(states[i+1])(pg, icon)
	}
	pg.Done()
	return pg
}

// animMusterRadar is the rain map's sample page: a map's panel and the dot of the home point at its middle.
func animMusterRadar(r *renderer) (*pageBuilder, image.Rectangle) {
	pg := newPageBuilder(r, pageWide, true, false)
	fillCanvas(r.dst, pg.In.Ground)
	pg.Head("Muster")
	pg.Frame()
	in := pg.F.Inner
	r.pageFill(in, pg.In.Faint, 0.5)
	side := r.s(120)
	c := image.Pt((in.Min.X+in.Max.X)/2, (in.Min.Y+in.Max.Y)/2)
	at := image.Rect(c.X-side/2, c.Y-side/2, c.X+side/2, c.Y+side/2)
	pg.Slot("radar.home", at)
	animDisc(pg, float64(c.X), float64(c.Y), float64(r.s(5)), inkAccent, 1)
	pg.Done()
	return pg, at
}

// animMusterCalendar is the calendar's sample page: a card for the next appointment, a rule at its left edge.
func animMusterCalendar(r *renderer) (*pageBuilder, image.Rectangle) {
	pg := newPageBuilder(r, pageWide, true, false)
	fillCanvas(r.dst, pg.In.Ground)
	pg.Head("Muster")
	pg.Frame()
	in := pg.F.Inner
	at := image.Rect(in.Min.X+r.s(20), in.Min.Y+r.s(20), in.Min.X+r.s(20)+r.s(420), in.Min.Y+r.s(20)+r.s(120))
	pg.Slot("calendar.next", at)
	r.pageFill(at, pg.In.Key, 1)
	r.pageFill(image.Rect(at.Min.X, at.Min.Y, at.Min.X+r.s(3), at.Max.Y), pg.In.Accent, 1)
	r.text(r.small, "17:30", at.Min.X+r.s(24), at.Min.Y+r.s(48), pg.In.Hot)
	r.text(r.tiny, "Muster", at.Min.X+r.s(24), at.Min.Y+r.s(90), pg.In.Dim)
	pg.Done()
	return pg, at
}
