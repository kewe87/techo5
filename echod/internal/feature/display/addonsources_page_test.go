//go:build !dot && !spot

package display

import (
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/camera"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

func askedFor(name, address string) addons.Asked {
	return addons.Asked{Source: addons.Source{ID: "0011223344556677", Name: name, Address: address,
		Key: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))}, Addons: 3}
}

// sourcesBench is a display with the page up and nothing real behind it.
type sourcesBench struct {
	*Display
	t       *testing.T
	found   addons.Asked
	lookErr error
	looked  atomic.Value // what was looked up last
	trusted atomic.Int32
}

func newSourcesBench(t *testing.T) *sourcesBench {
	t.Helper()
	useConfig(t, filepath.Join(t.TempDir(), "state.json"))
	b := &sourcesBench{Display: &Display{poke: make(chan struct{}, 1)}, t: t, found: askedFor("Some One", "github.com/someone/addons")}
	b.r = newRenderer(image.NewRGBA(image.Rect(0, 0, showWide, showHigh)))
	sup, cam, list, look, trust, settle := sourcesSupported, sourceCamera, sourceList, sourceLook, sourceTrust, sourceAskSettle
	t.Cleanup(func() {
		b.closeSources(false)
		sourcesSupported, sourceCamera, sourceList, sourceLook, sourceTrust, sourceAskSettle = sup, cam, list, look, trust, settle
	})
	sourcesSupported = func() bool { return true }
	sourceCamera = func() bool { return true }
	sourceList = func() []addons.SourceState { return nil }
	sourceLook = func(_ context.Context, text string) (addons.Asked, error) {
		b.looked.Store(text)
		return b.found, b.lookErr
	}
	sourceTrust = func(context.Context, addons.Asked) error { b.trusted.Add(1); return nil }
	sourceAskSettle = 0
	b.openSources()
	return b
}

func (b *sourcesBench) step() sourcesStep {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sources == nil {
		return -1
	}
	return b.sources.step
}

func (b *sourcesBench) wait(step sourcesStep) {
	b.t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if b.step() == step {
			return
		}
	}
	b.t.Fatalf("the page is at step %d, not %d", b.step(), step)
}

// press taps the button of that act on the step shown.
func (b *sourcesBench) press(act string) {
	b.t.Helper()
	for _, x := range b.r.sourcesButtons(b.step(), sourceCamera(), false) {
		if x.act == act {
			c := x.at.Min.Add(x.at.Size().Div(2))
			b.sourcesTap(c.X, c.Y)
			return
		}
	}
	b.t.Fatalf("no %s button at step %d", act, b.step())
}

// A QR code held up to the camera is looked up, the question comes, and only the yes trusts it.
func TestASourceIsAddedFromItsQRCode(t *testing.T) {
	cam := standInCamera(t)
	acquire, listen, read, empty, picture := qrScanAcquire, qrScanListen, qrRead, qrEmpty, qrPicture
	t.Cleanup(func() {
		qrScanAcquire, qrScanListen, qrRead, qrEmpty, qrPicture = acquire, listen, read, empty, picture
	})
	qrScanAcquire, qrScanListen = camTestAcquire, camTestListen
	const link = "https://github.com/someone/addons#techo5-addons=00112233445566778899aabbccddeeff"
	qrRead = func(image.Image) (string, bool) { return link, true }
	qrEmpty = func(*camera.Frame) bool { return false }
	qrPicture = func(*camera.Frame) *image.RGBA { return image.NewRGBA(image.Rect(0, 0, 8, 8)) }

	b := newSourcesBench(t)
	b.press("scan")
	cam.send(t, &camera.Frame{})
	b.wait(sourcesAsking)
	cam.waitReleased(t)
	if got := b.looked.Load(); got != link {
		t.Errorf("looked up %v", got)
	}
	if b.trusted.Load() != 0 {
		t.Fatal("trusted without the question")
	}
	b.press("trust")
	b.wait(sourcesShown)
	if b.trusted.Load() != 1 {
		t.Errorf("trusted %d times", b.trusted.Load())
	}
	if v := b.sourcesView(time.Now()); v.bad || !strings.Contains(v.said, "Some One") {
		t.Errorf("afterwards the page says %q", v.said)
	}
}

