//go:build !panel

package setup

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
)

// The add-on sources, under the Add-ons card (feature/addons, sources.go): the ones there are, and
// adding one. That is two steps. The address typed is looked up and nothing kept, and then the page
// asks, with the source's name, its address and its key, whether to trust it.

func init() {
	findKeywords["addons"] = append(findKeywords["addons"], "source", "repo", "repository", "github")
	saves["addon-source-look"] = saveSourceLook
	saves["addon-source-trust"] = saveSourceTrust
	saves["addon-source-drop"] = saveSourceDrop
	saves["addon-source-remove"] = saveSourceRemove
	saves["addon-source-switch"] = saveSourceSwitch
}

const (
	// sourceAskFor is how long a source looked up waits for its answer.
	sourceAskFor = 10 * time.Minute
	// sourceWait is how long looking one up, or fetching its catalog, holds the form.
	sourceWait = 45 * time.Second
)

// sourceAsk is the source the page is asking about. It is kept here and not in the form, so what is
// trusted is what the device itself read.
var sourceAsk struct {
	sync.Mutex
	asked addons.Asked
	until time.Time
}

func askSource(a addons.Asked) {
	sourceAsk.Lock()
	defer sourceAsk.Unlock()
	sourceAsk.asked, sourceAsk.until = a, time.Now().Add(sourceAskFor)
}

func dropSourceAsk() {
	sourceAsk.Lock()
	defer sourceAsk.Unlock()
	sourceAsk.asked, sourceAsk.until = addons.Asked{}, time.Time{}
}

// askedSource is the source waiting for an answer, if one is.
func askedSource() (addons.Asked, bool) {
	sourceAsk.Lock()
	defer sourceAsk.Unlock()
	return sourceAsk.asked, time.Now().Before(sourceAsk.until)
}

// What the saves do with the sources; variables so that a test needs no supervisor.
var (
	lookSource = func(ctx context.Context, text string) (addons.Asked, error) {
		return addons.Get().LookSource(ctx, text)
	}
	trustSource = func(ctx context.Context, a addons.Asked) error { return addons.Get().TrustSource(ctx, a) }
	sourcesNow  = func() []addons.SourceState { return addons.Get().Sources() }
)

// sourceErr is an error of adding a source in the page's language.
func sourceErr(err error) string {
	if key := addons.SourceErrorKey(err); key != "" {
		return tr(key)
	}
	return plainErr(err)
}

func saveSourceLook(r *http.Request) string {
	dropSourceAsk()
	ctx, cancel := context.WithTimeout(r.Context(), sourceWait)
	defer cancel()
	a, err := lookSource(ctx, r.PostFormValue("address"))
	if err != nil {
		slog.Info("setup page: no add-on source to ask about", "err", err)
		return sourceErr(err)
	}
	askSource(a)
	return ""
}

// saveSourceTrust is the yes. The form names the source and the key it showed: one asked about since,
// from another browser, is not what was read.
func saveSourceTrust(r *http.Request) string {
	a, ok := askedSource()
	if !ok || r.PostFormValue("source") != a.ID || r.PostFormValue("key") != a.Fingerprint() {
		return tr("addonsrc_stale")
	}
	dropSourceAsk()
	ctx, cancel := context.WithTimeout(r.Context(), sourceWait)
	defer cancel()
	err := trustSource(ctx, a)
	if err != nil && slices.ContainsFunc(sourcesNow(), func(s addons.SourceState) bool { return s.ID == a.ID && s.Key == a.Key }) {
		// It is added, and only its first fetch failed: its line in the list says so, and it is tried again.
		return ""
	}
	return sourceErr(err)
}

func saveSourceDrop(*http.Request) string {
	dropSourceAsk()
	return ""
}

func saveSourceRemove(r *http.Request) string {
	return plainErr(addons.Get().RemoveSource(r.PostFormValue("source")))
}

func saveSourceSwitch(r *http.Request) string {
	return plainErr(addons.Get().SwitchSource(r.PostFormValue("source"), r.PostFormValue("on") == "yes"))
}

