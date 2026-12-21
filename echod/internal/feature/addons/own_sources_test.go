package addons

import (
	"context"
	"errors"
	"testing"
)

// An add-on of the owner's own and the add-on sources are two ways to the device and stand side by side:
// an added source's add-on and one of the owner's own run together, the own one is no source's and
// shows none, and it cannot take an id any source lists, whether the source is the original's or one
// the owner added.
func TestOwnAndAddedSourcesStandSideBySide(t *testing.T) {
	r, h := ownRig(t)
	w := r.web()
	s := r.source(w, "Garden add-ons", "owner/garden")
	s.serve(1, entry("garden", r.quiet("garden", "1.0.0")))
	s.add()

	// An id an added source lists is not for an add-on of one's own, as one the original lists is not.
	h.put(t, entry("garden", r.quiet("garden", "9.9.9")))
	if err := r.m.LookOwn(context.Background(), ownURL); !errors.Is(err, ErrOwnInCatalog) {
		t.Fatalf("an entry under an added source's id: %v", err)
	}

	// Both ways install, and run beside each other.
	h.put(t, entry("mine", r.quiet("mine", "0.1.0")))
	installOwn(t, r)
	if err := r.installFrom(s.id(), "garden"); err != nil {
		t.Fatal(err)
	}
	r.waitState("mine", StateRunning)
	r.waitState("garden", StateRunning)
	for _, st := range r.m.Installed() {
		switch st.ID {
		case "mine":
			if !st.Own || st.Source.ID != "" || st.Update != nil {
				t.Errorf("the add-on of one's own: %+v", st)
			}
		case "garden":
			if st.Own || st.Source.ID != s.id() {
				t.Errorf("the source's add-on: %+v", st)
			}
		}
	}

	// The source comes to list the id of the owner's own: it stays theirs, and says so.
	s.serve(2, entry("garden", r.quiet("garden", "1.0.0")), entry("mine", r.quiet("mine", "1.0.0")))
	if err := r.m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, st := range r.m.Installed() {
		if st.ID == "mine" && (!st.Own || !st.InCatalog || st.Update != nil) {
			t.Errorf("after the source listed it: %+v", st)
		}
	}
}
