//go:build !dot && !spot

package display

import (
	"image"
	"slices"
	"testing"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/lib/skinpack"
)

func names(blocks []pageBlock) []string {
	var out []string
	for _, b := range blocks {
		out = append(out, b.Name)
	}
	return out
}

func placedNames(blocks []pageBlock, placed []pagePlaced) []string {
	var out []string
	for _, p := range placed {
		out = append(out, blocks[p.Index].Name)
	}
	return out
}

// The deal: from the top down in the list's order with a gap between, the lightest left out first where the
// column is too short, the later of two as light, Keep blocks last, blocks with no height passed over.
func TestPageDeal(t *testing.T) {
	room := image.Rect(10, 100, 200, 400) // 300 tall
	blocks := []pageBlock{
		{Name: "a", Weight: 9}, {Name: "b", Weight: 5}, {Name: "c", Weight: 5}, {Name: "d", Weight: 1}, {Name: "e", Weight: 7},
	}
	for _, tc := range []struct {
		name    string
		blocks  []pageBlock
		heights []int
		want    []string
	}{
		{"all fit", blocks, []int{50, 50, 50, 50, 50}, []string{"a", "b", "c", "d", "e"}},
		{"exactly fit", blocks, []int{52, 52, 52, 52, 52}, []string{"a", "b", "c", "d", "e"}}, // 5*52 + 4*10 = 300
		{"the lightest goes first", blocks, []int{60, 60, 60, 60, 60}, []string{"a", "b", "c", "e"}},
		{"then the later of two as light", blocks, []int{80, 80, 80, 80, 80}, []string{"a", "b", "e"}},
		{"only what is heaviest is left", blocks, []int{140, 140, 140, 140, 140}, []string{"a", "e"}},
		{"a block too tall for the column alone", blocks[:1], []int{301}, nil},
		{"no height, no gap", blocks, []int{90, 0, 90, 0, 90}, []string{"a", "c", "e"}},
		{"keep is left out last", []pageBlock{{Name: "w", Weight: 1, Keep: true}, {Name: "x", Weight: 9}, {Name: "y", Weight: 8}}, []int{100, 100, 100}, []string{"w", "x"}},
		{"keep goes too when it is all there is", []pageBlock{{Name: "w", Weight: 1, Keep: true}, {Name: "v", Weight: 1, Keep: true}}, []int{200, 200}, []string{"w"}},
	} {
		placed := pageDeal(tc.blocks, tc.heights, room, 10)
		if got := placedNames(tc.blocks, placed); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		y := room.Min.Y
		for _, p := range placed {
			want := image.Rect(room.Min.X, y, room.Max.X, y+tc.heights[p.Index])
			if p.At != want {
				t.Errorf("%s: %s at %v, want %v", tc.name, tc.blocks[p.Index].Name, p.At, want)
			}
			y += tc.heights[p.Index] + 10
		}
		if len(placed) > 0 && y-10 > room.Max.Y {
			t.Errorf("%s: the blocks reach %d, the column ends at %d", tc.name, y-10, room.Max.Y)
		}
	}
}