func TestASourceIsAddedByTyping(t *testing.T) {
	b := newSourcesBench(t)
	b.press("type")
	for _, k := range []string{"a", "x", "backspace", "/", "b", "join"} {
		b.sourcesKey(k)
	}
	b.wait(sourcesAsking)
	if got := b.looked.Load(); got != "github.com/a/b" {
		t.Errorf("looked up %v", got)
	}
	b.press("cancel")
	b.wait(sourcesShown)
	if b.trusted.Load() != 0 {
		t.Error("Cancel trusted it")
	}
	b.press("back")
	if b.sourcesUp() || !b.sheetUp() {
		t.Error("Back did not go back to the settings")
	}
}

// A finger that was on its way when the question came up is not a yes.
func TestTheSourceQuestionSettlesFirst(t *testing.T) {
	b := newSourcesBench(t)
	sourceAskSettle = time.Hour
	b.lookSourceUp(b.sources, "x")
	b.wait(sourcesAsking)
	b.press("trust")
	if b.step() != sourcesAsking || b.trusted.Load() != 0 {
		t.Error("a tap as the question came up was taken as the yes")
	}
}

func TestASourceThatFailsIsSaid(t *testing.T) {
	b := newSourcesBench(t)
	b.lookErr = addons.ErrNoSource
	b.lookSourceUp(b.sources, "x")
	b.wait(sourcesShown)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && b.sourcesView(time.Now()).said == ""; {
		time.Sleep(2 * time.Millisecond)
	}
	if v := b.sourcesView(time.Now()); !v.bad || v.said != tr("addonsrc_err_none") {
		t.Errorf("the page says %q", v.said)
	}
}

// What is still under way when Cancel is pressed asks nothing later.
func TestACanceledLookAsksNothing(t *testing.T) {
	b := newSourcesBench(t)
	ended := make(chan struct{})
	sourceLook = func(ctx context.Context, _ string) (addons.Asked, error) {
		defer close(ended)
		<-ctx.Done()
		return b.found, nil
	}
	b.lookSourceUp(b.sources, "x")
	b.wait(sourcesBusy)
	b.press("cancel")
	<-ended
	time.Sleep(20 * time.Millisecond)
	if b.step() != sourcesShown {
		t.Error("a canceled look still asked")
	}
}

func TestTheSourcesPageClosesLeftAlone(t *testing.T) {
	b := newSourcesBench(t)
	if b.sourcesView(time.Now().Add(sourcesPageFor-time.Second)) == nil {
		t.Error("closed early")
	}
	if b.sourcesView(time.Now().Add(sourcesPageFor+time.Minute)) != nil || b.sourcesUp() {
		t.Error("still up")
	}
}

// The words of every step keep clear of the buttons in every language, at the longest a source can make
// them; with SHOW_PREVIEW set the English and German pages are written out.
func TestTheSourcesPageFits(t *testing.T) {
	previewFont(t)
	newSourcesBench(t)
	dir := os.Getenv("SHOW_PREVIEW")
	long := askedFor(strings.Repeat("Wm", 20), "raw.example-of-a-long-host.com/"+strings.Repeat("folder/", 30))
	long.KeyChanged = true
	checked := askedFor("Kitchen add-ons", "github.com/someone/techo5-addons")
	checked.Checked = true
	own := addons.SourceState{Source: addons.Source{Name: "TECHO5", Address: "github.com/HuskerMinion/techo5", BuiltIn: true}, Have: true, Addons: 9}
	two := []addons.SourceState{own, {Source: checked.Source, Have: true, Addons: 3}}
	full := []addons.SourceState{own}
	for range 7 {
		full = append(full, addons.SourceState{Source: long.Source, OtherKey: true, Problem: "x"})
	}
	pages := map[string]sourcesView{
		"list":   {list: two, camera: true},
		"full":   {list: full, camera: true},
		"typing": {sourcesPage: sourcesPage{step: sourcesTyping, text: "github.com/someone/techo5-addons"}},
		"busy":   {sourcesPage: sourcesPage{step: sourcesBusy}},
		"ask":    {sourcesPage: sourcesPage{step: sourcesAsking, asked: checked}},
		"long":   {sourcesPage: sourcesPage{step: sourcesAsking, asked: long}},
	}
	for _, lang := range []string{"", "ca", "ca-valencia", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		for _, panel := range []image.Point{{X: showWide, Y: showHigh}, {X: show8Wide, Y: show8High}} {
			for name, v := range pages {
				img := image.NewRGBA(image.Rectangle{Max: panel})
				r := newRenderer(img)
				r.draw(scene{now: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC), phase: "idle", sources: &v})
				if v.step != sourcesTyping {
					foot := r.sourcesButtons(v.step, v.camera, v.asked.KeyChanged)[0].at.Min.Y
					if y := newRenderer(image.NewRGBA(img.Bounds())).sourcesPageDraw(scene{sources: &v}); y > foot {
						t.Errorf("%s %s on %v: the words end at %d, under the buttons at %d", name, lang, panel, y, foot)
					}
				}
				if dir != "" && (lang == "" || lang == "de") {
					out, err := os.Create(filepath.Join(dir, fmt.Sprintf("sources-%s-%s%d.png", name, lang, panel.X)))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(out, img); err != nil {
						t.Fatal(err)
					}
					_ = out.Close()
				}
			}
		}
	}
}

