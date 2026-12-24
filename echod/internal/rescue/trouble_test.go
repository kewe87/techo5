//go:build linux

package rescue

import (
	"bytes"
	"context"
	"errors"
	"go/build"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// The time is asked for on every network, whatever the device's own clock says: without power it stands still,
// and then it is wrong by days or months and not by fifty years.
func TestTimeIsAskedForOnEveryNetwork(t *testing.T) {
	home := Network{"Example Home", sampleKey(1)}
	c, a, _ := wifiDevice(t, home)
	s := NewServer(c.Guard, c, a, c.Log, sampleKey(0), ReasonTries)
	a.add(home)
	start(t, c)
	waitFor(t, "the question", func() bool { return a.called("ntpd -n -q -p pool.ntp.org") })
	// Once is enough until there is another network.
	if err := s.setClock(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	asked := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		n := 0
		for _, c := range a.calls {
			if strings.HasPrefix(c, "ntpd") {
				n++
			}
		}
		return n
	}
	if n := asked(); n != 1 {
		t.Errorf("%d questions", n)
	}
	c.Online()
	waitFor(t, "the next question", func() bool { return asked() == 2 })
}

// A newest release past its date is said to be that, and with a clock nobody confirmed, that it may be the clock.
func TestExpiredNewestRelease(t *testing.T) {
	was := fetchRelease
	defer func() { fetchRelease = was }()
	fetchRelease = func(context.Context, string) (update.Manifest, error) { return update.Manifest{}, update.ErrExpired }
	for _, c := range []struct {
		noTime bool
		want   string
	}{{false, "err_expired"}, {true, "err_unsure_date"}} {
		v := visitor(t, device(t))
		v.air.noTime = c.noTime
		v.signIn()
		v.post("/fetch", url.Values{"token": {v.token()}, "kind": {KindSystem}})
		v.idle()
		if b := v.get("/"); !strings.Contains(b, esc(say(en, c.want))) {
			t.Errorf("a time server that does not answer: %v; the page does not say %s", c.noTime, c.want)
		}
	}
}

// endless is a file of a size, made up as it is read, and how much of it was.
type endless struct{ left, read int }

func (e *endless) Read(p []byte) (int, error) {
	if e.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), e.left)
	clear(p[:n])
	e.left -= n
	e.read += n
	return n, nil
}

// An upload that is refused is read to its end: a browser that is cut off while it sends shows an error of its
// own instead of the page that says what is wrong.
func TestRefusedUploadGetsItsAnswer(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	m, _ := testSigner(t).release(t, "v1.0.20", nil, newImage)
	v.signIn()
	const size = 48 << 20
	for name, c := range map[string]struct{ token, want string }{
		"a wrong signature": {v.token(), "err_manifest"},
		"an old page":       {"x", "err_token"},
	} {
		var head bytes.Buffer
		w := multipart.NewWriter(&head)
		_ = w.WriteField("token", c.token)
		for _, f := range []struct{ name, text string }{{"manifest.json", string(m)}, {"manifest.json.sig", "AAAA"}} {
			p, _ := w.CreateFormFile("files", f.name)
			_, _ = io.WriteString(p, f.text)
		}
		_, _ = w.CreateFormFile("files", "system.tar.gz")
		body := &endless{left: size}
		all := io.MultiReader(&head, body, strings.NewReader("\r\n--"+w.Boundary()+"--\r\n"))
		if _, b := v.do(http.MethodPost, "/upload", w.FormDataContentType(), all, nil); !strings.Contains(b, say(en, c.want)) {
			t.Errorf("%s: the page does not say %s", name, c.want)
		}
		if body.read != size {
			t.Errorf("%s: %d bytes of %d were taken", name, body.read, size)
		}
		if v.s.running() != "" {
			t.Errorf("%s: something is still running", name)
		}
	}
}

