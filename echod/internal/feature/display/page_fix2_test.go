//go:build !dot && !spot

package display

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/home"
)

// The tests of the last round of fixes before the release, one to a point; each is red without its change.

// ellipsisEnd is whether text ends in the mark of a cut.
func ellipsisEnd(text string) bool { return strings.HasSuffix(text, ellipsis) }

// Points 1 and 2: the Day has the tabs of the Week and the Month in the same places (TestPageCalendarTabsAndKeysStandStill),
// and in every view, in every language and at every text size, the title is one of its shorter forms where the
// keys leave little room, never a cut word ("14.…", "Dezemb…").
func TestFixCalendarTitlesAreShorterNotCut(t *testing.T) {
	now := vcAt(2026, time.December, 14, 14, 7)
	for _, lang := range []string{"en", "ca", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		for _, pct := range []int{0, 125, 150} {
			pageCalSetup(t, lang, pct, true)
			views := calViews()
			head := calAreasOf("month", pct).Head
			var tabLeft int
			lefts := map[string]int{}
			var r *renderer
			for _, name := range []string{"week", "month", "day"} {
				_, r = calBare(views[name])
				left := head.Max.X
				for _, h := range calHitList(r) {
					if h.r.Max.Y <= head.Max.Y && h.kind != calNone {
						left = min(left, h.r.Min.X)
					}
				}
				lefts[name] = left
				if name == "week" {
					for _, h := range calHitList(r) {
						if h.kind == calViewDay {
							tabLeft = h.r.Min.X
						}
					}
				}
			}
			// The Day's own tab is not a tap: its place is the Week's.
			lefts["day"] = min(lefts["day"], tabLeft)
			first := weekStart(now)
			for name, titles := range map[string][]string{
				"week":  weekTitles(first),
				"month": monthTitles(vcAt(2026, time.December, 1, 0, 0), now, lang),
				"day":   dayTitles(now, lang),
			} {
				room := lefts[name] - r.s(14) - head.Min.X
				f, title := r.headTitle(titles, room)
				if ellipsisEnd(title) || r.width(f, title) > room {
					t.Errorf("%s %d%% %s: the title is %q (%d wide, room %d)", lang, pct, name, title, r.width(f, title), room)
				}
			}
			if lang == "de" && pct == 150 {
				if _, w := r.headTitle(weekTitles(first), lefts["week"]-r.s(14)-head.Min.X); w != "14.–20." {
					t.Errorf("de 150%%: the week's title is %q, want 14.–20.", w)
				}
				if _, m := r.headTitle(monthTitles(vcAt(2026, time.December, 1, 0, 0), now, lang), lefts["month"]-r.s(14)-head.Min.X); m != "Dez." {
					t.Errorf("de 150%%: the month's title is %q, want Dez.", m)
				}
			}
		}
	}
	// The control: a title with room for none of its forms is cut, so the check above finds a cut one.
	pageCalSetup(t, "de", 0, true)
	_, r := calBare(calViews()["month"])
	if _, cut := r.headTitle([]string{"Dezember 2026", "Dez."}, r.width(r.micro, "Dez.")-3); !ellipsisEnd(cut) {
		t.Errorf("the control does not cut: %q", cut)
	}
}

// Point 3: a title in a box of the week is never wider than the box: a word that fits in no size is cut, in
// every width and in every number of lines.
func TestFixCalendarBlockTitleNeverWiderThanTheBlock(t *testing.T) {
	for _, pct := range []int{0, 125, 150} {
		pageCalSetup(t, "de", pct, true)
		_, r := calBare(calViews()["week"])
		for _, title := range []string{"Chorprobe", "Besprechung", "Elternabend Grundschule", "Parent-teacher night", "Zahnarzttermin"} {
			for tw := r.s(24); tw <= r.s(130); tw += 3 {
				for room := 1; room <= 3; room++ {
					f, lines := r.fitTitle(title, tw, room)
					for _, l := range lines {
						if r.width(f, l) > tw {
							t.Fatalf("%d%%: %q in %d wide, %d lines: the line %q is %d wide", pct, title, tw, room, l, r.width(f, l))
						}
					}
					if len(lines) > room {
						t.Fatalf("%d%%: %q in %d wide has %d lines of %d", pct, title, tw, len(lines), room)
					}
				}
			}
		}
	}
}

