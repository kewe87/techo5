package setup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/buttons"
)

// seeing has the device one that shows the code of the browser asking, or one that cannot.
func seeing(t *testing.T, on bool) {
	t.Helper()
	was := seesTheCode
	seesTheCode = on
	t.Cleanup(func() { seesTheCode = was })
}

// postWait is a browser asking from an address, with whatever cookie it holds.
func postWait(f *Feature, from string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/setup/wait", nil)
	r.RemoteAddr = from
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.serve(w, r)
	return w
}

// toldNow is what the waiting browser is told first: to compare the code where the device shows one, and
// what to press where it does not.
func toldNow() string {
	if seesTheCode {
		return tr("web_code_on_screen")
	}
	return letInNow()
}

// The browser that asked is shown the code the device shows, and no other browser is.
func TestTheBrowserAndTheDeviceShowTheSameCode(t *testing.T) {
	for _, sees := range []bool{true, false} {
		seeing(t, sees)
		f := build()
		f.Open()
		if f.Code() != "" {
			t.Fatalf("a code %q with nobody asking", f.Code())
		}
		c := askFrom(t, f, "192.0.2.20:5000")
		code := f.Code()
		if len(code) != 4 || strings.Trim(code, "0123456789") != "" {
			t.Fatalf("code %q: want four digits", code)
		}
		shown := `id="code">` + code + `<`
		body := get(f, "/setup", c).Body.String()
		says := "Compare the code first"
		if !sees {
			says = "Setup page asking in Home Assistant shows the code"
		}
		if !strings.Contains(body, shown) || !strings.Contains(body, says) {
			t.Errorf("sees %v: the waiting browser is not shown its code %q and what to do with it", sees, code)
		}
		if other := get(f, "/setup", nil).Body.String(); strings.Contains(other, `id="code"`) {
			t.Errorf("sees %v: a browser that did not ask is shown a code", sees)
		}
		f.button(buttons.Event{Name: buttons.Action, Kind: buttons.Tap})
		if f.Code() != "" || !letIn(f, c) {
			t.Errorf("sees %v: the press did not let it in and take the code down", sees)
		}
	}
}

// Where the device shows the code, the one waiting stays, and the one refused is told the code on the
// device is not its own.
func TestASecondBrowserIsRefusedWhereTheCodeIsSeen(t *testing.T) {
	seeing(t, true)
	f := build()
	f.Open()
	first := askFrom(t, f, "192.0.2.20:5000")
	code := f.Code()

	w := postWait(f, "192.0.2.21:5000", nil)
	turnedAway(t, "a second browser", w, http.StatusConflict, "belongs to that browser, not to this one")
	if body := get(f, "/setup", nil).Body.String(); !strings.Contains(body, "belongs to that browser") ||
		strings.Contains(body, `action="/setup/wait"`) {
		t.Error("the locked page does not say whose the code on the device is, or offers to ask")
	}
	if f.Code() != code || !f.asking(first.Value) {
		t.Error("the browser that asked first is no longer waiting")
	}
	f.button(buttons.Event{Name: buttons.Action, Kind: buttons.Tap})
	if !letIn(f, first) {
		t.Error("the browser that asked first was not let in")
	}
}

// With no screen to show which browser is asking, a second one sends both away, so a press lets in
// neither, and each is told why.
func TestTwoBrowsersAreSentAwayWhereNoCodeIsSeen(t *testing.T) {
	seeing(t, false)
	f := build()
	f.Open()
	stranger := askFrom(t, f, "192.0.2.66:5000")

	// The owner's browser is told of it, and offered the way to send it away.
	body := get(f, "/setup", nil).Body.String()
	if !strings.Contains(body, "Asking from this browser sends both away") || !strings.Contains(body, `action="/setup/wait"`) {
		t.Fatalf("the owner's browser is not offered to ask: %q", first(body))
	}

	changed := 0
	stop := f.Changed.Listen(func(struct{}) { changed++ })
	defer stop()
	w := postWait(f, "192.0.2.20:5000", nil)
	turnedAway(t, "the second browser", w, http.StatusConflict, "sent both away")
	if len(w.Result().Cookies()) != 0 || f.Asking() != "" || f.Waiting() || f.remote.asking.Get() != "" {
		t.Error("somebody is still waiting")
	}
	if changed == 0 {
		t.Error("the device was not told nobody is asking now")
	}
	f.button(buttons.Event{Name: buttons.Action, Kind: buttons.Tap})
	if letIn(f, stranger) {
		t.Fatal("the press let in a browser that was sent away")
	}
	if got := get(f, "/setup?waited=1", stranger).Body.String(); !strings.Contains(got, "sent both away") {
		t.Error("the one that was waiting is not told why it is not any more")
	}

	// Nobody asks for a moment, and then one does as before.
	turnedAway(t, "asking at once", postWait(f, "192.0.2.20:5000", nil), http.StatusConflict, "sent both away")
	f.mu.Lock()
	f.quietUntil = time.Now().Add(-time.Second)
	f.mu.Unlock()
	owner := askFrom(t, f, "192.0.2.20:5000")
	f.button(buttons.Event{Name: buttons.Action, Kind: buttons.Tap})
	if !letIn(f, owner) {
		t.Error("the owner was not let in afterwards")
	}
}

// The browser that is waiting, asking again, is not a second one.
func TestAskingAgainFromTheSameBrowserChangesNothing(t *testing.T) {
	for _, sees := range []bool{true, false} {
		seeing(t, sees)
		f := build()
		f.Open()
		c := askFrom(t, f, "192.0.2.20:5000")
		code := f.Code()
		if w := postWait(f, "192.0.2.20:5000", c); w.Code != http.StatusSeeOther {
			t.Errorf("sees %v: asking again got %d", sees, w.Code)
		}
		if f.Code() != code || !f.asking(c.Value) {
			t.Errorf("sees %v: asking again changed who is waiting", sees)
		}
	}
}

// The count of askings is kept per address, one /64 of IPv6 being one, and for no more addresses than
// sources.
func TestTheCountOfAskingsIsBounded(t *testing.T) {
	seeing(t, true)
	f := build()
	f.Open()
	runOut := func() {
		f.mu.Lock()
		f.waitingEnd = time.Now().Add(-time.Second)
		f.mu.Unlock()
	}
	for i := 0; i < tries; i++ {
		runOut()
		f.awaitFrom("[2001:db8:1:2::"+string(rune('a'+i))+"]:80", false)
	}
	if !f.ShutOut("[2001:db8:1:2::ffff]:80") {
		t.Error("changing the address within a /64 starts the count again")
	}

	f.mu.Lock()
	for i := 0; len(f.asked) < sources; i++ {
		f.count("198.51.100."+string(rune('0'+i%10))+"-"+time.Duration(i).String(), time.Now())
	}
	f.mu.Unlock()
	runOut()
	f.awaitFrom("192.0.2.9:80", false)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) != sources {
		t.Errorf("%d addresses counted, want %d", len(f.asked), sources)
	}
	if f.asked["2001:db8:1:2::/64"] == nil {
		t.Error("the address shut out was forgotten before ones that are not")
	}
}
