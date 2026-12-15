//go:build !dot && !spot

package display

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/image/font"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/mute"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/camera"
	"github.com/HuskerMinion/techo5/echod/internal/lib/locale"
	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// The add-on sources' page (feature/addons, sources.go), opened from the General card: the sources
// there are, and adding one by holding its QR code up to the camera or by typing its address. Either
// way the source is looked up first and nothing kept, and the page then asks, with its name, its
// address and its key, whether to trust it. Taking one away is on the setup page. A tap on one shows
// its add-ons, to install from there (addonsources_addons.go).

var (
	// sourcesPageFor is how long the page stays up untouched before it closes.
	sourcesPageFor = 3 * time.Minute
	// sourceScanFor is how long the camera waits for a code.
	sourceScanFor = 60 * time.Second
	// sourceLookFor is how long looking a source up, or fetching its catalog, may take.
	sourceLookFor = 45 * time.Second
	// sourceAskSettle is how long the question is up before a tap answers it: a finger still on its way
	// to the button that was there before is not a yes.
	sourceAskSettle = 700 * time.Millisecond
)

// What the page works with; variables so that a test needs no supervisor, network or camera.
var (
	sourcesSupported = addons.Supported
	sourceCamera     = camera.Available
	sourceList       = func() []addons.SourceState { return addons.Get().Sources() }
	sourceLook       = func(ctx context.Context, text string) (addons.Asked, error) {
		return addons.Get().LookSource(ctx, text)
	}
	sourceTrust = func(ctx context.Context, a addons.Asked) error { return addons.Get().TrustSource(ctx, a) }
)

// sourcesStep is what the page is showing.
type sourcesStep int

const (
	sourcesShown  sourcesStep = iota // the list
	sourcesTyping                    // the keyboard
	sourcesBusy                      // looking one up, or adding it
	sourcesAsking                    // the question
	sourcesAddons                    // one source's add-ons
	sourcesAddon                     // one of them
)

// sourcesPage is one opening of the page. All of it is under the display's lock.
type sourcesPage struct {
	step    sourcesStep
	touched time.Time
	text    string // the address so far
	shift   bool
	symbols bool
	said    string // what came of the last try
	bad     bool   // said is why it did not work
	asked   addons.Asked
	askedAt time.Time
	cancel  context.CancelFunc // ends the work of sourcesBusy

	source     addons.SourceState // whose add-ons are shown
	addon      addons.Listing     // the one shown, as it was listed when it was opened
	agreed     bool               // its box is ticked
	installing bool
	scroll     int
}

// sourcesView is the page as one frame draws it.
type sourcesView struct {
	sourcesPage
	list   []addons.SourceState
	addons []addons.Listing
	busy   string // how far the install is
	camera bool
}

// addonSourceRows is the General card's way to the page.
func addonSourceRows() []settingRow {
	if !sourcesSupported() {
		return nil
	}
	return []settingRow{{id: "addonsources", label: tr("addonsrc_title"), kind: ctlButton, button: tr("ui_open")}}
}

func (d *Display) openSources() {
	d.mu.Lock()
	if d.sources == nil {
		d.sources = &sourcesPage{touched: time.Now()}
	}
	d.mu.Unlock()
	slog.Info("add-on sources page", "open", true)
	d.wake()
}

// closeSources takes the page down; back returns to the General card, which comes back before the page
// goes, so the settings lock never sees neither open.
func (d *Display) closeSources(back bool) {
	d.mu.Lock()
	defer d.wake()
	defer d.mu.Unlock()
	p := d.sources
	if p == nil {
		return
	}
	if back {
		d.sheet, d.cat, d.picker, d.restartArm = true, catGeneral, "", time.Time{}
		d.draft, d.cardScroll, d.pickScroll = nil, 0, 0
	}
	d.dropSourcesLocked()
	slog.Info("add-on sources page", "open", false)
}

// dropSourcesLocked takes the page away with the work it had under way. Caller holds d.mu.
func (d *Display) dropSourcesLocked() {
	if p := d.sources; p != nil && p.cancel != nil {
		p.cancel()
	}
	d.sources = nil
}

