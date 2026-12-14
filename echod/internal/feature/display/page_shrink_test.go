//go:build !dot && !spot

package display

import (
	"image"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// withSteps lets text shrink by the steps given until the function it returns is called: {100} is no
// shrinking at all, which the checks below must then find out.
func withSteps(steps []int) (restore func()) {
	was := pageSteps
	pageSteps = steps
	return func() { pageSteps = was }
}

// shrinkCases are the checks of the three parts that show text: each says whether the text was made to fit
// by a smaller face without a cut ("…") and without a word broken. They are made so that the text is too
// wide at 100% and fits at about 80%, and so the checks must fail where nothing shrinks.
func shrinkCases(t *testing.T, r *renderer) map[string]func() (ok bool, what string) {
	in := pageInks(false)
	small := r.small
	// A room that holds the word at about 80% of the face: more than the least size, less than the whole.
	room := r.width(small, "Teilweise") * 82 / 100
	return map[string]func() (bool, string){
		"text": func() (bool, string) {
			f := r.pageTextFace(small, "Teilweise bewölkt", room, 3)
			lines := r.pageLines(f, "Teilweise bewölkt", room, 3)
			whole := strings.Join(lines, " ") == "Teilweise bewölkt"
			return whole && r.width(f, "Teilweise") <= room, strings.Join(lines, "|")
		},
		"key": func() (bool, string) {
			// The room the label has is b.Dx() less half b.Dy(): made to be the word's at 82%, in the key's face.
			h := r.s(42)
			b := image.Rect(10, 10, 10+r.width(r.faces().button, "Teilweise")*82/100+h/2, 10+h)
			got := r.pageButton(b, "Teilweise", pageKeyNormal, in)
			return got == "Teilweise", got
		},
		"row": func() (bool, string) {
			row := image.Rect(10, 10, 10+r.width(small, "Teilweise")*82/100+r.s(12)+r.width(small, "7°")*82/100+2, 10+r.s(40))
			name, value := r.pageRow(row, small, small, "Teilweise", "7°", in)
			return name == "Teilweise" && value == "7°", name + "|" + value
		},
	}
}

// A text that is too wide for its room takes a smaller face first, down to 70%, and is cut only past that:
// the text block, the key and the row, at 100% and at 150%, none with a word broken. With no smaller sizes
// the same text is cut, which shows the checks can fail.
func TestPageTextShrinksBeforeItIsCut(t *testing.T) {
	useCommand(t)
	for _, pct := range []int{0, 150} {
		_ = config.Set().Screen().TextSize(pct)
		r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
		for name, check := range shrinkCases(t, r) {
			if ok, what := check(); !ok {
				t.Errorf("%d%% %s: not whole in a smaller face: %q", pct, name, what)
			}
		}
		// The control: with no smaller faces each of them is cut.
		func() {
			defer withSteps([]int{100})()
			for name, check := range shrinkCases(t, r) {
				if ok, what := check(); ok {
					t.Errorf("%d%% %s: the check passes with no smaller face: %q", pct, name, what)
				}
			}
		}()
	}
}

// A smaller face is really smaller, not below 70% of its own, and kept: the same face is given again.
func TestPageScaledFaces(t *testing.T) {
	useCommand(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	h := func(pct int) int { return r.pageScaled(r.small, pct).Metrics().Height.Ceil() }
	if h(100) != r.small.Metrics().Height.Ceil() || h(85) >= h(100) || h(70) >= h(85) {
		t.Errorf("heights at 100%%, 85%%, 70%%: %d %d %d", h(100), h(85), h(70))
	}
	if r.pageScaled(r.small, 70) != r.pageScaled(r.small, 70) {
		t.Error("a smaller face is made again each time")
	}
	if got := pageSteps[len(pageSteps)-1]; got != 70 {
		t.Errorf("the smallest step is %d%%, want 70%%", got)
	}
	// A face the renderer has not made from its list stays as it is.
	odd := r.nightAlarmFace
	if r.pageScaled(odd, 70) != odd {
		t.Error("a face of another kind was made smaller")
	}
}

// Past the smallest size the text is cut with an ellipsis, in the face of 70%, and a word is never broken
// in the middle: a line is whole words, or the last line is the rest cut.
func TestPageTextIsCutOnlyPastTheSmallest(t *testing.T) {
	useCommand(t)
	r := newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	text := "Donaudampfschifffahrtsgesellschaft und Kapitän"
	room := r.width(r.small, "Donaudampf")
	f := r.pageTextFace(r.small, text, room, 2)
	if f != r.pageScaled(r.small, 70) {
		t.Errorf("a word that fits at no size is in a face of %d high, not the smallest", f.Metrics().Height.Ceil())
	}
	lines := r.pageLines(f, text, room, 2)
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "…") {
		t.Fatalf("the lines are %q", lines)
	}
	for _, l := range lines {
		if r.width(f, l) > room {
			t.Errorf("%q is wider than the room", l)
		}
	}
	// A short text that fits is not touched: its own face, no cut.
	if f := r.pageTextFace(r.small, "Kein Regen", r.width(r.small, "Kein Regen")+5, 2); f != r.small {
		t.Error("a text that fits was made smaller")
	}
}