// The pack names the blocks and their order, from outside the page: the choice and the order are its, a
// name the page has no block for is passed over, the Keep blocks stay.
func TestPageArrange(t *testing.T) {
	list := []pageBlock{{Name: "now"}, {Name: "condition"}, {Name: "range"}, {Name: "warnings", Keep: true}, {Name: "rain"}}
	for _, tc := range []struct {
		name  string
		names []string
		want  []string
	}{
		{"none named: the page's own", nil, []string{"now", "condition", "range", "warnings", "rain"}},
		{"a choice, in the pack's order", []string{"rain", "now"}, []string{"rain", "now", "warnings"}},
		{"a warning named stays where it is named", []string{"warnings", "now"}, []string{"warnings", "now"}},
		{"a name the page has no block for", []string{"legend", "range"}, []string{"range", "warnings"}},
		{"twice", []string{"now", "now"}, []string{"now", "warnings"}},
	} {
		if got := names(pageArrange(list, tc.names)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A page's column, drawn: the blocks named by the pack's seam come in its order and choice without the
// page changing; the places the blocks name are given out after the frame, where the blocks were drawn.
func TestPageColumnOrderChoiceAndSlots(t *testing.T) {
	useCommand(t)
	was := pageOrderOf
	t.Cleanup(func() { pageOrderOf = was })
	text := func(r *renderer) font.Face { return r.small }
	page := func() []pageBlock {
		return []pageBlock{
			pageSlotBlock("now", "w.now", 9, 60, nil),
			pageTextBlock("condition", 7, inkHot, 1, text, "Heiter"),
			pageTextBlock("range", 5, inkDim, 1, text, "8° / 2°"),
			pageTextBlock("rain", 4, inkAccent, 1, text, ""), // nothing to say: no block
		}
	}
	draw := func() ([]string, []pageSlot, *renderer) {
		r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
		pg := newPageBuilder(r, pageWide, true, false)
		shown := pg.Column("weather", page())
		return shown, pg.Done(), r
	}

	pageOrderOf = func(string) []string { return nil }
	if shown, slots, _ := draw(); !slices.Equal(shown, []string{"now", "condition", "range"}) || len(slots) != 1 || slots[0].Name != "w.now" {
		t.Errorf("the page's own: %v, places %v", shown, slots)
	}
	pageOrderOf = func(page string) []string {
		if page != "weather" {
			t.Errorf("the pack was asked for page %q", page)
		}
		return []string{"range", "now"}
	}
	shown, slots, r := draw()
	if !slices.Equal(shown, []string{"range", "now"}) {
		t.Errorf("the pack's order and choice: %v", shown)
	}
	// The slot is under the range now, where the pack put it, in the column.
	col := newPageBuilder(r, pageWide, true, false).F.Column
	if len(slots) != 1 || !slots[0].At.In(col) || slots[0].At.Min.Y <= col.Min.Y {
		t.Errorf("the place %v is not under the range in %v", slots, col)
	}
	if got := r.pageSlotsAt(); !slices.Equal(got, slots) {
		t.Errorf("pageSlotsAt %v, want %v", got, slots)
	}
	// With a pack that leaves the block with the place out there is no place, and the list the frame gave
	// out before is not kept.
	pageOrderOf = func(string) []string { return []string{"condition"} }
	if shown, slots, r := draw(); !slices.Equal(shown, []string{"condition"}) || len(slots) != 0 || len(r.pageSlotsAt()) != 0 {
		t.Errorf("a block left out: %v, places %v, seen %v", shown, slots, r.pageSlotsAt())
	}
}

// The Jarvis pack names no blocks: every page keeps its own order and choice; so does a skin that has no
// pages part at all.
func TestPageTheBuiltInPacksNameNoBlocks(t *testing.T) {
	useCommand(t)
	for _, id := range []string{skinJarvis, skinLCARS, skinNone} {
		skinPreview = id
		for page := range skinpack.PageBlocks {
			if got := skinPageBlocks(page); got != nil {
				t.Errorf("%q: page %s has the blocks %v", id, page, got)
			}
		}
	}
}

// A short column leaves blocks out, the lightest first, and a bigger text makes it shorter: the column at
// 150% has fewer blocks than at 100%, each drawn inside the column.
func TestPageColumnLeavesOutWhatDoesNotFit(t *testing.T) {
	useCommand(t)
	was := pageOrderOf
	pageOrderOf = func(string) []string { return nil }
	t.Cleanup(func() { pageOrderOf = was })
	var counts []int
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		for _, col := range []pageCol{pageWide, pageNarrow} {
			img := image.NewRGBA(image.Rect(0, 0, show8Wide, show8High))
			r := newRenderer(img)
			_, shown := pageSample(r, col, col == pageWide, false)
			if len(shown) == 0 {
				t.Fatalf("%d%% %d: no block", pct, col)
			}
			if col == pageWide {
				// The lightest block of the sample is the first to go.
				if slices.Contains(shown, "long") && len(shown) < 6 {
					t.Errorf("%d%%: the lightest block is shown and a heavier one is not: %v", pct, shown)
				}
				counts = append(counts, len(shown))
			}
		}
	}
	if len(counts) != 2 || counts[1] >= counts[0] {
		t.Errorf("blocks shown at 100%% and 150%%: %v, want fewer at 150%%", counts)
	}
}
