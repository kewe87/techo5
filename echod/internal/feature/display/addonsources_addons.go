//go:build !dot && !spot

package display

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/setup"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// The add-ons of one source, opened by a tap on it in the sources' page, and one of them: what it asks for, the
// warning and the box, as the setup page's card has them (setup.ConsentFor), and Install. The box is at the
// end of it all, so on a screen that does not show everything at once it is come to by way of the warning.

// What the pages work with; variables for the tests.
var (
	sourceAddons = func(source string) []addons.Listing {
		var out []addons.Listing
		for _, l := range addons.Get().Available() {
			if l.Source.ID == source {
				out = append(out, l)
			}
		}
		return out
	}
	sourceInstall = func(l addons.Listing) error {
		return addons.Get().InstallFrom(context.Background(), l.Source.ID, l.Addon.ID, l.Version.Version, l.Shown, true)
	}
	sourceInstalling = setup.AddonBusy
)

// installSaysEvery is how often the page says anew how far an install is.
const installSaysEvery = 500 * time.Millisecond

// sourcesBox is the box's id among the hits; no source and no add-on has it.
const sourcesBox = "\x00box"

// offered is whether the add-on shown can be installed here and now.
func (p *sourcesPage) offered() bool {
	return p.addon.Runs && !p.addon.Installed && !p.addon.NeedsNewer && !p.installing
}

// sourceRowTap is a tap on the list of sources, on a source's add-ons or on the box.
func (d *Display) sourceRowTap(x, y int) {
	id := d.r.sourcesHitAt(image.Pt(x, y))
	if id == "" {
		return
	}
	d.mu.Lock()
	p := d.sources
	if p == nil {
		d.mu.Unlock()
		return
	}
	step, source := p.step, p.source.ID
	d.mu.Unlock()
	var put func()
	switch step {
	case sourcesShown:
		for _, s := range sourceList() {
			if s.ID == id {
				put = func() { p.step, p.source, p.scroll, p.said = sourcesAddons, s, 0, "" }
			}
		}
	case sourcesAddons:
		for _, l := range sourceAddons(source) {
			if l.Addon.ID == id {
				put = func() {
					p.step, p.addon, p.agreed, p.scroll, p.said, p.askedAt = sourcesAddon, l, false, 0, "", time.Now()
				}
			}
		}
	case sourcesAddon:
		if id == sourcesBox {
			put = func() { p.agreed = !p.agreed && p.offered() }
		}
	}
	if put == nil {
		return
	}
	d.mu.Lock()
	if d.sources == p && p.step == step {
		put()
	}
	d.mu.Unlock()
}

// sourcesSwipe scrolls a page that is longer than the screen, a notch at a time.
func (d *Display) sourcesSwipe(g touch.Gesture) {
	by := d.r.s(notchPx)
	if g.Kind == touch.SwipeDown {
		by = -by
	}
	most := d.r.sourcesScrollMax()
	d.mu.Lock()
	defer d.mu.Unlock()
	if p := d.sources; p != nil && (p.step == sourcesAddons || p.step == sourcesAddon) {
		p.scroll = min(max(p.scroll+by, 0), most)
	}
}

// installAsked is Install: without the box ticked it only says what is missing. What is installed is what the
// page showed, and the install goes on when the page is left.
func (d *Display) installAsked(p *sourcesPage) {
	d.mu.Lock()
	if d.sources != p || p.step != sourcesAddon || !p.offered() || time.Since(p.askedAt) < sourceAskSettle {
		d.mu.Unlock()
		return
	}
	if !p.agreed {
		p.said, p.bad, p.scroll = capitalize(tr("web_addons_tick_box_install")), true, 0
		d.mu.Unlock()
		return
	}
	l := p.addon
	p.installing, p.agreed, p.said, p.scroll = true, false, "", 0
	d.mu.Unlock()
	slog.Info("add-on sources page: installing an add-on", "id", l.Addon.ID, "version", l.Version.Version, "source", l.Source.ID)
	done := make(chan struct{})
	safe.Go("add-on install progress", func() {
		for t := time.NewTicker(installSaysEvery); ; {
			select {
			case <-done:
				t.Stop()
				return
			case <-t.C:
				d.wake()
			}
		}
	})
	safe.Go("add-on install", func() {
		defer close(done)
		err := sourceInstall(l)
		if err != nil {
			slog.Warn("add-on sources page: the add-on was not installed", "id", l.Addon.ID, "err", err)
		}
		d.mu.Lock()
		if p.addon.Addon.ID == l.Addon.ID && p.addon.Source.ID == l.Source.ID {
			p.installing, p.touched, p.scroll = false, time.Now(), 0
			if p.bad = err != nil; p.bad {
				p.said = sourceErrText(err)
			} else {
				p.addon.Installed, p.said = true, l.Addon.Name+": "+tr("web_addons_installed")
			}
		}
		d.mu.Unlock()
		d.wake()
	})
}