// While the boot image is written the page says that, and not that there is none; and the partition is not read
// through for every look at the page.
func TestPageWhileTheBootImageIsWritten(t *testing.T) {
	g := setup{prev: true, image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, newImage) }}.device(t)
	v := visitor(t, g)
	v.signIn()
	token := v.token()
	halfway, goOn := make(chan bool), make(chan bool)
	writes := 0
	g.fault = func(op string, _ int) (int, error) {
		if op == "boot image" {
			if writes++; writes == 1 {
				// What a page asked for now would find is no whole image.
				partition(t, g.p.Recovery, partSize, newImage[:9000])
				halfway <- true
				<-goOn
			}
		}
		return 0, nil
	}
	v.post("/restore-boot", url.Values{"token": {token}})
	<-halfway
	b := v.get("/")
	if !strings.Contains(b, say(en, "image_writing")) || strings.Contains(b, say(en, "image_none")) {
		t.Error("the page does not say that the boot image is being written")
	}
	close(goOn)
	v.idle()
	if b := v.get("/"); !strings.Contains(b, say(en, "image_ok")) || !strings.Contains(b, short(sum(oldImage))) {
		t.Error("the page does not show what was written")
	}
	// Changed by somebody else, which does not happen on a device: the page has what it saw.
	partition(t, g.p.Recovery, partSize, nil)
	if b := v.get("/"); !strings.Contains(b, short(sum(oldImage))) {
		t.Error("the partition is read for every page")
	}
}

// This program may end and be started again at any time. The reason it gives stays right, also after what it was
// found in is repaired.
func TestReasonOutlivesARestartOfTheProgram(t *testing.T) {
	g := setup{returns: 4}.device(t)
	if code, why, _ := Decide(g); code != ExitStay || why != ReasonTries {
		t.Fatalf("Decide = %d %q", code, why)
	}
	v := visitor(t, g)
	v.s.Reason = Why(g.p)
	m, sig := testSigner(t).release(t, "v1.0.20", system(t), newImage)
	v.signIn()
	v.send(v.token(), m, sig, newImage)
	v.post("/install", url.Values{"token": {v.token()}, "sum": {sum(newImage)}})
	v.idle()
	if b := v.get("/"); !strings.Contains(b, say(en, string(ReasonFixed))) || strings.Contains(b, say(en, string(ReasonTries))) {
		t.Error("the page still gives the reason from before the repair")
	}
	if why := Why(g.p); why != ReasonFixed {
		t.Errorf("after a crash it is here because of %q", why)
	}

	// A system does nothing for a device without a boot image.
	g = setup{image: func(t *testing.T, p Paths) { partition(t, p.Recovery, partSize, nil) }}.device(t)
	if _, why, _ := Decide(g); why != ReasonNoImage {
		t.Fatal(why)
	}
	v = visitor(t, g)
	v.s.Reason = Why(g.p)
	v.signIn()
	v.send(v.token(), m, sig, system(t))
	v.post("/install", url.Values{"token": {v.token()}, "sum": {sum(system(t))}})
	v.idle()
	if b := v.get("/"); !strings.Contains(b, say(en, "done_system")) || !strings.Contains(b, esc(say(en, string(ReasonNoImage)))) {
		t.Error("the page says it is repaired, and there is no boot image")
	}
	// What is in the file is only ever one of the reasons.
	put(t, filepath.Join(g.p.Run, reasonFile), []byte("why_not"))
	if why := Why(g.p); why != ReasonNoImage {
		t.Errorf("rubbish in the file: %q", why)
	}
}

// What could not be installed is still there to be tried again.
func TestInstallCanBeTriedAgain(t *testing.T) {
	g := device(t)
	v := visitor(t, g)
	m, sig := testSigner(t).release(t, "v1.0.20", system(t), newImage)
	v.signIn()
	for _, file := range [][]byte{newImage, system(t)} {
		v.send(v.token(), m, sig, file)
		g.fault = func(string, int) (int, error) { return 0, errors.New("not now") }
		install := url.Values{"token": {v.token()}, "sum": {sum(file)}}
		v.post("/install", install)
		v.idle()
		g.fault = nil
		if b := v.get("/"); !strings.Contains(b, say(en, "err_install")) || !strings.Contains(b, say(en, "ready_go")+"</button>") {
			t.Error("there is nothing to try again")
		}
		v.post("/install", install)
		v.idle()
		if b := v.get("/"); !strings.Contains(b, say(en, "done_boot")) && !strings.Contains(b, say(en, "done_system")) {
			t.Error("the second try did not work")
		}
	}
	if left, _ := filepath.Glob(filepath.Join(g.p.Store, incoming, "rescue-*")); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}

// Without the tag of the system the device runs, there is no program to build.
func TestProgramNeedsItsTag(t *testing.T) {
	c := build.Default
	c.GOOS, c.GOARCH = "linux", "arm"
	for tag, want := range map[string]bool{"dot": true, "": false, "spot": false} {
		c.BuildTags = []string{tag}
		if got, err := c.MatchFile("../../cmd/techo5-rescue", "main.go"); err != nil || got != want {
			t.Errorf("with tag %q: %v, %v", tag, got, err)
		}
	}
}
