//go:build !dot && !spot

package display

import (
	"image"
	"image/draw"
	"math"
	"time"
)

// The small ring at rest, the CPU's: the Jarvis ring in the layout "command" (page_layout.go) as it
// stands on the home screen and on a page, dim and still, turned to where the minute puts it. Everything
// it is made of is here once, so that the GPU's last picture of a talk (the ring going to rest, dock.go)
// can be given the same numbers and the frame that takes over from it shows no jump.
//
// Worked out once a minute, for the size and the night's colors, as the light it adds to what is under
// it; a frame in between only lays that over the page.

const (
	// jarvisRestBright and jarvisRestGain are the ring at rest's own brightness and the gain it is laid on
	// with. The GPU's ring in the corner is as bright as jarvisRestGain says where it is lit by dockRestF
	// of its full light (dockRestF = jarvisRestBright: see dockRestFor).
	jarvisRestBright = 0.6
	jarvisRestGain   = 0.8
	// jarvisRestSweep is the sweep's strength at rest.
	jarvisRestSweep = 0.35
	// jarvisCenterGain is the gain behind a clock with the ring in the middle of the screen.
	jarvisCenterGain = 0.25
)

// restStance is where the minute puts the ring's moving parts: the segments' and the coils' turn and the
// sweep's edge, in turns.
type restStance struct{ rotO, rotI, sweepAt float64 }

// restStanceAt is the ring's stance in the minute of now: it stands a little further around each minute.
func restStanceAt(now time.Time) restStance {
	m := float64(now.Unix() / 60)
	return restStance{rotO: frac(m * 0.0137), rotI: frac(0.37 - m*0.0219), sweepAt: frac(m * 0.0617)}
}

// restRingOf is the ring at rest at the stance given, for a ring of scale R (in pixels).
func restRingOf(st restStance, R float64) jarvisRing {
	return jarvisRing{
		px: 1 / R, rotO: st.rotO, rotI: st.rotI, sweepAt: st.sweepAt, sweep: jarvisRestSweep,
		bright: jarvisRestBright, scale: true,
	}
}

// restScale is the ring's scale R in a field: its middle's distance to the reach, whole pixels.
func restScale(field image.Rectangle) float64 {
	return math.Round(max(float64(field.Dx())/2/jarvisReach, 8))
}

// restTile is the ring at rest worked out for one minute, one size and one set of colors: its light on
// black, side by side pixels square, the ring's middle at (half, half).
type restTile struct {
	set    bool
	minute int64
	R      float64
	night  bool
	half   int
	pix    *image.RGBA
}

// restRing lays the ring at rest, in the square field, over what is drawn; false where it is not drawn
// that way (a light ground has the ring as ink, which is not added: that is drawn straight).
func (r *renderer) restRing(field image.Rectangle, now time.Time, night bool) bool {
	R := restScale(field)
	line, hot, glows, _ := jarvisColors(night, 0, walnut)
	cx, cy := (field.Min.X+field.Max.X)/2, (field.Min.Y+field.Max.Y)/2
	if !glows {
		j := restRingOf(restStanceAt(now), R)
		j.prepare()
		j.paint(r.dst, jarvisGridFor(int(R)), cx, cy, line, hot, false, jarvisRestGain)
		return true
	}
	t := &r.restCache
	minute := now.Unix() / 60
	if !t.set || t.minute != minute || t.R != R || t.night != night {
		half := int(R*jarvisReach) + 1
		pix := image.NewRGBA(image.Rect(0, 0, 2*half+1, 2*half+1))
		j := restRingOf(restStanceAt(now), R)
		j.prepare()
		j.paint(pix, jarvisGridFor(int(R)), half, half, line, hot, true, jarvisRestGain)
		*t = restTile{set: true, minute: minute, R: R, night: night, half: half, pix: pix}
	}
	r.restBlit(t, cx, cy)
	return true
}

// restLay lays the look l at rest in the field: the ring, or a look's still.
func (r *renderer) restLay(l restLook, field image.Rectangle, now time.Time, night bool) bool {
	if l.pack != nil {
		st := packStillFor(l.pack, field.Dx(), night)
		if st == nil {
			return false
		}
		draw.Draw(r.dst, field, st.pix, image.Point{}, draw.Over)
		return true
	}
	return l.ring && r.restRing(field, now, night)
}