// sourcesHitAt is what is at p on the page as it was drawn last, "" for nothing.
func (r *renderer) sourcesHitAt(p image.Point) string {
	r.zmu.Lock()
	defer r.zmu.Unlock()
	for _, h := range r.srcHits {
		if p.In(h.at) {
			return h.id
		}
	}
	return ""
}

func (r *renderer) sourcesScrollMax() int {
	r.zmu.Lock()
	defer r.zmu.Unlock()
	return r.srcMax
}

// sourcesDrawn keeps what the page just drawn can be tapped at and how far it scrolls.
func (r *renderer) sourcesDrawn(hits []sourcesHit, most int) {
	r.zmu.Lock()
	defer r.zmu.Unlock()
	r.srcHits, r.srcMax = hits, most
}

// sourcesWindow draws what scrolls, high pixels of it, in the window view: put draws it, with the place of its
// top, into nothing but the window. It returns the place and the most it can scroll.
func (r *renderer) sourcesWindow(view image.Rectangle, scroll, high int, put func(top int)) (top, most int) {
	most = max(high-view.Dy(), 0)
	top = view.Min.Y - min(scroll, most)
	full := r.dst
	r.dst = full.SubImage(view).(*image.RGBA)
	put(top)
	r.dst = full
	if most > 0 {
		r.scrollBar(view.Min.Y, view.Max.Y, float64(min(scroll, most))/float64(high), float64(view.Dy())/float64(high))
	}
	return top, most
}

// sourceAddonsDraw is the add-ons of a source in view: each one's name, what it is, and its version or that it
// is installed.
func (r *renderer) sourceAddonsDraw(v *sourcesView, view image.Rectangle) {
	if len(v.addons) == 0 {
		said, c := fmt.Sprintf(tr("addonsrc_count_d"), 0), dim
		switch {
		case v.source.Off:
			said = tr("addonsrc_off")
		case v.source.OtherKey:
			said, c = tr("addonsrc_new_key"), danger
		case v.source.Problem != "" || !v.source.Have:
			said = tr("addonsrc_failed")
		}
		y := view.Min.Y
		for _, l := range r.wrap(r.small, said, view.Dx()) {
			r.text(r.small, l, view.Min.X, y+r.small.Metrics().Ascent.Ceil(), c)
			y += r.small.Metrics().Height.Ceil()
		}
		r.sourcesDrawn(nil, 0)
		return
	}
	name, about := r.small.Metrics(), r.tiny.Metrics()
	high := name.Height.Ceil() + about.Height.Ceil() + r.s(14)
	wide := view.Dx() - r.s(16)
	var hits []sourcesHit
	_, most := r.sourcesWindow(view, v.scroll, high*len(v.addons), func(top int) {
		for i, l := range v.addons {
			at := image.Rect(view.Min.X, top+i*high, view.Max.X, top+(i+1)*high)
			if at = at.Intersect(view); at.Empty() {
				continue
			}
			hits = append(hits, sourcesHit{at: at, id: l.Addon.ID})
			said, c, ink := l.Version.Version, dim, cream
			switch {
			case l.Installed:
				said, c = tr("web_addons_installed"), amber
			case !l.Runs || l.NeedsNewer:
				ink = dim
			}
			y := top + i*high + name.Ascent.Ceil()
			said = r.fit(r.tiny, said, wide/3)
			sw := r.width(r.tiny, said)
			r.text(r.tiny, said, view.Min.X+wide-sw, y, c)
			r.text(r.small, r.fit(r.small, l.Addon.Name, wide-sw-r.s(18)), view.Min.X, y, ink)
			r.text(r.tiny, r.fit(r.tiny, l.Addon.Summary, wide), view.Min.X, y+name.Descent.Ceil()+about.Ascent.Ceil(), dim)
		}
	})
	r.sourcesDrawn(hits, most)
}