// sampleAddons are add-ons as a source offers them: one to install, one that is, and one not for this device.
func sampleAddons(source addons.Source) []addons.Listing {
	one := func(id, name, summary string) addons.Listing {
		return addons.Listing{
			Addon:   catalog.Addon{ID: id, Name: name, Author: "Some One", Summary: summary},
			Version: catalog.Version{Version: "1.2.0", MemoryMB: 24, DiskMB: 12, Capabilities: []string{addonapi.CapMicListen, addonapi.CapHARead}},
			Runs:    true, Source: source, Shown: "as listed",
		}
	}
	a := one("lamp-look", "Lamp look", "A calm face of light for the voice screen, in the colors of the lamps that are on.")
	b := one("weather-more", "More weather", "A second forecast.")
	b.Installed = true
	c := one("big", "Big one", "Needs more memory than most have.")
	c.Runs, c.Why = false, "it needs more memory"
	return []addons.Listing{a, b, c}
}

// addonsBench is a page with one source of the sample's add-ons, drawn anew for every tap.
func addonsBench(t *testing.T) (*sourcesBench, func(id string), *[]addons.Listing) {
	t.Helper()
	previewFont(t)
	b := newSourcesBench(t)
	b.r = newRenderer(image.NewRGBA(image.Rect(0, 0, show8Wide, show8High)))
	src := addons.Source{ID: "some", Name: "Some One", Address: "github.com/some/addons"}
	oldList, oldAddons, oldInstall, oldBusy := sourceList, sourceAddons, sourceInstall, sourceInstalling
	t.Cleanup(func() {
		sourceList, sourceAddons, sourceInstall, sourceInstalling = oldList, oldAddons, oldInstall, oldBusy
	})
	sourceList = func() []addons.SourceState { return []addons.SourceState{{Source: src, Have: true, Addons: 3}} }
	sourceAddons = func(string) []addons.Listing { return sampleAddons(src) }
	sourceInstalling = func() string { return "Downloading" }
	got := &[]addons.Listing{}
	var mu sync.Mutex
	sourceInstall = func(l addons.Listing) error {
		mu.Lock()
		defer mu.Unlock()
		*got = append(*got, l)
		return nil
	}
	tap := func(id string) {
		t.Helper()
		b.r.sourcesPageDraw(scene{sources: b.sourcesView(time.Now())})
		for _, h := range b.r.srcHits {
			if h.id == id {
				c := h.at.Min.Add(h.at.Size().Div(2))
				b.sourcesTap(c.X, c.Y)
				return
			}
		}
		t.Fatalf("%q is not on the page: %v", id, b.r.srcHits)
	}
	return b, tap, got
}

