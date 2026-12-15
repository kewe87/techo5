//go:build !dot && !spot

package display

import (
	"hash/fnv"
	"image"
	"time"
)

// The pages an answer can bring up, as a table. The dock (dock_scene.go) asks nothing of a page but what
// is here, so a page of another kind (an add-on's card) is one more
// entry and no change to the dock. The forecast, the rain map and the calendar are in it, the custom
// screens, and the page an add-on puts up in answer (page_addon.go).

// answerRef is the page an answer asked for: its kind (a key of answerPainters), whose it is when it is
// somebody's (a custom screen's id, an add-on's), and when it was asked for.
type answerRef struct {
	kind, owner string
	at          time.Time
}

// want is the page as the machine names it (dockIn.Want): the kind, and the owner after a colon.
func (a answerRef) want() string {
	if a.owner == "" {
		return a.kind
	}
	return a.kind + ":" + a.owner
}

// answerPainter is one answer page, as the dock knows it. Every method but Draw and Hit is called with
// the display's lock held, since the page's own timers are the display's fields.
type answerPainter interface {
	// Up is whether the page's own time says it is up: not run out, not put away.
	Up(now time.Time) bool
	// Pending is whether the page has been asked for and will come up of itself once the talk is over
	// (the forecast: it is armed while the question is answered, and takes its time from the turn's end).
	Pending() bool
	// Ready is whether the page can be drawn now: what it shows has come. The machine docks only to a
	// page that is, and the display gives a page that is not up after a while (dockDrawTimeout).
	Ready(now time.Time) bool
	// Gen is which page it is, for the canvas: the same for the same page whatever moves on it, another
	// for another page, so that a page is only drawn into the canvas afresh when it is another.
	Gen() uint64
	// Draw draws the page into the canvas, in room, and leaves reserve (the corner the ring is to take)
	// alone. The pages of the display's own draw the whole screen and reserve nothing yet.
	Draw(r *renderer, s scene, room, reserve image.Rectangle)
	// Hit is whether a tap at p is the page's, and nothing else is to have it. The display's own pages
	// take their taps in gesture code of their own, so they say no.
	Hit(p image.Point) bool
	// Hold keeps the page's time from running while the talk lasts: dt of it is put back, and with show
	// a page that has not got its time yet is given it (the forecast's comes at the turn's end).
	Hold(now time.Time, dt time.Duration, show bool)
	// Close puts the page away, and what it armed.
	Close()
}

// answerPainters are the pages an answer can bring up, by kind.
var answerPainters = map[string]func(d *Display, a answerRef) answerPainter{
	"weather":  func(d *Display, a answerRef) answerPainter { return &weatherAnswer{d: d, a: a} },
	"radar":    func(d *Display, a answerRef) answerPainter { return &weatherAnswer{d: d, a: a, radar: true} },
	"calendar": func(d *Display, a answerRef) answerPainter { return &calendarAnswer{d: d, a: a} },
	"custom":   func(d *Display, a answerRef) answerPainter { return &customAnswer{d: d, a: a} },
	"addon":    func(d *Display, a answerRef) answerPainter { return &addonAnswer{d: d, a: a} },
}

// answerGen is the Gen of the page named by a.
func answerGen(a answerRef) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(a.want()))
	return h.Sum64()
}

// weatherAnswer is the forecast page, or the rain map.
type weatherAnswer struct {
	d     *Display
	a     answerRef
	radar bool
}

func (p *weatherAnswer) Up(now time.Time) bool { return now.Before(p.d.weatherUntil) }
func (p *weatherAnswer) Pending() bool         { return p.d.weatherArmed }
func (p *weatherAnswer) Ready(time.Time) bool  { return true }
func (p *weatherAnswer) Gen() uint64           { return answerGen(p.a) }
func (p *weatherAnswer) Hit(image.Point) bool  { return false }
func (p *weatherAnswer) Hold(now time.Time, dt time.Duration, show bool) {
	switch {
	case now.Before(p.d.weatherUntil):
		p.d.weatherUntil = p.d.weatherUntil.Add(dt)
	case show:
		p.d.weatherUntil = now.Add(weatherShow)
	}
}
func (p *weatherAnswer) Close() {
	p.d.weatherArmed, p.d.weatherUntil, p.d.radar = false, time.Time{}, false
}

func (p *weatherAnswer) Draw(r *renderer, s scene, _, _ image.Rectangle) {
	if p.radar {
		r.radarPage(s)
		return
	}
	r.weatherPageKept(s)
	r.weatherSkyOver(s)            // the sky over the page, as draw() has it (the bolt in the gap between the reading and the days)
	r.footerFrom(s, r.footStart()) // right of the small ring's field in the layout "command", as draw() has it
}

// calendarAnswer is the calendar page.
type calendarAnswer struct {
	d *Display
	a answerRef
}

func (p *calendarAnswer) Up(now time.Time) bool { return now.Before(p.d.calUntil) }
func (p *calendarAnswer) Pending() bool         { return false }
func (p *calendarAnswer) Ready(time.Time) bool  { return true }
func (p *calendarAnswer) Gen() uint64           { return answerGen(p.a) }
func (p *calendarAnswer) Hit(image.Point) bool  { return false }
func (p *calendarAnswer) Hold(now time.Time, dt time.Duration, _ bool) {
	if now.Before(p.d.calUntil) {
		p.d.calUntil = p.d.calUntil.Add(dt)
	}
}
func (p *calendarAnswer) Close() { p.d.calUntil, p.d.calDetail = time.Time{}, nil }

func (p *calendarAnswer) Draw(r *renderer, s scene, _, _ image.Rectangle) { r.calendarPage(s) }

// customAnswer is a custom screen an answer opened.
type customAnswer struct {
	d *Display
	a answerRef
}

func (p *customAnswer) Up(time.Time) bool    { return p.d.customs.up == p.a.owner }
func (p *customAnswer) Pending() bool        { return false }
func (p *customAnswer) Ready(time.Time) bool { return true }
func (p *customAnswer) Gen() uint64          { return answerGen(p.a) }
func (p *customAnswer) Hit(image.Point) bool { return false }
func (p *customAnswer) Hold(now time.Time, _ time.Duration, _ bool) {
	if p.d.customs.up == p.a.owner {
		p.d.customs.touched = now // not forgotten for not being touched (dashForgotten)
	}
}
func (p *customAnswer) Close() {
	if p.d.customs.up == p.a.owner {
		p.d.customs.up = ""
	}
}

func (p *customAnswer) Draw(r *renderer, s scene, _, _ image.Rectangle) { r.customPage(s) }

// answerOf is the answer a page asked for by the voice assistant's name makes, or false for a page that
// is not one an answer brings.
func answerOf(page string, now time.Time) (answerRef, bool) {
	switch page {
	case "weather", "radar", "calendar":
		return answerRef{kind: page, at: now}, true
	}
	if _, ok := customByID(page); ok {
		return answerRef{kind: "custom", owner: page, at: now}, true
	}
	return answerRef{}, false
}
