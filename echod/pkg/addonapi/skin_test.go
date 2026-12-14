package addonapi

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"
)

// An add-on's tests hold its pack to ValidSkinPack, which checks it as the device does.
func TestValidSkinPack(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(img, img.Rect, image.NewUniform(color.RGBA{0x14, 0x24, 0x33, 0xff}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pack := `{"skin": 1, "id": "harbor", "name": "Harbor",
		"colors": {"ground": "#0f1c26", "accent": "#e0b45c", "text": "#eef3f6", "dim": "#a9b8c4", "rules": "#2c4152"},
		"background": {"kind": "image", "image": "water.png"}}`
	files := map[string][]byte{"water.png": b.Bytes()}
	if _, err := ValidSkinPack([]byte(pack), files); err != nil {
		t.Fatal(err)
	}
	pale := strings.Replace(pack, `"dim": "#a9b8c4"`, `"dim": "#3a4a58"`, 1)
	if _, err := ValidSkinPack([]byte(pale), files); err == nil || !strings.Contains(err.Error(), "#3a4a58") {
		t.Errorf("dim words too dark on the water: %v", err)
	}
	if _, err := ValidSkinPack([]byte(pack), map[string][]byte{"Water.png": b.Bytes()}); err == nil {
		t.Error("a file named with a capital was taken")
	}
}

// The "pages" part, the layout of the device's pages, is the built-in skins' own: an add-on's pack with it is
// refused, before it goes to the device, with a reason that names the part.
func TestSkinPackPagesPartIsRefused(t *testing.T) {
	pack := `{"skin": 1, "id": "harbor", "name": "Harbor",
		"colors": {"ground": "#0f1c26", "accent": "#e0b45c", "text": "#eef3f6", "dim": "#a9b8c4", "rules": "#2c4152"},
		"pages": {"layout": "command"}}`
	_, err := ValidSkinPack([]byte(pack), nil)
	if err == nil || !strings.Contains(err.Error(), `"pages"`) || !strings.Contains(err.Error(), "not open to add-ons") {
		t.Errorf("ValidSkinPack with a pages part: %v", err)
	}
	var c Client
	if _, err := c.SetSkinPack(context.Background(), []byte(pack)); err == nil || !strings.Contains(err.Error(), `"pages"`) {
		t.Errorf("SetSkinPack with a pages part: %v", err)
	}
	// Without it the same pack is taken, and a word that only has "pages" in it is not the part.
	plain := strings.Replace(pack, `"pages": {"layout": "command"}`, `"name_note": "pages"`, 1)
	if err := skinPackPagesRefused([]byte(plain)); err != nil {
		t.Errorf("a pack without the part: %v", err)
	}
	if err := skinPackPagesRefused([]byte(`not json`)); err != nil {
		t.Errorf("not JSON is Parse's to say: %v", err)
	}
}

// pngSized is a flat PNG w by h, 16 bits a channel when deep.
func pngSized(t *testing.T, w, h int, deep bool) []byte {
	t.Helper()
	var img image.Image = image.NewNRGBA(image.Rect(0, 0, w, h))
	if deep {
		img = image.NewNRGBA64(image.Rect(0, 0, w, h))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A 16-bit PNG counts eight bytes a pixel, as it decodes, and a pack's pictures together are held to
// MaxSkinBudget by ValidSkinPack as the device holds them, so a pack that passes an add-on's test is
// not refused for its size on the device.
func TestSkinFileCostAndBudget(t *testing.T) {
	flat, deep := pngSized(t, 1920, 1200, false), pngSized(t, 1920, 1200, true)
	if c, err := SkinFileCost("a.png", flat); err != nil || c != 1920*1200*4 {
		t.Errorf("an 8-bit picture costs %d (%v), want %d", c, err, 1920*1200*4)
	}
	if c, err := SkinFileCost("a.png", deep); err != nil || c != 1920*1200*8 {
		t.Errorf("a 16-bit picture costs %d (%v), want %d", c, err, 1920*1200*8)
	}
	pack := []byte(`{"skin": 1, "id": "big", "name": "Big",
		"colors": {"ground": "#101418", "accent": "#7fb2ff", "text": "#f2f4f8", "dim": "#aab2c0", "rules": "#3a4250"},
		"background": {"kind": "image", "image": "a.png"}}`)
	if _, err := ValidSkinPack(pack, map[string][]byte{"a.png": flat}); err != nil {
		t.Fatalf("one 8-bit picture within the budget refused: %v", err)
	}
	for what, files := range map[string]map[string][]byte{
		"a 16-bit picture past the budget": {"a.png": deep},
		"two pictures past the budget":     {"a.png": flat, "b.png": flat},
	} {
		_, err := ValidSkinPack(pack, files)
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeTooLarge {
			t.Errorf("%s: %v, want %s", what, err, CodeTooLarge)
		}
	}
}