// restBlit adds the tile's light to the screen with its middle at (cx, cy).
func (r *renderer) restBlit(t *restTile, cx, cy int) {
	src, dst := t.pix, r.dst
	for y := 0; y < src.Rect.Dy(); y++ {
		dy := cy - t.half + y
		if dy < dst.Rect.Min.Y || dy >= dst.Rect.Max.Y {
			continue
		}
		for x := 0; x < src.Rect.Dx(); x++ {
			dx := cx - t.half + x
			if dx < dst.Rect.Min.X || dx >= dst.Rect.Max.X {
				continue
			}
			so := y*src.Stride + x*4
			if src.Pix[so+3] == 0 {
				continue
			}
			do := dst.PixOffset(dx, dy)
			for c := 0; c < 3; c++ {
				dst.Pix[do+c] = uint8(min(255, int(dst.Pix[do+c])+int(src.Pix[so+c])))
			}
			dst.Pix[do+3] = 255
		}
	}
}

// restPlan is what the home screen's backdrop (jarvisBackdrop) leaves for the end of the frame, when the
// rest of the page is drawn and it is known which of the two fields is free: the pictures of both fields
// before the grid and after it, to tell by.
type restPlan struct {
	fields    [2]image.Rectangle
	pre, post [2]*image.RGBA
	night     bool
	now       time.Time
	spin      spinView
}

// grab copies the part of the screen in b.
func (r *renderer) grab(b image.Rectangle) *image.RGBA {
	b = b.Intersect(r.dst.Rect)
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		so := r.dst.PixOffset(b.Min.X, b.Min.Y+y)
		copy(out.Pix[y*out.Stride:y*out.Stride+b.Dx()*4], r.dst.Pix[so:so+b.Dx()*4])
	}
	return out
}

// same is whether the screen in b is still as the copy was.
func (r *renderer) same(b image.Rectangle, was *image.RGBA) bool {
	b = b.Intersect(r.dst.Rect)
	for y := 0; y < b.Dy(); y++ {
		so := r.dst.PixOffset(b.Min.X, b.Min.Y+y)
		w := y * was.Stride
		if string(r.dst.Pix[so:so+b.Dx()*4]) != string(was.Pix[w:w+b.Dx()*4]) {
			return false
		}
	}
	return true
}

// restPlanBegin starts the plan for the home screen: the two fields as they are before the grid.
func (r *renderer) restPlanBegin(s scene) *restPlan {
	p := &restPlan{now: s.now, night: nightNow(s.now), spin: s.spin}
	p.fields = [2]image.Rectangle{ringFieldFor(r.w, r.h), ringFieldAltFor(r.w, r.h)}
	for i, f := range p.fields {
		p.pre[i] = r.grab(f)
	}
	return p
}

// restPlanGrid notes the fields as the grid leaves them.
func (r *renderer) restPlanGrid(p *restPlan) {
	for i, f := range p.fields {
		p.post[i] = r.grab(f)
	}
}

// restHome puts the ring at rest on the home screen at the end of the frame: in the first field the
// page has left as the grid made it, or in the second (the clock, the music strip, a timer or anything
// else of the page is in the first), or nowhere. The grid keeps its hole around the ring, as it has
// around the ring in the corner of the other layout.
func (r *renderer) restHome() {
	p := r.restPend
	r.restPend = nil
	if p == nil {
		return
	}
	for i, f := range p.fields {
		if !r.same(f, p.post[i]) {
			continue
		}
		R := restScale(f)
		cx, cy := (f.Min.X+f.Max.X)/2, (f.Min.Y+f.Max.Y)/2
		reach := int(R * jarvisReach)
		for y := f.Min.Y; y < f.Max.Y; y++ {
			for x := f.Min.X; x < f.Max.X; x++ {
				if dx, dy := x-cx, y-cy; dx*dx+dy*dy <= reach*reach {
					o := r.dst.PixOffset(x, y)
					po := (y-f.Min.Y)*p.pre[i].Stride + (x-f.Min.X)*4
					copy(r.dst.Pix[o:o+4], p.pre[i].Pix[po:po+4])
				}
			}
		}
		if p.spin.on {
			r.spinRest(f, p.now, p.spin)
		} else {
			r.restLay(restLookNow(), f, p.now, p.night)
		}
		r.restNext = f
		return
	}
}

