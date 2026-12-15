//go:build !dot && !spot

package display

import (
	"image"
	"slices"
	"strings"
	"sync"

	"golang.org/x/image/font"
)

// The blocks a page's column is made of, and the places for animations they name.
//
// A page makes the list of its blocks, the most important of them marked by their weight, and the frame
// deals them from the top of the column down, leaving out what no longer fits, the lightest first. The
// list is the one thing a skin pack reaches (page_pack.go: its pages part names the blocks a page keeps
// and the order they come in), without the page being touched.
//
//	pg := newPageBuilder(r, pageWide, true, nightNow(s.now)) // the areas, the colors, the places so far
//	pg.Head(tr("weather"))                                // the title; the clock is the page's own
//	pg.Frame()                                            // the scale, the board's panel and corners
//	pg.Column("weather", []pageBlock{
//		pageSlotBlock("now", "weather.now", 9, 100, drawSun),         // a place for an animation, its still
//		pageTextBlock("condition", 6, inkWarm, 2, bodyFace, words),   // a text in a face, 2 lines at most
//		{Name: "range", Weight: 5, Height: rangeHeight, Draw: drawRange}, // or a block of one's own
//	})
//	r.pageButton(pg.F.Foot, tr("ui_radar"), pageKeyNormal, pg.In)       // keys, rows: page_frame.go
//	pg.Slot("weather.day.1", rowOne)                                 // a place in the board
//	pg.Done()                                                        // the places of this frame, for whoever animates
//
// A block is drawn into the rectangle the frame gives it and nowhere else. Its words are cut to the
// column's width, and its height is measured at the text size in force, so a bigger text leaves out a block
// where the column is too short and shows it again at the next size down.

// pageBlock is one block of a column.
type pageBlock struct {
	// Name is the block's name in a pack's pages part (skinpack.PageBlocks).
	Name string
	// Weight is how much the block matters: where the column is too short the lightest is left out first, the
	// later of two as light.
	Weight int
	// Keep is a block no pack may take out and no shortage drop before the others: a warning.
	Keep bool
	// Height is how tall the block is for a column w wide, at the faces the renderer has; 0 or less is a block
	// with nothing to show, which is left out and has no gap.
	Height func(r *renderer, w int) int
	// Draw draws the block in at, which is as wide as the column and as tall as Height said.
	Draw func(pg *pageBuilder, at image.Rectangle)
}

// pageSlot is a place for an animation: its name and the area it has in the frame drawn. Until the
// animations come the block draws its still there.
type pageSlot struct {
	Name string
	At   image.Rectangle
}

// Slot says that a place for an animation is at at in this frame.
func (pg *pageBuilder) Slot(name string, at image.Rectangle) {
	pg.slots = append(pg.slots, pageSlot{name, at})
}

// pageKeep is what a renderer keeps for the pages' blocks: the places for animations of its last finished
// frame, those of the frame under way, and the smaller faces its text has made (pageScaled). It is the
// renderer's own, so a preview's renderer never changes the places the screen's has.
type pageKeep struct {
	mu     sync.Mutex
	seen   []pageSlot // the last finished frame's
	next   []pageSlot // the frame under way's, published when it is done
	hold   bool       // the frame under way is the kept copy of the one before: its places stay
	inDraw bool
	faces  map[pageFaceKey]font.Face
}

// begin starts a frame: it has no places yet.
func (k *pageKeep) begin() {
	k.mu.Lock()
	k.next, k.hold, k.inDraw = nil, false, true
	k.mu.Unlock()
}

// end finishes the frame: its places, none if no page of the frame drew, are the renderer's now.
func (k *pageKeep) end() {
	k.mu.Lock()
	if !k.hold {
		k.seen = k.next
	}
	k.next, k.hold, k.inDraw = nil, false, false
	k.mu.Unlock()
}

// set says the places of the page just drawn: the frame's, which are published when it is done, or at once for
// a page drawn outside a frame (a test).
func (k *pageKeep) set(slots []pageSlot) {
	k.mu.Lock()
	k.next = slices.Clone(slots)
	if !k.inDraw {
		k.seen = k.next
	}
	k.mu.Unlock()
}

// Done ends the page: the places its blocks and it have named are what the renderer's pageSlotsAt gives from
// the end of the frame on. It returns them.
func (pg *pageBuilder) Done() []pageSlot {
	pg.r.pagePlaces.set(pg.slots)
	return pg.slots
}

// pageSlotsAt are the places for animations in the renderer's last finished frame, a copy; none for a frame
// that drew no page of the frame.
func (r *renderer) pageSlotsAt() []pageSlot {
	if r == nil {
		return nil
	}
	r.pagePlaces.mu.Lock()
	defer r.pagePlaces.mu.Unlock()
	return slices.Clone(r.pagePlaces.seen)
}

// pageSlotsHold says that the frame under way shows the page of the frame before, copied (the forecast's
// kept page): its places stay as they were, and no Done is called.
func (r *renderer) pageSlotsHold() {
	r.pagePlaces.mu.Lock()
	r.pagePlaces.hold = true
	r.pagePlaces.mu.Unlock()
}

// pageOrderOf is the blocks the pack in force names for a page, in its order; nil for none. A seam for tests.
var pageOrderOf = skinPageBlocks