// addonsSources is the list of sources and the form that adds one.
func addonsSources(w http.ResponseWriter, token string, list []addons.SourceState) {
	fmt.Fprintf(w, `<h3>%s</h3><p class="note">%s</p>`, tr("addonsrc_title"), tr("addonsrc_intro"))
	for _, s := range list {
		said := ""
		switch {
		case s.Off:
			said = tr("addonsrc_off")
		case s.Have:
			said = trf("addonsrc_count_d", s.Addons)
		}
		if s.BuiltIn {
			said = joinSaid(said, tr("addonsrc_built_in"))
		}
		if s.Problem != "" && !s.Off && !s.OtherKey {
			said = joinSaid(said, tr("addonsrc_failed"))
		}
		fmt.Fprintf(w, `<form method="post" action="/setup/save" style="margin:.6rem 0">`)
		what, label, cls := "addon-source-remove", tr("web_remove"), "danger"
		if s.BuiltIn {
			what, label, cls = "addon-source-switch", tr("addonsrc_switch_off"), "quiet"
			if s.Off {
				label = tr("addonsrc_switch_on")
			}
		}
		hidden(w, token, what)
		fmt.Fprintf(w, `<input type="hidden" name="source" value="%s">`, html.EscapeString(s.ID))
		if s.BuiltIn && s.Off {
			fmt.Fprint(w, `<input type="hidden" name="on" value="yes">`)
		}
		fmt.Fprintf(w, `<p style="margin:.2rem 0"><strong>%s</strong> <code>%s</code><br><span class="note">%s</span></p>`,
			html.EscapeString(s.Name), html.EscapeString(s.Address), html.EscapeString(said))
		if s.OtherKey {
			fmt.Fprintf(w, `<div class="banner bad">%s</div>`, tr("addonsrc_new_key"))
		}
		if !s.BuiltIn {
			fmt.Fprintf(w, `<p class="note" style="margin:.2rem 0">%s %s</p>`,
				trf("addonsrc_key_s", `<code>`+spaced(s.Fingerprint())+`</code>`), tr("addonsrc_remove_note"))
		}
		fmt.Fprintf(w, `<p style="margin:.2rem 0"><button type="submit" class="%s">%s</button></p></form>`, cls, html.EscapeString(label))
	}
	if a, ok := askedSource(); ok {
		sourceQuestion(w, token, a)
		return
	}
	fmt.Fprintf(w, `<h3>%s</h3><form method="post" action="/setup/save"%s>`, tr("addonsrc_add"), busy("addonsrc_looking"))
	hidden(w, token, "addon-source-look")
	fmt.Fprintf(w, `<p><label>%s<br><input type="text" name="address" required maxlength="500" autocapitalize="none" autocorrect="off" spellcheck="false" placeholder="github.com/…/…"></label></p>
	 <p><button type="submit" class="quiet">%s</button></p></form>`, tr("addonsrc_address"), tr("addonsrc_look"))
	if addons.Family() == "show" { // the Show's screen has the page that scans one
		fmt.Fprintf(w, `<p class="note">%s</p>`, tr("addonsrc_scan_note"))
	}
}

// sourceQuestion asks whether to trust a source that was looked up. The address is as large as the
// name: the name is whatever its keeper calls it.
func sourceQuestion(w http.ResponseWriter, token string, a addons.Asked) {
	fmt.Fprintf(w, `<h3 id="addon-source">%s</h3>`, trf("addonsrc_trust_s", html.EscapeString(a.Name)))
	fmt.Fprintf(w, `<p><strong>%s</strong><br>%s</p>`, html.EscapeString(a.Address), trf("addonsrc_count_d", a.Addons))
	if a.KeyChanged {
		fmt.Fprintf(w, `<div class="banner bad">%s</div>`, tr("addonsrc_changed"))
	}
	fmt.Fprintf(w, `<p class="note">%s %s</p><p>%s</p>`, trf("addonsrc_key_s", `<code>`+spaced(a.Fingerprint())+`</code>`),
		tr(checkedKey(a)), tr("addonsrc_trust_note"))
	fmt.Fprintf(w, `<div class="deckrow"><form method="post" action="/setup/save"%s>`, busy("addonsrc_looking"))
	hidden(w, token, "addon-source-trust")
	fmt.Fprintf(w, `<input type="hidden" name="source" value="%s"><input type="hidden" name="key" value="%s"><button type="submit">%s</button></form>`,
		html.EscapeString(a.ID), html.EscapeString(a.Fingerprint()), tr("addonsrc_yes"))
	fmt.Fprint(w, `<form method="post" action="/setup/save">`)
	hidden(w, token, "addon-source-drop")
	fmt.Fprintf(w, `<button type="submit" class="quiet">%s</button></form></div>`, tr("web_cancel"))
}

func checkedKey(a addons.Asked) string {
	if a.Checked {
		return "addonsrc_checked"
	}
	return "addonsrc_unchecked"
}

// spaced is a key's fingerprint in groups of four, to be compared by eye.
func spaced(print string) string {
	var b []byte
	for i := range len(print) {
		if i > 0 && i%4 == 0 {
			b = append(b, ' ')
		}
		b = append(b, print[i])
	}
	return string(b)
}

func joinSaid(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

// addonInstalledFrom is where an installed add-on came from, or that its source is gone.
func addonInstalledFrom(w http.ResponseWriter, s addons.Source) {
	switch {
	case s.Name != "":
		fmt.Fprintf(w, `<p class="note" style="margin:.2rem 0">%s</p>`, trf("addonsrc_from_s_s", html.EscapeString(s.Name), html.EscapeString(s.Address)))
	case s.ID != "":
		fmt.Fprintf(w, `<p class="note bad">%s</p>`, tr("addonsrc_gone"))
	}
}

// addonOfferedFrom is whose catalog lists an add-on, and what to know when another lists its name too.
func addonOfferedFrom(w http.ResponseWriter, l addons.Listing) {
	if l.Source.Name != "" {
		addonInstalledFrom(w, l.Source)
	}
	if l.Elsewhere != "" {
		fmt.Fprintf(w, `<p class="note">%s</p>`, trf("addonsrc_elsewhere_s", html.EscapeString(l.Elsewhere)))
	}
	if l.DropsKept {
		fmt.Fprintf(w, `<p class="note bad">%s</p>`, tr("addonsrc_drops"))
	}
}
