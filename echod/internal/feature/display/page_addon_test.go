//go:build !dot && !spot

package display

import (
	"image"
	"os"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/voice"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/touch"
)

// addonKind is an add-on's page put up in answer, as the dock's tests play a talk with one.
var addonKind = dockKind{"addon:meals", "turn on the light", func(h *dockFrames) {
	h.voice(voice.State{Phase: "thinking", Heard: h.heard})
	addonSink{h.d}.Open("meals")
}, func(s scene) bool { return s.addonPage != nil && s.addonPage.id == "meals" }, func(d *Display) bool { return d.addon.page == "meals" }}

// addonFrames are frames of a display that has the sample add-ons. The add-on's page is forgotten by the
// real clock, so the test's starts there.
func addonFrames(t *testing.T) (*dockFrames, *fakeHost) {
	t.Helper()
	host := sampleHost(t, cookingPage())
	useHost(t, host)
	h := newDockFrames(t, "jarvis", true)
	h.now = time.Now()
	return h, host
}

// A page an add-on puts up in answer is the dock's, as the forecast is: staged behind the ring, docked to
// with the sound of the answer, and alone once the talk is over.
func TestDockTakesAnAddonsPage(t *testing.T) {
	h, _ := addonFrames(t)
	h.talk(addonKind)
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Done."})
	h.run(150, frameDt, func(s scene) {
		if !addonKind.shown(s) || s.turnOver || s.eq != nil {
			t.Fatalf("after the talk: page %v, the turn over it %v, the turn's own page %v", addonKind.shown(s), s.turnOver, s.eq != nil)
		}
	})
	if h.state() != dockStanding {
		t.Errorf("%s, want standing", h.state())
	}

	// The next talk has the screen, and the page is there again after it: it is the add-on's to close.
	h.run(300, frameDt, nil)
	h.voice(voice.State{Phase: "listening"})
	h.run(60, frameDt, nil)
	if addonKind.shown(h.s) || h.s.turnOver {
		t.Errorf("a new talk: the page is up %v, the turn over it %v", addonKind.shown(h.s), h.s.turnOver)
	}
	h.voice(voice.State{Phase: "idle"})
	h.run(150, frameDt, nil)
	if !addonKind.shown(h.s) {
		t.Error("the page did not come back after the talk")
	}

	// The add-on puts it away: nothing is left of it.
	addonSink{h.d}.Close("meals")
	h.run(5, frameDt, nil)
	if addonKind.shown(h.s) || h.state() != dockNone {
		t.Errorf("closed: page %v, machine %s", addonKind.shown(h.s), h.state())
	}
}

// Until the ring is in its corner the page behind it takes no finger, and none reaches the clock under it.
func TestDockAddonsPageUnseenTakesNoFinger(t *testing.T) {
	h, _ := addonFrames(t)
	h.voice(voice.State{Phase: "listening"})
	h.run(10, frameDt, nil)
	addonKind.ask(h)
	h.run(5, frameDt, nil)
	h.d.mu.Lock()
	idle := h.d.pageIdleLocked()
	h.d.mu.Unlock()
	if !h.d.dockNoTouch() || idle {
		t.Errorf("behind the ring: no-touch %v, idle %v", h.d.dockNoTouch(), idle)
	}
	h.voice(voice.State{Phase: "replying", Heard: h.heard, Reply: "Done.", Audio: true})
	h.run(100, frameDt, nil)
	h.d.mu.Lock()
	idle = h.d.pageIdleLocked()
	h.d.mu.Unlock()
	if h.state() != dockDocked || h.d.dockNoTouch() || !idle {
		t.Errorf("%s: no-touch %v, idle %v", h.state(), h.d.dockNoTouch(), idle)
	}
}

