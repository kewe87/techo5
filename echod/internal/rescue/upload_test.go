//go:build linux

package rescue

import (
	"bytes"
	"html"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// picked is a file as a browser sends it.
type picked struct {
	name string
	b    []byte
}

// pick uploads files the way the page's one field does.
func (v *visit) pick(files ...picked) string {
	v.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("token", v.token())
	for _, f := range files {
		p, err := w.CreateFormFile("files", f.name)
		if err != nil {
			v.t.Fatal(err)
		}
		_, _ = p.Write(f.b)
	}
	_ = w.Close()
	_, page := v.do(http.MethodPost, "/upload", w.FormDataContentType(), &b, nil)
	return page
}

func TestUploadInAnyOrder(t *testing.T) {
	g := device(t)
	key := testSigner(t)
	m, sig := key.release(t, "v1.0.20", system(t), newImage)
	manifest, signature := picked{"manifest.json", m}, picked{"manifest.json.sig", sig}
	boot, sys := picked{"boot.img", newImage}, picked{"system.tar.gz", system(t)}
	trusted := releaseKey
	_, othersSig := testSigner(t).release(t, "v1.0.20", nil, newImage)
	releaseKey = trusted
	v := visitor(t, g)
	v.signIn()

	none := []string(nil)
	for _, c := range []struct {
		name  string
		files []picked
		key   string // of the page's sentence
		sum   string // of what waits to be installed
		gone  []string
	}{
		{"as a folder has them", []picked{boot, manifest, signature}, "staged", sum(newImage), none},
		{"the large one last", []picked{manifest, signature, boot}, "staged", sum(newImage), none},
		{"the large one between", []picked{signature, sys, manifest}, "staged", sum(system(t)), none},
		{"names a phone made up", []picked{{"document(3)", newImage}, {"document(1)", sig}, {"document(2).txt", m}}, "staged", sum(newImage), none},
		{"names that are exchanged", []picked{{"manifest.json", sig}, {"manifest.json.sig", m}, boot}, "staged", sum(newImage), none},

		{"nothing", nil, "err_missing", "", []string{partManifest, partSig, partFile}},
		{"a field left empty", []picked{{"", nil}}, "err_missing", "", []string{partManifest, partSig, partFile}},
		{"no manifest", []picked{boot, signature}, "err_missing", "", []string{partManifest}},
		{"no signature", []picked{manifest, boot}, "err_missing", "", []string{partSig}},
		{"no file", []picked{manifest, signature}, "err_missing", "", []string{partFile}},
		{"the file alone", []picked{sys}, "err_missing", "", []string{partManifest, partSig}},

		{"both files", []picked{manifest, signature, boot, sys}, "err_twice", "", none},
		{"both files first", []picked{boot, sys, manifest, signature}, "err_twice", "", none},
		{"two manifests", []picked{manifest, manifest, signature, boot}, "err_twice", "", none},
		{"another's signature, the file first", []picked{boot, manifest, {"manifest.json.sig", othersSig}}, "err_manifest", "", none},
		{"another's signature, the file last", []picked{manifest, {"manifest.json.sig", othersSig}, boot}, "err_manifest", "", none},
		{"another file, first", []picked{{"boot.img", oldImage}, manifest, signature}, "err_file", "", none},
		{"another file, last", []picked{manifest, signature, {"boot.img", oldImage}}, "err_file", "", none},
		{"a manifest without end", []picked{{"manifest.json", append([]byte("{"), make([]byte, maxManifest)...)}, signature, boot}, "err_upload", "", none},
		{"a signature that is none", []picked{manifest, {"manifest.json.sig", []byte("no")}, boot}, "err_manifest", "", none},
	} {
		page := v.pick(c.files...)
		if !strings.Contains(page, html.EscapeString(say(en, c.key))) {
			t.Errorf("%s: the page does not say %q; log %s", c.name, c.key, v.out)
		}
		for _, kind := range []string{partManifest, partSig, partFile} {
			want := false
			for _, k := range c.gone {
				want = want || k == kind
			}
			if strings.Contains(page, "<li>"+say(en, kind)+"</li>") != want {
				t.Errorf("%s: %s said to be missing: %v", c.name, kind, !want)
			}
		}
		got := ""
		if v.s.staged != nil {
			got = v.s.staged.Sum
		}
		if got != c.sum {
			t.Errorf("%s: %q waits to be installed, want %q", c.name, got, c.sum)
		}
		if left := exists(filepath.Join(g.p.Store, stageName)); left != (c.sum != "") {
			t.Errorf("%s: a file is left: %v", c.name, left)
		}
		if inRecovery(t, g.p) != sum(oldImage) {
			t.Fatalf("%s: it was installed", c.name)
		}
	}
}

// Without a store only a boot image can be held, and no more of a file than one can have.
func TestHoldWithoutAStore(t *testing.T) {
	g := setup{noStore: true}.device(t)
	if g.holds() != maxImage {
		t.Errorf("it holds up to %d bytes", g.holds())
	}
	h, err := g.hold(bytes.NewReader(make([]byte, 5000)), 1000)
	if err != nil || h.size != 1001 {
		t.Errorf("of 5000 bytes, 1000 allowed, it took %d: %v", h.size, err)
	}
	g.Unstage(h.file)
}