// pageArrange is blocks as a pack names them: those of names, in that order, the names the page has no
// block for passed over, and after them the blocks that are Keep and were not named. With no names the
// page's own order and choice stay.
func pageArrange(blocks []pageBlock, names []string) []pageBlock {
	if names == nil {
		return blocks
	}
	var out []pageBlock
	for _, n := range names {
		if i := slices.IndexFunc(blocks, func(b pageBlock) bool { return b.Name == n }); i >= 0 && !slices.ContainsFunc(out, func(b pageBlock) bool { return b.Name == n }) {
			out = append(out, blocks[i])
		}
	}
	for _, b := range blocks {
		if b.Keep && !slices.ContainsFunc(out, func(o pageBlock) bool { return o.Name == b.Name }) {
			out = append(out, b)
		}
	}
	return out
}

// pagePlaced is a block of the list and the area it has been given.
type pagePlaced struct {
	Index int // in the list dealt
	At    image.Rectangle
}

// pageDeal puts the blocks of the list, whose heights are given, one under the other in room from its top,
// a gap between them, in the list's order. What is too tall for room is left out: first the block of the
// least weight (of two as light the later), the Keep blocks last. Blocks with no height are passed over.
func pageDeal(blocks []pageBlock, heights []int, room image.Rectangle, gap int) []pagePlaced {
	var live []int
	for i := range blocks {
		if heights[i] > 0 {
			live = append(live, i)
		}
	}
	total := func() int {
		t := 0
		for _, i := range live {
			t += heights[i] + gap
		}
		return t - gap
	}
	for len(live) > 0 && total() > room.Dy() {
		worst := 0
		for n, i := range live {
			w, v := blocks[i], blocks[live[worst]]
			if (w.Keep && !v.Keep) || (w.Keep == v.Keep && w.Weight > v.Weight) {
				continue
			}
			worst = n
		}
		live = slices.Delete(live, worst, worst+1)
	}
	var out []pagePlaced
	y := room.Min.Y
	for _, i := range live {
		out = append(out, pagePlaced{i, image.Rect(room.Min.X, y, room.Max.X, y+heights[i])})
		y += heights[i] + gap
	}
	return out
}

// Column deals the page's blocks into the column: first as the pack in force names them for page (the
// blocks it keeps and their order), then from the top down with what fits, and draws them. It says the
// names of the blocks drawn, in order.
func (pg *pageBuilder) Column(page string, blocks []pageBlock) []string {
	blocks = pageArrange(blocks, pageOrderOf(page))
	col := pg.F.Column
	heights := make([]int, len(blocks))
	for i, b := range blocks {
		if b.Height != nil {
			heights[i] = b.Height(pg.r, col.Dx())
		}
	}
	var shown []string
	for _, p := range pageDeal(blocks, heights, col, pg.r.s(14)) {
		blocks[p.Index].Draw(pg, p.At)
		shown = append(shown, blocks[p.Index].Name)
	}
	return shown
}

// pageLines is text broken into lines no wider than w, at most most of them: the last is the rest of the
// text cut to fit, with an ellipsis. Empty text has none.
func (r *renderer) pageLines(f font.Face, text string, w, most int) []string {
	lines := r.wrap(f, strings.TrimSpace(text), w)
	if len(lines) > most {
		lines = append(lines[:most-1], strings.Join(lines[most-1:], " "))
	}
	for i := range lines {
		lines[i] = r.pageFit(f, lines[i], w)
	}
	return lines
}

// pageTextFace is the face for text in a column w wide in at most most lines: f, or the largest smaller size
// (down to 70%) in which no word is wider than the column and the lines are no more than most. Only past that
// is the text cut (pageLines); a word is never broken in the middle.
func (r *renderer) pageTextFace(f font.Face, text string, w, most int) font.Face {
	text = strings.TrimSpace(text)
	return r.pageShrink(f, func(g font.Face) bool {
		lines := r.wrap(g, text, w)
		if len(lines) > most {
			return false
		}
		for _, l := range lines {
			if r.width(g, l) > w {
				return false
			}
		}
		return true
	})
}

// pageTextBlock is a block of text in the face face names, in the color of role, at most lines lines long,
// each as wide as the column; in a smaller face, down to 70%, where it would not fit, and cut only where it
// still does not. Without text it has no height.
func pageTextBlock(name string, weight int, role pageRole, lines int, face func(*renderer) font.Face, text string) pageBlock {
	return pageBlock{
		Name: name, Weight: weight,
		Height: func(r *renderer, w int) int {
			f := r.pageTextFace(face(r), text, w, lines)
			return len(r.pageLines(f, text, w, lines)) * f.Metrics().Height.Ceil()
		},
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			r := pg.r
			f := r.pageTextFace(face(r), text, at.Dx(), lines)
			for i, line := range r.pageLines(f, text, at.Dx(), lines) {
				r.text(f, line, at.Min.X, at.Min.Y+i*f.Metrics().Height.Ceil()+f.Metrics().Ascent.Ceil(), pg.In.of(role))
			}
		},
	}
}

// pageSlotBlock is a block that is a place for an animation, named slot: a square size units on a side at
// the column's left, where still draws what stands there until the animation is.
func pageSlotBlock(name, slot string, weight, size int, still func(pg *pageBuilder, at image.Rectangle)) pageBlock {
	return pageBlock{
		Name: name, Weight: weight,
		Height: func(r *renderer, w int) int { return r.s(size) },
		Draw: func(pg *pageBuilder, at image.Rectangle) {
			sq := image.Rect(at.Min.X, at.Min.Y, min(at.Min.X+pg.r.s(size), at.Max.X), at.Max.Y)
			pg.Slot(slot, sq)
			if still != nil {
				still(pg, sq)
			}
		},
	}
}
