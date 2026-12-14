//go:build !dot && !spot

package display

import "testing"

// The alarm sheet's keypad (alarm_sheet.go) takes the code that disarms the house, and it comes up over
// whatever the screen was showing, a voice turn included (alarm_wake.go). No ring and no dock goes over
// it: the frame that has the sheet up is a frame that no light of a turn goes over (turnLightBlocked).
func TestAlarmSheetBlocksTheTurnLight(t *testing.T) {
	s := scene{dashAlarm: &alarmView{keypad: true, alert: true}}
	if !turnLightBlocked(s) {
		t.Error("the alarm sheet is up and the turn's light is not blocked")
	}
	if light, words := cueOver(scene{cue: "replying", dashAlarm: s.dashAlarm}); light || words {
		t.Errorf("a cue's light %v and words %v over the alarm keypad", light, words)
	}
	if turnLightBlocked(scene{}) {
		t.Error("a plain page is blocked")
	}

	// The dock: a talk that has brought a page, then the frame that has the alarm sheet up. The dock is
	// out from the next frame, the turn is the turn's, and no page is held for it.
	h := newDockFrames(t, "jarvis", true)
	h.talk(dockKinds[0])
	h.s.dashAlarm = s.dashAlarm
	h.d.dockSeen(&h.s)
	next := h.frame(frameDt)
	if next.dock.out.State != dockNone || next.dock.page != "" || next.dock.out.Overlay {
		t.Errorf("alarm sheet up: dock %+v, page %q", next.dock.out, next.dock.page)
	}
	h.d.mu.Lock()
	pageUp := h.d.dock.pageUp
	h.d.mu.Unlock()
	if pageUp || dockHolds.Load() {
		t.Error("the dock holds a page under the alarm sheet")
	}
}