func (d *Display) sourcesUp() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sources != nil
}

// sourcesView is the page for the frame being drawn; nil while it is down. Left alone for
// sourcesPageFor it closes, though not under the camera or while it is working.
func (d *Display) sourcesView(now time.Time) *sourcesView {
	d.mu.Lock()
	p := d.sources
	if p == nil {
		d.mu.Unlock()
		return nil
	}
	if d.touchedAt.After(p.touched) {
		p.touched = d.touchedAt
	}
	if d.qrscan != nil || p.step == sourcesBusy || p.installing {
		p.touched = now
	}
	if now.Sub(p.touched) > sourcesPageFor {
		d.dropSourcesLocked()
		d.mu.Unlock()
		slog.Info("add-on sources page: closed, left alone")
		return nil
	}
	v := &sourcesView{sourcesPage: *p}
	d.mu.Unlock()
	v.camera = sourceCamera()
	switch v.step {
	case sourcesShown:
		v.list = sourceList()
	case sourcesAddons:
		v.addons = sourceAddons(v.source.ID)
	case sourcesAddon:
		if v.installing {
			v.busy = sourceInstalling()
		}
	}
	return v
}

// scanSource holds the camera open for a source's QR code and looks up what it says.
func (d *Display) scanSource() {
	d.mu.Lock()
	p := d.sources
	d.mu.Unlock()
	if p == nil || !sourceCamera() {
		return
	}
	d.sourceSay(p, "", false)
	d.startQRScan(sourceScanFor, true, func(code string, err error) {
		switch muted, _ := mute.Get().Muted(); {
		case err == nil:
			d.lookSourceUp(p, code)
		case errors.Is(err, ErrNothingScanned): // Cancel, or nobody held one up
		case muted:
			d.sourceSay(p, tr("qr_scan_muted"), true)
		default:
			d.sourceSay(p, err.Error(), true)
		}
	})
}

// sourceSay puts p back to the list with what came of it, if p is still the page that is up.
func (d *Display) sourceSay(p *sourcesPage, text string, bad bool) {
	d.mu.Lock()
	if d.sources == p {
		p.step, p.said, p.bad, p.cancel = sourcesShown, text, bad, nil
	}
	d.mu.Unlock()
	d.wake()
}

// sourceWork runs do away from the screen, with the page saying it is busy. What do answers is put on
// the page unless it was taken down, or Cancel pressed, meanwhile.
func (d *Display) sourceWork(p *sourcesPage, do func(ctx context.Context) func()) {
	ctx, cancel := context.WithTimeout(context.Background(), sourceLookFor)
	d.mu.Lock()
	if d.sources != p || p.step == sourcesBusy {
		d.mu.Unlock()
		cancel()
		return
	}
	p.step, p.said, p.cancel = sourcesBusy, "", cancel
	d.mu.Unlock()
	d.wake()
	safe.Go("add-on source", func() {
		defer cancel()
		put := do(ctx)
		d.mu.Lock()
		if d.sources == p && p.step == sourcesBusy && !errors.Is(ctx.Err(), context.Canceled) {
			p.cancel, p.touched = nil, time.Now()
			put()
		}
		d.mu.Unlock()
		d.wake()
	})
}

// lookSourceUp reads the source at what was scanned or typed, and asks about it.
func (d *Display) lookSourceUp(p *sourcesPage, text string) {
	d.sourceWork(p, func(ctx context.Context) func() {
		a, err := sourceLook(ctx, text)
		if err != nil {
			// What was scanned is not logged: any code can be held up to the camera.
			slog.Info("add-on sources page: nothing to ask about", "err", err)
			return func() { p.step, p.said, p.bad = sourcesShown, sourceErrText(err), true }
		}
		return func() { p.step, p.asked, p.askedAt = sourcesAsking, a, time.Now() }
	})
}