// A page of the display's own that the answer asked for is the dock's before an add-on's, and a page that
// has the whole screen, or was opened by hand, is not the dock's.
func TestDockLeavesOtherPagesOfAddons(t *testing.T) {
	h, _ := addonFrames(t)
	h.voice(voice.State{Phase: "listening"})
	h.run(5, frameDt, nil)
	dockKinds[0].ask(h)
	addonSink{h.d}.Open("meals")
	if k := h.d.dock.answer.kind; k != "weather" {
		t.Errorf("the forecast was asked for, and the dock has %q", k)
	}

	h, host := addonFrames(t)
	host.tiles[0].Full = true
	forgetTiles()
	h.voice(voice.State{Phase: "listening"})
	h.run(5, frameDt, nil)
	addonKind.ask(h)
	if h.d.dock.answer.kind != "" || h.d.addon.framed {
		t.Errorf("a whole-screen page: the dock has %q, framed %v", h.d.dock.answer.kind, h.d.addon.framed)
	}

	h, _ = addonFrames(t)
	h.d.openAddon("meals", "Meals")
	if h.d.dock.answer.kind != "" || h.d.addon.framed {
		t.Errorf("opened by hand: the dock has %q, framed %v", h.d.dock.answer.kind, h.d.addon.framed)
	}
}

// In the layout "command" the page is in the pages' frame: nothing of it is in the ring's field, the ring
// rests there, and its parts take their taps where they are drawn.
func TestAddonPageInThePagesFrame(t *testing.T) {
	useCommand(t)
	host := sampleHost(t, cookingPage())
	useHost(t, host)
	v := addonPageOf(host, "meals")
	v.framed = true
	now := time.Date(2026, 12, 15, 18, 7, 0, 0, time.Local)
	img, r := addonFrame(t, os.Getenv("SHOW_PREVIEW"), "addon-framed", 1280, 800, scene{now: now, phase: "idle", addonPage: v})

	field := ringFieldFor(1280, 800)
	if r.restSeenAt() != field {
		t.Errorf("the ring at rest is at %v, want %v", r.restSeenAt(), field)
	}
	at := r.addon.pageAt
	if at.id != "meals" || at.lay == nil || at.close.Empty() || at.close.Overlaps(field) {
		t.Fatalf("the page's parts: %+v", at)
	}
	_, _, content := r.addonFrameRooms()
	if content.Overlaps(field) {
		t.Errorf("the content %v is in the ring's field %v", content, field)
	}
	d := &Display{poke: make(chan struct{}, 1), on: true, r: r}
	d.addon.page, d.addon.name = "meals", "Meals"
	c := at.close.Min.Add(image.Pt(at.close.Dx()/2, at.close.Dy()/2))
	d.addonGesture(touch.Gesture{Kind: touch.Tap, X: c.X, Y: c.Y})
	if d.addon.page != "" {
		t.Error("the way out did not close the page")
	}

	// The ring beside it listens to a tap, and the page stays.
	started, was := 0, ringStartListening
	ringStartListening = func() { started++ }
	t.Cleanup(func() { ringStartListening = was })
	d.addon.page = "meals"
	d.gesture(touch.Gesture{Kind: touch.Tap, X: (field.Min.X + field.Max.X) / 2, Y: (field.Min.Y + field.Max.Y) / 2})
	if started != 1 || d.addon.page != "meals" {
		t.Errorf("a tap on the ring: %d listenings, page %q", started, d.addon.page)
	}

	// Opened by hand it has its name bar, as ever.
	v.framed = false
	plain, _ := addonFrame(t, "", "", 1280, 800, scene{now: now, phase: "idle", addonPage: v})
	if string(plain.Pix) == string(img.Pix) {
		t.Error("the frame changed nothing")
	}
}

// The same talk with every frame drawn, in the layout "command": the canvas has the add-on's page for the
// compositor, and the ring at rest is the cores' once the talk is over.
func TestDockComposesAnAddonsPage(t *testing.T) {
	h := newCommandFrames(t)
	useHost(t, sampleHost(t, cookingPage()))
	h.now = time.Now()
	h.talkC(addonKind)
	if r := h.d.r; r.addon.pageAt.id != "meals" {
		t.Fatalf("docked: the page drawn is %q", r.addon.pageAt.id)
	}
	h.voice(voice.State{Phase: "idle", Heard: h.heard, Reply: "Done."})
	h.runCompose(150, frameDt)
	if h.state() != dockStanding {
		t.Fatalf("%s, want standing", h.state())
	}
	if f := ringFieldFor(h.d.r.w, h.d.r.h); h.d.r.restSeenAt() != f {
		t.Errorf("the ring rests at %v, want %v", h.d.r.restSeenAt(), f)
	}
	if h.d.r.addon.pageAt.id != "meals" {
		t.Error("the page standing takes no finger")
	}
}
