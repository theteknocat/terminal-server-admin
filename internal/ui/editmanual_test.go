package ui

import "testing"

func TestEditManuallyAsksBeforeDroppingChanges(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	a.form.pUpload.SetValue("99")
	a.editManually()
	if a.modal == nil || a.form == nil || a.editor != nil {
		t.Fatalf("must ask first: modal=%+v", a.modal)
	}
	m := a.modal
	a.modal = nil
	if m.pick(0); a.form == nil || a.editor != nil {
		t.Fatal("keep editing keeps the form")
	}
	m.pick(1)
	if a.form != nil {
		t.Fatal("discard closes the form")
	}
	openFormFor(t, a, "peter-epp.dev")
	a.modal = nil
	if a.editManually(); a.modal != nil && a.modal.title == "Discard changes?" || a.form != nil {
		t.Fatal("an untouched form goes straight to the editor")
	}
}