// trustAsked is the yes to the question.
func (d *Display) trustAsked(p *sourcesPage, a addons.Asked) {
	d.sourceWork(p, func(ctx context.Context) func() {
		err := sourceTrust(ctx, a)
		// Added with its first catalog still to come is added: its line in the list says the rest.
		if err != nil && !slices.ContainsFunc(sourceList(), func(s addons.SourceState) bool { return s.ID == a.ID && s.Key == a.Key }) {
			return func() { p.step, p.said, p.bad = sourcesShown, sourceErrText(err), true }
		}
		// Straight on to what it has, where it has something.
		for _, s := range sourceList() {
			if s.ID == a.ID && s.Addons > 0 {
				return func() { p.step, p.source, p.scroll, p.said = sourcesAddons, s, 0, "" }
			}
		}
		return func() { p.step, p.said, p.bad = sourcesShown, fmt.Sprintf(tr("addonsrc_added_s"), a.Name), false }
	})
}

func sourceErrText(err error) string {
	if key := addons.SourceErrorKey(err); key != "" {
		return locale.Text(screenLang(), key)
	}
	return capitalize(strings.TrimPrefix(err.Error(), "addons: "))
}

// sourcesTap is a finger on the page.
func (d *Display) sourcesTap(x, y int) {
	d.mu.Lock()
	p := d.sources
	if p == nil {
		d.mu.Unlock()
		return
	}
	step, symbols := p.step, p.symbols
	settled := time.Since(p.askedAt) >= sourceAskSettle
	asked := p.asked
	d.mu.Unlock()

	if step == sourcesTyping {
		d.sourcesKey(d.r.keyAt(x, y, symbols))
		return
	}
	hit := ""
	for _, b := range d.r.sourcesButtons(step, sourceCamera(), asked.KeyChanged) {
		if image.Pt(x, y).In(b.at) {
			hit = b.act
		}
	}
	switch hit {
	case "":
		d.sourceRowTap(x, y)
	case "sources", "addons":
		d.mu.Lock()
		p.said, p.scroll = "", 0
		if p.step = sourcesShown; hit == "addons" {
			p.step = sourcesAddons
		}
		d.mu.Unlock()
	case "install":
		d.installAsked(p)
	case "back":
		d.closeSources(true)
	case "type":
		d.mu.Lock()
		p.step, p.text, p.symbols, p.shift, p.said = sourcesTyping, "github.com/", false, false, ""
		d.mu.Unlock()
	case "scan":
		d.scanSource()
	case "cancel":
		d.mu.Lock()
		if p.cancel != nil {
			p.cancel()
		}
		d.mu.Unlock()
		d.sourceSay(p, "", false)
	case "trust":
		if settled {
			d.trustAsked(p, asked)
		}
	}
}

// sourcesKey is a key of the keyboard, on the screen or a Bluetooth one.
func (d *Display) sourcesKey(k string) {
	d.mu.Lock()
	p := d.sources
	if p == nil || p.step != sourcesTyping {
		d.mu.Unlock()
		return
	}
	look := ""
	switch k {
	case "", "space":
	case "shift":
		p.shift = !p.shift
	case "symbols":
		p.symbols = !p.symbols
	case "backspace":
		if _, size := utf8.DecodeLastRuneInString(p.text); size > 0 {
			p.text = p.text[:len(p.text)-size]
		}
	case "cancel":
		p.step = sourcesShown
	case "join":
		look = strings.TrimSpace(p.text)
	default:
		if p.shift && !p.symbols {
			k, p.shift = strings.ToUpper(k), false
		}
		if len(p.text)+len(k) <= 500 {
			p.text += k
		}
	}
	d.mu.Unlock()
	if look != "" {
		d.lookSourceUp(p, look)
	}
	d.wake()
}

// sourcesButton is a button along the page's foot.
type sourcesButton struct {
	act, label string
	style      buttonStyle
	at         image.Rectangle
}

