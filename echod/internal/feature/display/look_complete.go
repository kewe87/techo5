//go:build !dot

package display

import (
	"log/slog"
	"slices"
	"strings"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// A complete look: an add-on that brings both a skin and a look for the turn can be put on as one. It is no
// setting of its own: it is on while both the skin and the turn screen are that add-on's, so changing either
// alone is the owner's own choice again.

// completeLook is an add-on's skin and turn look.
type completeLook struct {
	label string
	skin  skinChoice
	turn  turnStyle
}

// completeLooks is the add-ons that have both among skins and turns, in the order of their skins; none on a
// screen without either setting.
func completeLooks(skins []skinChoice, turns []turnStyle) []completeLook {
	if !hasSkins || !hasEqualizer || !hasMicrophone() {
		return nil
	}
	var out []completeLook
	for _, s := range skins {
		id, ok := strings.CutPrefix(s.value, addonSkinPrefix)
		if !ok {
			continue
		}
		if i := slices.IndexFunc(turns, func(t turnStyle) bool { return t.value == addonStylePrefix+id }); i >= 0 {
			out = append(out, completeLook{label: s.label, skin: s, turn: turns[i]})
		}
	}
	return out
}

func completeLooksNow() []completeLook { return completeLooks(skinList(), allTurnStyles()) }

// completeLookIn is the place in looks of the one that is on, or -1 for the owner's own choice.
func completeLookIn(looks []completeLook) int {
	c := config.Get().Screen
	return slices.IndexFunc(looks, func(l completeLook) bool { return l.skin.value == c.Skin && l.turn.value == c.TurnStyle })
}

// completeLookRows is the setting, where an add-on brings a complete look.
func completeLookRows() []settingRow {
	looks := completeLooksNow()
	if len(looks) == 0 {
		return nil
	}
	now := tr("own_choice")
	if i := completeLookIn(looks); i >= 0 {
		now = looks[i].label
	}
	return []settingRow{{id: "completelook", label: tr("complete_look"), sub: tr("complete_look_sub"), kind: ctlChoice, value: now}}
}

// completeLookPicker is the setting's list: the owner's own choice, then the looks.
func completeLookPicker() (pickerView, bool) {
	looks := completeLooksNow()
	p := pickerView{title: tr("complete_look"), opts: []string{tr("own_choice")}, cur: completeLookIn(looks) + 1}
	for _, l := range looks {
		p.opts = append(p.opts, l.label)
	}
	return p, len(looks) > 0
}

// setCompleteLook puts on the look labeled label, or with own the skin and the turn screen the owner had before
// the first one. By the label, as a skin is: an add-on can come or go between the list and the tap.
func setCompleteLook(skinSel, turnSel *esphome.Select, own bool, label string) {
	looks := completeLooksNow()
	on := completeLookIn(looks)
	w := config.Set().Screen()
	var err error
	if own {
		if on < 0 {
			return
		}
		err = w.OwnLook()
	} else {
		i := slices.IndexFunc(looks, func(l completeLook) bool { return l.label == label })
		if i < 0 || i == on {
			return
		}
		err = w.CompleteLook(looks[i].skin.value, looks[i].turn.value, on < 0)
	}
	if err != nil {
		slog.Error("saving the complete look failed", "err", err)
		return
	}
	skinKeptDrop()
	if skinSel != nil {
		skinSel.Set(skinChosen().label)
	}
	if turnSel != nil {
		turnSel.Set(currentTurnStyle().label)
	}
}
