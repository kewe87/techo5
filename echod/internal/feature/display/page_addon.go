//go:build !dot && !spot

package display

import (
	"image"
	"time"
)

// An add-on's page that was put up in answer to somebody, as the forecast and the calendar are one: the
// Jarvis dock takes care of it (answerPainters "addon"), so the ring goes into its corner while the
// device still talks, and in the layout "command" the page is drawn in the pages' own frame
// (page_frame.go), clear of the ring's field, where the ring then rests. A page opened by hand, one that
// has the whole screen and one that holds it stay as they are (addon_screen.go).

// addonAnswer is an add-on's page an answer brought up.
type addonAnswer struct {
	d *Display
	a answerRef
}

func (p *addonAnswer) Up(time.Time) bool    { return p.d.addon.page == p.a.owner }
func (p *addonAnswer) Pending() bool        { return false }
func (p *addonAnswer) Ready(time.Time) bool { return true }
func (p *addonAnswer) Gen() uint64          { return answerGen(p.a) }
func (p *addonAnswer) Hit(image.Point) bool { return false }
func (p *addonAnswer) Hold(now time.Time, _ time.Duration, _ bool) {
	if p.d.addon.page == p.a.owner {
		p.d.addon.touched = now // not forgotten for not being touched (addonPageGone)
	}
}

// Close lets go of the page and leaves it up: it is the add-on's to put away. The next turn is then
// drawn in its place, and the page is there again after it, as any page of an add-on's is.
func (p *addonAnswer) Close() {
	if p.d.addon.page == p.a.owner {
		p.d.addon.voiced = false
	}
}

func (p *addonAnswer) Draw(r *renderer, s scene, _, _ image.Rectangle) { r.addonPage(s) }

// addonAnswersLocked is add-on id having put its page up because somebody asked: the page gets the pages'
// frame, and with a turn under way (turn) the dock takes care of it. A page of the display's own that the
// same answer asked for comes before it, as it does on the screen. Not for one that has the whole screen.
// Under Display.mu.
func (d *Display) addonAnswersLocked(id string, turn bool, now time.Time) {
	if d.addon.page != id {
		return
	}
	d.addon.framed = true
	if !turn {
		return
	}
	if want, _ := d.dock.wantLocked(d, now); want != "" && d.dock.answer.kind != "addon" {
		return
	}
	d.dock.answer, d.dock.shown = answerRef{kind: "addon", owner: id, at: now}, false
}

// dockOffered is whether the dock is in force: the turn screen is the Jarvis ring, and it glows on the ground it
// has, or an add-on's look that docks and may be drawn by its programs (turn_dock_gpu.go).
func dockOffered(now time.Time) bool {
	if !equalizerOn() || !fxOverlayReady() {
		return false
	}
	style := turnStyleValue()
	return style == "jarvis" && dockGlows(now) || packMayDock(style, now)
}

// turnDocks is whether the turn screen kept as style is one that goes into the corner beside a page: the
// Jarvis ring, and an add-on's look that docks. Also while the dock is not in force (dockOffered), so
// that nothing about those turn screens changes with an answer's page.
func turnDocks(style string) bool { return style == "jarvis" || packDocks(addonTurnPack(style)) }

// dockHasTurnLocked is whether the dock has an answer's page to take care of: the turn and the page are
// then its, and the turn is not drawn over the page on the cores (turnScene). Under Display.mu.
func (d *Display) dockHasTurnLocked(now time.Time) bool {
	return d.dock.answer.kind != "" && !d.dock.blocked && dockOffered(now)
}

// addonFramed is whether v is drawn in the pages' frame.
func addonFramed(v *addonPageView) bool {
	return v != nil && v.framed && !v.full && !v.held && commandOn()
}

// addonFrameRooms are the parts of an add-on's page in the pages' frame: the head, the way out at its
// right end, and the board's inside for the scene.
func (r *renderer) addonFrameRooms() (head, closeAt, content image.Rectangle) {
	f := pageFrame(r.w, r.h, pageNarrow, false, r.textSize)
	side := r.s(44)
	y := f.Head.Min.Y + (f.Head.Dy()-side)/2
	return f.Head, image.Rect(f.Head.Max.X-side, y, f.Head.Max.X, y+side), f.Inner
}

