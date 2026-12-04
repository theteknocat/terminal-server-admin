package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// typed is the key press for typing s (several runes at once arrive as one, as a terminal can send them).
func typed(s string) tea.KeyPressMsg {
	if r := []rune(s); len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: s}
	}
	return tea.KeyPressMsg{Code: tea.KeyExtended, Text: s}
}

func altKey(s string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: []rune(s)[0], Mod: tea.ModAlt} }

// Bubble Tea v2 calls the space bar "space": it must still type a space and still press what it pressed.
func TestSpace(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secSites, focusContent
	a.startEditor()
	before := a.editor.value()
	a.Update(typed(" "))
	if a.editor.value() != " "+before {
		t.Fatal("space must type a space in the editor")
	}
	a.editor = nil
	a.section, a.focus = secSites, focusContent
	a.Update(typed(" "))
	if a.modal == nil {
		t.Fatal("space on a site asks to toggle it")
	}
}

// A paste is typing: it reaches whatever field has the keyboard, and never acts as a shortcut.
func TestPaste(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	paste := func(s string) { a.Update(tea.PasteMsg{Content: s}) }

	a.section, a.focus = secSites, focusContent
	drain(a, a.loadDatabases()) // Sites loads them: nothing else may be left to start
	for _, s := range []string{"q", " ", "n", "enter", "esc"} {
		_, cmd := a.Update(tea.PasteMsg{Content: s})
		if cmd != nil || a.modal != nil || a.ns != nil || a.form != nil || a.focus != focusContent {
			t.Fatalf("pasting %q outside a field must do nothing", s)
		}
	}

	a.startEditor()
	before := a.editor.value()
	paste("one\r\ntwo ")
	if a.editor.value() != "one\ntwo "+before {
		t.Fatalf("editor paste: %q", a.editor.value()[:20])
	}
	a.editorKey(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	paste("listen")
	if a.editor.find.q.Value() != "listen" {
		t.Fatalf("find bar paste: %q", a.editor.find.q.Value())
	}
	a.editor = nil

	openFormFor(t, a, "peter-epp.dev")
	a.form.domain.SetValue("")
	paste("esc")
	if a.form == nil || a.modal != nil || !strings.Contains(a.form.domain.Value(), "esc") {
		t.Fatalf("form paste: %q", a.form.domain.Value())
	}
	a.form = nil

	a.section, a.focus = secDatabases, focusContent
	drain(a, a.loadDatabases())
	a.onKey("n")
	if a.modal == nil || len(a.modal.inputs) == 0 {
		t.Fatal("n should open the new database dialog")
	}
	paste("shop")
	if a.modal.inputs[0].Value() != "shop" {
		t.Fatalf("dialog paste: %q", a.modal.inputs[0].Value())
	}
}
