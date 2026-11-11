package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestButtonKeys(t *testing.T) {
	for _, set := range [][]string{
		{"Allow", "Cancel"}, {"Unblock", "Allow always", "Cancel"}, {"Renew", "Force renew", "Cancel"}, {"View output", "Close"},
		{"Continue anyway", "Back"}, {"Keep editing", "Discard"}, {"Open editor", "Help", "Close"}, {"Close", "Cancel"}, {"Show details", "Close"},
	} {
		keys := buttonKeys(set)
		seen := map[rune]bool{}
		for i, k := range keys {
			if k == 0 || seen[k] || !strings.ContainsRune(strings.ToLower(set[i]), k) {
				t.Errorf("%v: bad key %q for %q (keys %q)", set, k, set[i], string(keys))
			}
			seen[k] = true
		}
	}
	if k := buttonKeys([]string{"Allow", "Cancel"}); k[0] != 'a' || k[1] != 'c' {
		t.Errorf("first letters expected, got %q", string(k))
	}
	if k := buttonKeys([]string{"Close", "Cancel"}); k[1] != 'a' { // C is taken: the next free letter
		t.Errorf("a clash takes the next free letter, got %q", string(k))
	}
}

func TestModalButtonShortcuts(t *testing.T) {
	a := loadedApp(t)
	got := -1
	a.modal = &modal{title: "x", buttons: []string{"Unblock", "Allow always", "Cancel"}, pick: func(i int) tea.Cmd { got = i; return nil }}
	if v := ansi.Strip(a.modalView()); strings.Contains(v, "esc") || strings.Contains(v, "enter") {
		t.Errorf("a dialog's buttons replace its footer hints:\n%s", v)
	}
	a.onKey("A") // bare letter, any case
	if got != 1 || a.modal != nil {
		t.Fatalf("a should press Allow always: got %d, modal %v", got, a.modal != nil)
	}

	// with fields: a bare letter types while a field has the keyboard; alt+letter presses a button from anywhere;
	// once Tab has moved onto the buttons the bare letter presses them too
	got = -1
	m := &modal{title: "y", buttons: []string{"Allow", "Cancel"}, inputs: []textinput.Model{textinput.New()}, labels: []string{"Address"},
		pick: func(i int) tea.Cmd { got = i; return nil }}
	m.focusInput(0)
	a.modal = m
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if got != -1 || m.inputs[0].Value() != "c" {
		t.Fatalf("a bare letter must type while a field has the keyboard: got %d value %q", got, m.inputs[0].Value())
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab}) // out of the only field onto the buttons
	if !m.onBtn {
		t.Fatal("tab should reach the buttons")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if got != 1 || a.modal != nil || m.inputs[0].Value() != "c" {
		t.Fatalf("on the buttons a bare c should press Cancel without typing: got %d value %q", got, m.inputs[0].Value())
	}

	got = -1
	m2 := &modal{title: "z", buttons: []string{"Allow", "Cancel"}, inputs: []textinput.Model{textinput.New()}, labels: []string{"Address"},
		pick: func(i int) tea.Cmd { got = i; return nil }}
	m2.focusInput(0)
	a.modal = m2
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c"), Alt: true})
	if got != 1 || m2.inputs[0].Value() != "" {
		t.Fatalf("alt+c presses Cancel from a field without typing: got %d value %q", got, m2.inputs[0].Value())
	}
}