// addonFrame draws the frame of an add-on's page: its name in the head, as every page has its title, its
// mark in the column, the time and the way out at the right, and the board's panel.
func (r *renderer) addonFrame(s scene, closeAt image.Rectangle, pill int) {
	v := s.addonPage
	pg := newPageBuilder(r, pageNarrow, false, false)
	pg.Head(v.name)
	pg.Frame()
	r.addonBadge(v, pg.F, pg.In)
	// The time is left of the way out, and of the device's own pill while that is up.
	end := closeAt.Min.X
	if pill > 0 {
		end = min(end, pill)
	}
	t, h := clockText(s.now), pg.F.Head
	r.text(r.small, t, end-r.s(18)-r.width(r.small, t), h.Min.Y+(h.Dy()+capHeight(r.small))/2, pg.In.Hot)
	r.addonClose(closeAt, themePalette())
	pg.Done()
}

// addonBadge is the add-on's mark in the column, drawn as the small ring's counterpart: over the ring's
// middle, as wide as the ring and as far from the board's top as that is from its bottom, in the ring's thin
// lines, with the add-on's icon or initials inside.
func (r *renderer) addonBadge(v *addonPageView, f pageAreas, in pageInk) {
	rad := f.Ring.Dx() / 2
	cx, cy := (f.Ring.Min.X+f.Ring.Max.X)/2, f.Column.Min.Y+rad
	x, y, R := float64(cx), float64(cy), float64(rad)
	r.arcBand(x, y, R-r.sf(1), r.sf(1), 0, 360, in.Line)
	const gap = 7.0 // to each side of the space between two arcs, in degrees
	for i := range 4 {
		from := 45 + 90*float64(i)
		r.arcBand(x, y, R*0.84, r.sf(3), from+gap, from+90-gap, in.Accent)
	}
	if addonHasIcon(v.icon) {
		half := rad * 45 / 100
		r.mdiIconIn(v.icon, image.Rect(cx-half, cy-half, cx+half, cy+half), r.unscaled(2*half), in.Hot)
		return
	}
	face, text := sceneFace(r.faceKey(), rad*7/10, true), addonInitials(v.name)
	r.text(face, text, cx-r.width(face, text)/2, cy+capHeight(face)/2, in.Hot)
}

// addonPageFramed draws the add-on's page in the pages' frame.
func (r *renderer) addonPageFramed(s scene) {
	v := s.addonPage
	pal := themePalette()
	_, closeAt, content := r.addonFrameRooms()
	fillCanvas(r.dst, walnut)
	r.addonFrame(s, closeAt, r.addonPillAt(s).Min.X)
	var lay, chips *sceneLayout
	if v.has {
		chips, content = r.addonBarChips(&r.addon.bar, v.id, v.name, v.sc, image.Rectangle{}, image.Rectangle{}, content, 0)
		lay = r.laid(&r.addon.page, v.id, v.sc, v.local, content, false, v.images)
		r.drawScene(lay, v.scrolls[:], image.Point{}, pal, timersIn(s.timers), v.pics)
		if chips != nil {
			r.drawScene(chips, nil, image.Point{}, pal, nil, nil)
		}
	} else {
		r.addonWaits(v.name, content)
	}
	r.addonPageAtSet(v, lay, chips, closeAt)
}

// addonPageAtSet keeps where the page's parts were drawn, for a finger.
func (r *renderer) addonPageAtSet(v *addonPageView, lay, chips *sceneLayout, closeAt image.Rectangle) {
	r.zmu.Lock()
	r.addon.pageAt.id, r.addon.pageAt.lay, r.addon.pageAt.scrolls = v.id, lay, v.scrolls
	r.addon.pageAt.bar = chips
	r.addon.pageAt.close, r.addon.pageAt.held, r.addon.pageAt.full = closeAt, v.held, v.full
	r.zmu.Unlock()
}

// dockNoTouch is dockNoTouchLocked, taking the lock: an add-on's page drawn behind the ring is not there
// to be touched yet.
func (d *Display) dockNoTouch() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dockNoTouchLocked()
}
