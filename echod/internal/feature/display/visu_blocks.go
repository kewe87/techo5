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
// list is the one thing a skin pack reaches (visu_pack.go: its pages part names the blocks a page keeps
// and the order they come in), without the page being touched.
//
//	pg := newVisuPage(r, visuWide, true, nightNow(s.now)) // the areas, the colors, the places so far
//	pg.Head(tr("weather"))                                // the title; the clock is the page's own
//	pg.Frame()                                            // the scale, the board's panel and corners
//	pg.Column("weather", []visuBlock{
//		visuSlotBlock("now", "weather.now", 9, 100, drawSun),         // a place for an animation, its still
//		visuTextBlock("condition", 6, inkWarm, 2, bodyFace, words),   // a text in a face, 2 lines at most
//		{Name: "range", Weight: 5, Height: rangeHeight, Draw: drawRange}, // or a block of one's own
//	})
//	r.visuKey(pg.F.Foot, tr("ui_radar"), visuKeyNormal, pg.In)       // keys, rows: visu_frame.go
//	pg.Slot("weather.day.1", rowOne)                                 // a place in the board
//	pg.Done()                                                        // the places of this frame, for whoever animates
//
// A block is drawn into the rectangle the frame gives it and nowhere else. Its words are cut to the
// column's width, and its height is measured at the text size in force, so a bigger text leaves out a block
// where the column is too short and shows it again at the next size down.

// visuBlock is one block of a column.
type visuBlock struct {
	// Name is the block's name in a pack's pages part (visuPageBlocks).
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
	Draw func(pg *visuPage, at image.Rectangle)
}

// visuSlot is a place for an animation: its name and the area it has in the frame drawn. Until the
// animations come the block draws its still there.
type visuSlot struct {
	Name string
	At   image.Rectangle
}

// Slot says that a place for an animation is at at in this frame.
func (pg *visuPage) Slot(name string, at image.Rectangle) {
	pg.slots = append(pg.slots, visuSlot{name, at})
}

// slotsSeen are the places of the frame last finished.
var slotsSeen struct {
	mu    sync.Mutex
	slots []visuSlot
}

// Done ends the page: the places its blocks and it have named are what visuSlotsAt gives from now on. It
// returns them.
func (pg *visuPage) Done() []visuSlot {
	slotsSeen.mu.Lock()
	slotsSeen.slots = slices.Clone(pg.slots)
	slotsSeen.mu.Unlock()
	return pg.slots
}

// visuSlotsAt are the places for animations in the frame last finished by a page's Done, a copy.
func visuSlotsAt() []visuSlot {
	slotsSeen.mu.Lock()
	defer slotsSeen.mu.Unlock()
	return slices.Clone(slotsSeen.slots)
}

// visuOrderOf is the blocks the pack in force names for a page, in its order; nil for none. A seam for tests.
var visuOrderOf = skinPageBlocks

// visuArrange is blocks as a pack names them: those of names, in that order, the names the page has no
// block for passed over, and after them the blocks that are Keep and were not named. With no names the
// page's own order and choice stay.
func visuArrange(blocks []visuBlock, names []string) []visuBlock {
	if names == nil {
		return blocks
	}
	var out []visuBlock
	for _, n := range names {
		if i := slices.IndexFunc(blocks, func(b visuBlock) bool { return b.Name == n }); i >= 0 && !slices.ContainsFunc(out, func(b visuBlock) bool { return b.Name == n }) {
			out = append(out, blocks[i])
		}
	}
	for _, b := range blocks {
		if b.Keep && !slices.ContainsFunc(out, func(o visuBlock) bool { return o.Name == b.Name }) {
			out = append(out, b)
		}
	}
	return out
}

// visuPlaced is a block of the list and the area it has been given.
type visuPlaced struct {
	Index int // in the list dealt
	At    image.Rectangle
}

// visuDeal puts the blocks of the list, whose heights are given, one under the other in room from its top,
// a gap between them, in the list's order. What is too tall for room is left out: first the block of the
// least weight (of two as light the later), the Keep blocks last. Blocks with no height are passed over.
func visuDeal(blocks []visuBlock, heights []int, room image.Rectangle, gap int) []visuPlaced {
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
	var out []visuPlaced
	y := room.Min.Y
	for _, i := range live {
		out = append(out, visuPlaced{i, image.Rect(room.Min.X, y, room.Max.X, y+heights[i])})
		y += heights[i] + gap
	}
	return out
}

// Column deals the page's blocks into the column: first as the pack in force names them for page (the
// blocks it keeps and their order), then from the top down with what fits, and draws them. It says the
// names of the blocks drawn, in order.
func (pg *visuPage) Column(page string, blocks []visuBlock) []string {
	blocks = visuArrange(blocks, visuOrderOf(page))
	col := pg.F.Column
	heights := make([]int, len(blocks))
	for i, b := range blocks {
		if b.Height != nil {
			heights[i] = b.Height(pg.r, col.Dx())
		}
	}
	var shown []string
	for _, p := range visuDeal(blocks, heights, col, pg.r.s(14)) {
		blocks[p.Index].Draw(pg, p.At)
		shown = append(shown, blocks[p.Index].Name)
	}
	return shown
}

// visuLines is text broken into lines no wider than w, at most most of them: the last is the rest of the
// text cut to fit, with an ellipsis. Empty text has none.
func (r *renderer) visuLines(f font.Face, text string, w, most int) []string {
	lines := r.wrap(f, strings.TrimSpace(text), w)
	if len(lines) > most {
		lines = append(lines[:most-1], strings.Join(lines[most-1:], " "))
	}
	for i := range lines {
		lines[i] = r.visuFit(f, lines[i], w)
	}
	return lines
}

// visuTextBlock is a block of text in the face face names, in the color of role, at most lines lines long,
// each as wide as the column and cut where it is wider. Without text it has no height.
func visuTextBlock(name string, weight int, role visuRole, lines int, face func(*renderer) font.Face, text string) visuBlock {
	return visuBlock{
		Name: name, Weight: weight,
		Height: func(r *renderer, w int) int {
			return len(r.visuLines(face(r), text, w, lines)) * face(r).Metrics().Height.Ceil()
		},
		Draw: func(pg *visuPage, at image.Rectangle) {
			r, f := pg.r, face(pg.r)
			for i, line := range r.visuLines(f, text, at.Dx(), lines) {
				r.text(f, line, at.Min.X, at.Min.Y+i*f.Metrics().Height.Ceil()+f.Metrics().Ascent.Ceil(), pg.In.of(role))
			}
		},
	}
}

// visuSlotBlock is a block that is a place for an animation, named slot: a square size units on a side at
// the column's left, where still draws what stands there until the animation is.
func visuSlotBlock(name, slot string, weight, size int, still func(pg *visuPage, at image.Rectangle)) visuBlock {
	return visuBlock{
		Name: name, Weight: weight,
		Height: func(r *renderer, w int) int { return r.s(size) },
		Draw: func(pg *visuPage, at image.Rectangle) {
			sq := image.Rect(at.Min.X, at.Min.Y, min(at.Min.X+pg.r.s(size), at.Max.X), at.Max.Y)
			pg.Slot(slot, sq)
			if still != nil {
				still(pg, sq)
			}
		},
	}
}