// sourcesButtons is the buttons of a step, side by side in equal parts: on the left the way out, on the
// right what the page is for.
func (r *renderer) sourcesButtons(step sourcesStep, camera, changed bool) []sourcesButton {
	var bs []sourcesButton
	switch step {
	case sourcesShown:
		bs = []sourcesButton{{act: "back", label: tr("back"), style: btnSecondary}, {act: "type", label: tr("addonsrc_type"), style: btnPrimary}}
		if camera {
			bs[1].style = btnSecondary
			bs = append(bs, sourcesButton{act: "scan", label: tr("addonsrc_scan"), style: btnPrimary})
		}
	case sourcesBusy:
		bs = []sourcesButton{{act: "cancel", label: tr("cancel"), style: btnSecondary}}
	case sourcesAsking:
		bs = []sourcesButton{{act: "cancel", label: tr("cancel"), style: btnSecondary}, {act: "trust", label: tr("addonsrc_yes"), style: btnPrimary}}
		if changed {
			bs[1].style = btnDanger
		}
	case sourcesAddons:
		bs = []sourcesButton{{act: "sources", label: tr("back"), style: btnSecondary}}
	case sourcesAddon:
		bs = []sourcesButton{{act: "addons", label: tr("back"), style: btnSecondary}, {act: "install", label: tr("ui_install"), style: btnPrimary}}
	}
	gap, bottom := r.s(20), r.h-r.s(camTestBottomBase)
	w := (r.w - 2*r.margin - gap*2) / 3
	for i := range bs {
		x := r.margin + i*(w+gap)
		if len(bs) == 2 && i == 1 {
			x = r.w - r.margin - w
		}
		bs[i].at = image.Rect(x, bottom-r.s(camTestBackHBase), x+w, bottom)
	}
	return bs
}

// sourcesPageDraw draws the page, and returns how far down its words went.
func (r *renderer) sourcesPageDraw(s scene) int {
	v := s.sources
	if v.step == sourcesTyping {
		r.keyboard(tr("addonsrc_address"), v.text, false, v.shift, v.symbols, tr("addonsrc_look"))
		return 0
	}
	buttons := r.sourcesButtons(v.step, v.camera, v.asked.KeyChanged)
	for _, b := range buttons {
		if b.act == "install" {
			if !v.offered() {
				continue
			}
			if !v.agreed {
				b.style = btnSecondary
			}
		}
		r.labelButton(b.at, r.fit(r.faces().button, b.label, b.at.Dx()-r.s(28)), b.style)
	}
	foot := buttons[0].at.Min.Y - r.s(14)
	clock := clockHM(s.now)
	r.text(r.small, clock, r.w-r.margin-r.width(r.small, clock), r.s(52), dim)
	wide := r.w - 2*r.margin
	title := func(t string) {
		r.text(r.body, r.fit(r.body, t, wide-r.width(r.small, clock)-r.s(24)), r.margin, r.s(52), amber)
	}
	y := r.s(camTestTopBase)
	line := func(face font.Face, lines []string, c color.RGBA) {
		for _, l := range lines {
			r.text(face, l, r.margin, y+face.Metrics().Ascent.Ceil(), c)
			y += face.Metrics().Height.Ceil()
		}
	}
	var hits []sourcesHit
	switch v.step {
	case sourcesAddons:
		title(v.source.Name)
		r.sourceAddonsDraw(v, image.Rect(r.margin, y, r.w-r.margin, foot))
		return foot
	case sourcesAddon:
		title(v.addon.Addon.Name)
		r.sourceAddonDraw(v, image.Rect(r.margin, y, r.w-r.margin, foot))
		return foot
	case sourcesBusy:
		title(tr("addonsrc_title"))
		y += r.s(20)
		line(r.small, r.wrap(r.small, tr("addonsrc_looking"), wide), cream)
	case sourcesAsking:
		a := v.asked
		title(fmt.Sprintf(tr("addonsrc_trust_s"), a.Name))
		checked := tr("addonsrc_unchecked")
		if a.Checked {
			checked = tr("addonsrc_checked")
		}
		// The address is no smaller than the name and is never cut short unsaid: the name is whatever
		// the source's keeper calls it.
		address := r.breakAddress(r.body, a.Address, wide, 2)
		words := []struct {
			text string
			c    color.RGBA
		}{{fmt.Sprintf(tr("addonsrc_count_d"), a.Addons), dim}, {tr("addonsrc_trust_note"), cream},
			{fmt.Sprintf(tr("addonsrc_key_s"), keyGroups(a.Fingerprint())) + "  ·  " + checked, dim}}
		if a.KeyChanged {
			words[0].text, words[0].c = tr("addonsrc_changed"), danger
		}
		// In the smaller type when the larger would run into the buttons.
		face, gap := r.tiny, r.s(8)
		high := len(address)*r.body.Metrics().Height.Ceil() + gap*len(words)
		for _, w := range words {
			high += len(r.wrap(face, w.text, wide)) * face.Metrics().Height.Ceil()
		}
		if y+high > foot {
			face = r.micro
		}
		line(r.body, address, cream)
		for _, w := range words {
			y += gap
			line(face, r.wrap(face, w.text, wide), w.c)
		}
	default:
		title(tr("addonsrc_title"))
		said, c := tr("addonsrc_intro")+" "+tr("addonsrc_tap"), dim
		if i := slices.IndexFunc(v.list, func(s addons.SourceState) bool { return s.OtherKey && !s.Off }); i >= 0 {
			said, c = r.fit(r.tiny, v.list[i].Name, wide/2)+": "+tr("addonsrc_new_key"), danger
		}
		if v.said != "" {
			said, c = v.said, cream
			if v.bad {
				c = danger
			}
		}
		words := r.wrap(r.tiny, said, wide)
		below := foot - len(words)*r.tiny.Metrics().Height.Ceil()
		high := r.s(54)
		if n := len(v.list); n > 0 {
			high = min(high, (below-y)/n)
		}
		for _, src := range v.list {
			r.sourceLine(src, y, high, wide)
			hits = append(hits, sourcesHit{at: image.Rect(r.margin, y, r.w-r.margin, y+high), id: src.ID})
			y += high
		}
		y = max(y, below)
		line(r.tiny, words, c)
	}
	r.sourcesDrawn(hits, 0)
	return y
}