// sourceAddonDraw is one add-on in view, with all an install asks.
func (r *renderer) sourceAddonDraw(v *sourcesView, view image.Rectangle) {
	type part struct {
		text string
		c    color.RGBA
		gap  int
		in   int
		box  bool
	}
	l, gap := v.addon, r.s(8)
	var parts []part
	add := func(text string, c color.RGBA, gap int) { parts = append(parts, part{text: text, c: c, gap: gap}) }
	if v.installing {
		said := v.busy
		if said == "" {
			said = fmt.Sprintf(tr("web_addons_busy_installing_s"), l.Addon.Name)
		}
		add(said, amber, 0)
	} else if v.said != "" {
		c := amber
		if v.bad {
			c = danger
		}
		add(v.said, c, 0)
	}
	if l.Addon.Summary != "" {
		add(l.Addon.Summary, cream, gap)
	}
	add(fmt.Sprintf(tr("web_addons_version_by_s_s"), l.Version.Version, l.Addon.Author)+"  ·  "+
		fmt.Sprintf(tr("addonsrc_from_s_s"), l.Source.Name, l.Source.Address), dim, gap)
	switch {
	case l.Installed:
	case !l.Runs || l.NeedsNewer:
		add(fmt.Sprintf(tr("web_addons_not_here_s"), l.Why), danger, gap)
	}
	if !l.NeedsNewer {
		ask := setup.ConsentFor(l)
		for i, a := range ask.Asks {
			c, g := dim, r.s(3)
			if a.Bold {
				c = cream
			}
			if i == 0 {
				g = gap
			}
			parts = append(parts, part{text: a.Text, c: c, gap: g, in: r.s(18)})
		}
		if v.offered() {
			if l.Elsewhere != "" {
				add(fmt.Sprintf(tr("addonsrc_elsewhere_s"), l.Elsewhere), dim, gap)
			}
			if l.DropsKept {
				add(tr("addonsrc_drops"), danger, gap)
			}
			add(ask.Warning, danger, 2*gap)
			parts = append(parts, part{text: ask.Box, c: cream, gap: 2 * gap, in: r.s(40), box: true})
		}
	}
	face := font.Face(r.tiny)
	m := face.Metrics()
	line, wide := m.Height.Ceil(), view.Dx()-r.s(16)
	lines, high := make([][]string, len(parts)), r.s(6)
	for i, p := range parts {
		lines[i] = r.wrap(face, strings.Join(strings.Fields(p.text), " "), wide-p.in)
		high += p.gap + len(lines[i])*line
	}
	var hits []sourcesHit
	_, most := r.sourcesWindow(view, v.scroll, high, func(y int) {
		for i, p := range parts {
			y += p.gap
			x := view.Min.X
			switch {
			case p.box:
				side := r.s(26)
				b := image.Rect(x, y, x+side, y+side)
				r.roundStroke(b, float64(r.s(5)), float64(r.s(2)), cream)
				if v.agreed {
					r.roundFill(b.Inset(r.s(6)), float64(r.s(2)), amber, amber)
				}
				at := image.Rect(x, y-p.gap, view.Max.X, y+max(len(lines[i])*line, side)+r.s(6))
				if at = at.Intersect(view); !at.Empty() {
					hits = append(hits, sourcesHit{at: at, id: sourcesBox})
				}
			case p.in > 0:
				r.text(face, "•", x, y+m.Ascent.Ceil(), p.c)
			}
			for _, t := range lines[i] {
				r.text(face, t, x+p.in, y+m.Ascent.Ceil(), p.c)
				y += line
			}
		}
	})
	r.sourcesDrawn(hits, most)
}