// Point 4: the warning chip's words are in the page's tiny face at every text size (as on the rain map), never
// smaller; at 150% not smaller than at 100%. A label that does not fit is cut.
func TestFixWarningChipWordsAreTiny(t *testing.T) {
	var h100 int
	for _, pct := range []int{100, 125, 150} {
		wxSetup(t, "de", pct, true)
		s := wxScenes()["storm-warning"]
		img, r, a := wxPage(s)
		// The label of the forecast ("Severe Thunderstorm Warning") is whole in no size down to the least: it is
		// cut, in the tiny face.
		room := r.pageChipRoom(a.Column.Dx(), 1)
		if f := r.pageChipFace(room, s.alerts.Here[0].Event); !sameFace(f, r.tiny) || r.width(r.pageScaled(r.tiny, pageChipLeast), s.alerts.Here[0].Event) <= room {
			t.Fatalf("%d%%: the chips' face for a label that does not fit is not the tiny one", pct)
		}
		// A label that is whole at the least and not at 100% is set in a smaller face, for all the chips; one
		// pixel less room and it is cut in the tiny face.
		word := "Sturmwarnung"
		fit := r.width(r.pageScaled(r.tiny, pageChipLeast), word)
		if r.width(r.tiny, word) <= fit {
			t.Fatalf("%d%%: the tiny face is not wider than its least: %d, %d", pct, r.width(r.tiny, word), fit)
		}
		if f := r.pageChipFace(fit, word, "Frost"); sameFace(f, r.tiny) || r.width(f, word) > fit {
			t.Errorf("%d%%: a label that is whole at the least is not set in a smaller face", pct)
		}
		if f := r.pageChipFace(fit-1, word, "Frost"); !sameFace(f, r.tiny) {
			t.Errorf("%d%%: a label that is whole at no size down to the least is not set in the tiny face", pct)
		}
		c0 := s.alerts.Here[0].Color
		box := boxOf(img, a.Column, c0, 4)
		if box.Empty() {
			t.Fatalf("%d%%: no chip", pct)
		}
		ink := pageChipInks(c0, pageInks(false), false).Ink
		got := boxOf(img, box.Inset(r.s(4)), ink, 70)
		cap := capHeight(r.tiny)
		if got.Dy() < cap-1 || got.Dy() > cap+r.tiny.Metrics().Descent.Ceil()+2 {
			t.Errorf("%d%%: the chip's words are %d high, the tiny face's capitals %d", pct, got.Dy(), cap)
		}
		if pct == 100 {
			h100 = got.Dy()
		} else if got.Dy() < h100 {
			t.Errorf("%d%%: the chip's words are %d high, at 100%% %d", pct, got.Dy(), h100)
		}
	}
}

// The real case of the rain map: at 100% in German the column's first chip is "Sturmwarnung", whole, in the
// largest whole percent of the tiny face in which it is (not under the least), and the other chips are in it too.
func TestFixRadarChipShowsSturmwarnungWhole(t *testing.T) {
	radarCase{100, "de", false, true}.use(t)
	_, r := radarDraw(radarScene(radarFrames(2, show8Wide, show8High, nil), false, radarWarnings()))
	r.alertMu.Lock()
	rects := append([]image.Rectangle(nil), r.pillsAt...)
	r.alertMu.Unlock()
	if len(rects) != 3 {
		t.Fatalf("%d chips on the rain map, want 3", len(rects))
	}
	room := r.pageChipRoom(rects[0].Dx(), 0)
	word := radarWarnings().Here[0].Event
	if r.width(r.tiny, word) <= room {
		t.Fatalf("the word fits in the tiny face (%d in %d): the case is not the real one", r.width(r.tiny, word), room)
	}
	best := 0
	for pct := 99; pct >= pageChipLeast; pct-- {
		if r.width(r.pageScaled(r.tiny, pct), word) <= room {
			best = pct
			break
		}
	}
	if best == 0 {
		t.Fatalf("%q does not fit in %d at %d%% either", word, room, pageChipLeast)
	}
	f := r.pageChipFace(room, word, "Starkregen", "Frost")
	if w := r.width(f, word); w > room {
		t.Errorf("%q is %d wide in the chip's face, the room %d: it is cut", word, w, room)
	}
	if want := r.width(r.pageScaled(r.tiny, best), word); r.width(f, word) != want {
		t.Errorf("the chip's face is not the largest in which the word is whole (%d%%)", best)
	}
	t.Logf("%q is whole at %d%% of the tiny face (room %d)", word, best, room)
}

