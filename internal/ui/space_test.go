package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSpaceKey(t *testing.T) {
	if s := (tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}).String(); s != "space" {
		t.Fatalf("space key reports %q", s)
	}
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if a.modal == nil {
		t.Fatal("space should open the enable/disable dialog")
	}
}

func TestFormSaveDisabledWithoutChanges(t *testing.T) {
	a := loadedApp(t)
	for _, d := range []string{"misc.peter-epp.dev", "ai-for-dummies.info", "peter-epp.dev", "marina.example.com"} {
		openFormFor(t, a, d)
		if !a.nothingToSave() {
			a.form, a.pager, a.modal = nil, nil, nil
			continue
		}
		a.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if a.form == nil || a.pager != nil || a.modal != nil || a.form.msg != "" {
			t.Fatalf("%s: with nothing to save ctrl+s must do nothing, and add no message", d)
		}
		if a.form.phpSite() {
			a.form.pUpload.SetValue("8")
		} else {
			a.form.docroot.SetValue(a.form.docroot.Value() + "x")
		}
		if a.nothingToSave() {
			t.Fatal("an edit must enable saving")
		}
		return
	}
	t.Fatal("no demo site gave an unchanged form")
}

func TestDisabledSaveButtonIsSkipped(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev") // demo: unchanged, no renewal due
	if !a.nothingToSave() {
		t.Fatal("expected nothing to save")
	}
	for i := 0; i < 30 && a.form.cur() != stopButtons; i++ {
		a.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if a.form.cur() != stopButtons || a.form.btn != 1 {
		t.Fatalf("focus should land on Edit manually, got stop=%v btn=%d", a.form.cur(), a.form.btn)
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if a.form.btn != 1 {
		t.Fatal("left must not enter the disabled button")
	}
}
