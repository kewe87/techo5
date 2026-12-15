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
	"sync/atomic"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/camera"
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
	config.Use(filepath.Join(t.TempDir(), "state.json"))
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