func TestAnAddonIsInstalledFromItsSource(t *testing.T) {
	b, tap, got := addonsBench(t)
	tap("some")
	b.wait(sourcesAddons)
	tap("lamp-look")
	b.wait(sourcesAddon)
	b.press("install")
	if v := b.sourcesView(time.Now()); len(*got) != 0 || !v.bad || v.said == "" {
		t.Fatalf("without the box: installed %d, says %q", len(*got), v.said)
	}
	b.r.sourcesPageDraw(scene{sources: b.sourcesView(time.Now())})
	b.sources.scroll = b.r.sourcesScrollMax()
	tap(sourcesBox)
	b.press("install")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && !b.sourcesView(time.Now()).addon.Installed; {
		time.Sleep(2 * time.Millisecond)
	}
	v := b.sourcesView(time.Now())
	if !v.addon.Installed || v.bad || len(*got) != 1 || (*got)[0].Shown != "as listed" {
		t.Fatalf("with the box: installed %v, %q", *got, v.said)
	}
	b.press("install")
	if len(*got) != 1 {
		t.Error("installed twice")
	}
	b.press("addons")
	b.press("sources")
	if b.step() != sourcesShown {
		t.Error("Back twice is not at the sources")
	}
}

// The box is nowhere to be ticked where nothing can be installed, and it is unticked when an add-on is opened.
func TestTheBoxIsOnlyWhereItCounts(t *testing.T) {
	b, tap, got := addonsBench(t)
	tap("some")
	for _, id := range []string{"weather-more", "big"} {
		tap(id)
		b.r.sourcesPageDraw(scene{sources: b.sourcesView(time.Now())})
		b.sources.scroll = b.r.sourcesScrollMax()
		b.r.sourcesPageDraw(scene{sources: b.sourcesView(time.Now())})
		if len(b.r.srcHits) != 0 {
			t.Errorf("%s has a box", id)
		}
		b.press("install")
		b.press("addons")
	}
	tap("lamp-look")
	b.sources.agreed = true
	b.press("addons")
	tap("lamp-look")
	if b.sources.agreed || len(*got) != 0 {
		t.Error("the box stayed ticked")
	}
}

// Where the page does not fit the screen, the box is come to by scrolling past the warning; and in every
// language the pages draw, the box is reachable and the list of add-ons too.
func TestTheBoxIsReachedInEveryLanguage(t *testing.T) {
	b, _, _ := addonsBench(t)
	dir := os.Getenv("SHOW_PREVIEW")
	src := addons.Source{ID: "some", Name: "Some One", Address: "github.com/some/addons"}
	list := sampleAddons(src)
	for _, lang := range []string{"", "ca", "ca-valencia", "de", "es", "fr", "gl", "it", "ja", "nl", "pl", "ro", "tr"} {
		if err := config.Set().Screen().Language(lang); err != nil {
			t.Fatal(err)
		}
		for _, panel := range []image.Point{{X: showWide, Y: showHigh}, {X: show8Wide, Y: show8High}, {X: show8High, Y: show8Wide}} {
			img := image.NewRGBA(image.Rectangle{Max: panel})
			r := newRenderer(img)
			out := func(name string, v sourcesView) {
				r.draw(scene{now: time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC), phase: "idle", sources: &v})
				if dir == "" || lang != "de" {
					return
				}
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("addons-%s-%d.png", name, panel.X)))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
			}
			p := sourcesPage{step: sourcesAddons, source: addons.SourceState{Source: src, Have: true, Addons: 3}}
			out("list", sourcesView{sourcesPage: p, addons: list})
			if len(r.srcHits) != 3 {
				t.Errorf("%s %v: %d add-ons listed", lang, panel, len(r.srcHits))
			}
			p.step, p.addon = sourcesAddon, list[0]
			out("one", sourcesView{sourcesPage: p})
			p.scroll, p.agreed = r.sourcesScrollMax(), true
			out("box", sourcesView{sourcesPage: p})
			if len(r.srcHits) != 1 || r.srcHits[0].at.Dy() < r.s(26) {
				t.Errorf("%s %v: the box is not there to tick: %v", lang, panel, r.srcHits)
			}
			p.installing, p.scroll = true, 0
			out("busy", sourcesView{sourcesPage: p, busy: "Lade lamp-look 1.2.0 herunter: 40%"})
		}
	}
	_ = b
}