// restPage puts the ring at rest on a page that stands (the forecast, the rain map, the calendar, an
// add-on's in their frame), in the layout "command", where nothing of the dock's is over it and no page of
// the kinds the turn's light stays off is up.
func (r *renderer) restPage(s scene) {
	if !commandOn() || s.dock.layer || restBlocked(s) {
		return
	}
	l := restLookNow()
	if l.none() {
		return
	}
	f := ringFieldFor(r.w, r.h)
	if s.spin.on {
		r.spinRest(f, s.now, s.spin) // the GPU's, over the page as it is
		r.restNext = f
		return
	}
	// What the ring covers is kept as the page had it: a talk that begins over this page takes the ring over
	// as the compositor's, and has the canvas as it was before the ring was laid on it (restUnderPut).
	half := int(restScale(f)*jarvisReach) + 1
	cx, cy := (f.Min.X+f.Max.X)/2, (f.Min.Y+f.Max.Y)/2
	region := image.Rect(cx-half, cy-half, cx+half+1, cy+half+1).Intersect(r.dst.Rect)
	under := &restBack{at: region, pix: r.grab(region)}
	if r.restLay(l, f, s.now, nightNow(s.now)) {
		r.restNext = f
		r.restUnder = under
	}
}

// restBack is the part of the screen the ring at rest was laid over, as it was before.
type restBack struct {
	at  image.Rectangle
	pix *image.RGBA
}

// restUnderPut gives back to the screen what the ring covered, for the frame that does not draw the page
// again (the canvas stays as the last frame left it) and has the compositor's ring over it: the canvas then
// has no ring in it, and is the same page, not another or an empty one.
func (r *renderer) restUnderPut(b *restBack) {
	if b == nil {
		return
	}
	for y := 0; y < b.at.Dy(); y++ {
		o := r.dst.PixOffset(b.at.Min.X, b.at.Min.Y+y)
		copy(r.dst.Pix[o:o+b.at.Dx()*4], b.pix.Pix[y*b.pix.Stride:y*b.pix.Stride+b.at.Dx()*4])
	}
}

// restWrap is the shortest way from a to b around the turn, from -0.5 to 0.5.
func restWrap(a, b float64) float64 {
	d := frac(b-a+0.5) - 0.5
	return d
}

// jarvisRestMix gives the numbers jarvisGPUOverlay made (p) their way to the ring at rest, by w, 0 for
// as they are to 1 for the CPU's ring in the corner at its stance: the brightness and the sweep to
// theirs, the turns held where the minute puts them, everything of the voice, the breath, the beat, the
// think and the ripple gone, and the shade behind the ring (which the CPU's has not). At w = 1 the numbers
// of the ring at its stand are the CPU's exactly.
func jarvisRestMix(p [][4]float32, w float64, now time.Time) {
	if w <= 0 {
		return
	}
	w = min(w, 1)
	keep := float32(1 - w)
	st := restStanceAt(now)
	to := func(v *float32, target float64) { *v += float32(w) * (float32(target) - *v) }
	turn := func(v *float32, target float64) { *v = float32(frac(float64(*v) + w*restWrap(float64(*v), target))) }

	to(&p[0][3], jarvisRestBright)
	turn(&p[1][0], st.rotO)
	turn(&p[1][1], st.rotI)
	turn(&p[1][3], st.sweepAt)
	to(&p[2][0], jarvisRestSweep)
	p[2][1] *= keep
	p[2][2] *= keep
	p[2][3] *= keep
	p[3][0] *= keep
	p[3][1] *= keep
	p[3][2] *= keep
	p[3][3] *= keep
	p[4][0] *= keep
	p[4][3] = float32(w) // the finest parts, which a small ring of the program leaves out
	for i := range p[5] {
		p[5][i] *= keep
	}
	for k := 0; k < 5; k++ {
		for i := range p[9+k] {
			p[9+k][i] *= keep
			p[23+k][i] *= keep
		}
	}
	p[18][3] *= keep
	p[22][0] *= keep
}