// sourceLine is one source in the list: its name, its address, and how it stands.
func (r *renderer) sourceLine(src addons.SourceState, top, high, wide int) {
	said, c := fmt.Sprintf(tr("addonsrc_count_d"), src.Addons), dim
	switch {
	case src.Off:
		said = tr("addonsrc_off")
	case src.OtherKey:
		said, c = tr("addonsrc_failed"), danger
	case src.Problem != "" || !src.Have:
		said = tr("addonsrc_failed")
	}
	face := r.small
	if face.Metrics().Height.Ceil() > high {
		face = r.tiny
	}
	base := top + high/2 + face.Metrics().Ascent.Ceil()/2 - r.s(2)
	gap := r.s(18)
	said = r.fit(r.tiny, said, wide/3)
	sw := r.width(r.tiny, said)
	r.text(r.tiny, said, r.margin+wide-sw, base, c)
	name := r.fit(face, src.Name, wide/3)
	nw := r.width(face, name)
	r.text(face, name, r.margin, base, cream)
	r.text(r.tiny, r.fit(r.tiny, src.Address, wide-sw-nw-2*gap), r.margin+nw+gap, base, dim)
}

// breakAddress breaks an address, which has no spaces, into at most the lines given; a longer one ends
// in an ellipsis, so it always starts with the host it is at.
func (r *paint) breakAddress(face font.Face, s string, w, most int) []string {
	var lines []string
	for s != "" {
		n := len(s)
		for n > 1 && r.width(face, s[:n]) > w {
			n--
		}
		if len(lines) == most-1 && n < len(s) {
			return append(lines, r.fit(face, s, w))
		}
		lines, s = append(lines, s[:n]), s[n:]
	}
	return lines
}

// keyGroups is a key's fingerprint in groups of four, to be compared by eye.
func keyGroups(print string) string {
	var b strings.Builder
	for i, c := range print {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}
