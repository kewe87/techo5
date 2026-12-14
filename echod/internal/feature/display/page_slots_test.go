//go:build !dot && !spot

package display

import (
	"image"
	"slices"
	"testing"
)

func slotPage(r *renderer, name string) []pageSlot {
	pg := newPageBuilder(r, pageWide, true, false)
	pg.Slot(name, image.Rect(60, 130, 160, 230))
	return pg.Done()
}

// The places for animations are the renderer's: a preview's renderer drawing after the screen's does not
// change the screen's, and a frame that draws no page of the frame leaves none (the screen's places are not
// kept from a page that has been put away).
func TestPageSlotsBelongToTheRenderer(t *testing.T) {
	useCommand(t)
	screen := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	preview := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	want := slotPage(screen, "weather.now")
	if got := screen.pageSlotsAt(); !slices.Equal(got, want) || len(got) != 1 {
		t.Fatalf("the places after the page: %v, want %v", got, want)
	}

	// A preview draws a page of its own after: its places are its own, and the screen's stay.
	slotPage(preview, "preview.now")
	preview.draw(pageHome(styleClassic))
	if got := screen.pageSlotsAt(); !slices.Equal(got, want) {
		t.Errorf("a preview changed the screen's places: %v, want %v", got, want)
	}
	if got := preview.pageSlotsAt(); len(got) != 0 {
		t.Errorf("a preview's frame with no page of the frame has the places %v", got)
	}

	// A frame of the screen with no page of the frame leaves none.
	screen.draw(pageHome(styleClassic))
	if got := screen.pageSlotsAt(); len(got) != 0 {
		t.Errorf("a frame with no page has the places %v", got)
	}
}

// Within a frame the places of the page drawn are published when the frame is done, not before: the animations
// that read them in between see the frame before whole. A frame that is the kept copy of the one before
// holds them.
func TestPageSlotsAreTheFinishedFramesOwn(t *testing.T) {
	useCommand(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	first := slotPage(r, "a")

	r.pagePlaces.begin()
	second := slotPage(r, "b")
	if got := r.pageSlotsAt(); !slices.Equal(got, first) {
		t.Errorf("in the frame the places are %v, want the frame before's %v", got, first)
	}
	r.pagePlaces.end()
	if got := r.pageSlotsAt(); !slices.Equal(got, second) {
		t.Errorf("after the frame the places are %v, want %v", got, second)
	}

	r.pagePlaces.begin()
	r.pageSlotsHold()
	r.pagePlaces.end()
	if got := r.pageSlotsAt(); !slices.Equal(got, second) {
		t.Errorf("a kept copy has the places %v, want %v", got, second)
	}

	r.pagePlaces.begin()
	r.pagePlaces.end()
	if got := r.pageSlotsAt(); len(got) != 0 {
		t.Errorf("a frame with no page has the places %v", got)
	}
}