// Point 5: a word of the column that cannot be broken ("Thunderstorm") is made smaller down to 60% before it is
// cut: where it fits at 60% it is whole, in the smallest face that is needed.
func TestFixColumnWordShrinksToSixtyPercentBeforeItIsCut(t *testing.T) {
	wxSetup(t, "en", 150, true)
	_, r, a := wxPage(wxScenes()["storm-warning"])
	word := "Thunderstorm"
	face := func(pct int) int { return r.width(r.pageFaceAt(false, 27, pct), word) }
	if face(60) >= face(70) {
		t.Fatalf("the faces at 60%% and 70%% are %d and %d wide", face(60), face(70))
	}
	w := face(60) // just fits at 60%, in no larger face
	f := r.pageWordsFace(false, 27, word, w, 2)
	if r.width(f, word) > w {
		t.Errorf("the word is %d wide in a column of %d: it was cut before 60%%", r.width(f, word), w)
	}
	if r.width(f, word) != face(60) {
		t.Errorf("the word is %d wide, at 60%% %d", r.width(f, word), face(60))
	}
	// Where it fits in no size it is cut, in the smallest.
	f = r.pageWordsFace(false, 27, word, face(60)-1, 2)
	if r.width(f, word) != face(60) {
		t.Errorf("the word that fits in no size is %d wide, the smallest face's %d", r.width(f, word), face(60))
	}
	// On the page: the column's word is not cut at 150% where it fits at 60%.
	if col := a.Column.Dx(); face(60) <= col && r.width(r.pageWordsFace(false, 27, word, col, 2), word) > col {
		t.Errorf("the word is wider than the column of %d", col)
	}
}

// Point 6: by night the warning's frame on the rain map is in the night's red, lighter than the ground, and has
// no dark edge: no pixel of the board is darker with the warning than without it.
func TestFixRadarNightWarningFrameDoesNotCoverTheRain(t *testing.T) {
	radarCase{100, "de", true, true}.use(t)
	frames := radarFrames(2, show8Wide, show8High, nil)
	with := home.AlertView{Here: radarWarnings().Here, Near: radarWarnings().Near}
	without := home.AlertView{Here: radarWarnings().Here}
	wimg, r := radarDraw(radarScene(frames, false, with))
	oimg, _ := radarDraw(radarScene(frames, false, without))
	a := pageFrame(r.w, r.h, pageWide, true, 100)
	in := pageInks(true)
	lum := func(c color.RGBA) int { return pageLum(c) / 1000 }
	darker, brighter := 0, 0
	for y := a.Board.Min.Y; y < a.Board.Max.Y; y++ {
		for x := a.Board.Min.X; x < a.Board.Max.X; x++ {
			w, o := wimg.RGBAAt(x, y), oimg.RGBAAt(x, y)
			if lum(w) < lum(o) {
				darker++
			}
			if lum(w) > lum(o) {
				brighter++
			}
		}
	}
	if darker > 0 {
		t.Errorf("%d pixels of the map are darker under the warning's frame", darker)
	}
	if brighter < 200 {
		t.Errorf("the frame is not drawn: %d pixels are lighter", brighter)
	}
	if n := countNear(wimg, a.Board, in.Hot, 12); n < 100 {
		t.Errorf("the frame is not in the night's brightest red: %d pixels of %v", n, in.Hot)
	}
}

// Point 7: the sky of the forecast (rain, snow) is not over the key: the key is put back as the page drew it, in
// every frame of the sky.
func TestFixSkyIsNotOverTheRadarKey(t *testing.T) {
	wxSetup(t, "de", 0, true)
	for _, sky := range []skyFx{fxRain, fxStorm, fxSnow} {
		s := wxScenes()["storm-warning"]
		s.sky = sky
		img, r, _ := wxPage(s)
		key := r.weatherButton()
		kept := image.NewRGBA(img.Rect)
		copy(kept.Pix, img.Pix)
		moved := 0
		for i := 0; i < 60; i++ {
			s.now = s.now.Add(time.Duration(i) * 130 * time.Millisecond)
			copy(img.Pix, kept.Pix)
			r.weatherSkyOver(s)
			for y := key.Min.Y; y < key.Max.Y; y++ {
				for x := key.Min.X; x < key.Max.X; x++ {
					if img.RGBAAt(x, y) != kept.RGBAAt(x, y) {
						t.Fatalf("sky %v frame %d: the key is changed at %d,%d", sky, i, x, y)
					}
				}
			}
			for y := 0; y < r.h && moved == 0; y += 2 {
				for x := 0; x < r.w; x += 2 {
					if img.RGBAAt(x, y) != kept.RGBAAt(x, y) {
						moved++
						break
					}
				}
			}
		}
		if moved == 0 {
			t.Errorf("sky %v: the sky is drawn nowhere: the check measures nothing", sky)
		}
	}
}
