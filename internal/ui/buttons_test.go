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

func TestDialogButtonLettersNeedTheButtonRow(t *testing.T) {
	// new site: letters type in the domain field; on the buttons, c cancels
	a := openNew(t)
	typeInto(a, "c")
	if a.ns == nil || a.ns.domain.Value() != "c" {
		t.Fatal("a letter must type in the domain field")
	}
	a.ns.focus = len(a.ns.order) - 1 // the buttons
	a.ns.syncFocus()
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if a.ns != nil && a.modal == nil {
		t.Fatal("c on the buttons should cancel (asking first, since something was typed)")
	}

	// block dialog: the same rule, and Block stays off until the check passes
	b := fwApp(t)
	b.openBan("", "", "manual")
	b.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if b.bd == nil || b.bd.target.Value() != "c" {
		t.Fatal("a letter types in the address field")
	}
	b.bd.at = b.bd.stops() - 1
	b.bd.focus()
	b.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")}) // Block is disabled for "c": nothing happens
	if b.bd == nil || b.job != nil {
		t.Fatal("a disabled button must ignore its letter")
	}
	b.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if b.bd != nil {
		t.Fatal("c on the buttons cancels the Block dialog")
	}
}

func TestPagerButtons(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	edited := false
	a.pager = &pager{title: "Config · x.conf", lines: []string{"server {", "}"}, edit: func() tea.Cmd { edited = true; return nil }}
	v := ansi.Strip(a.pagerView())
	for _, want := range []string{"Edit", "Close", "scroll"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing from the viewer's footer:\n%s", want, v)
		}
	}
	if strings.Contains(v, "esc close") {
		t.Error("esc is unlabelled: no 'esc close' hint")
	}
	a.onKey("enter") // the viewer starts on Close
	if a.pager != nil || edited {
		t.Fatalf("enter should close the viewer, not edit: pager=%v edited=%v", a.pager != nil, edited)
	}
	a.pager = &pager{title: "Config", lines: []string{"x"}, edit: func() tea.Cmd { edited = true; return nil }}
	a.onKey("e")
	if !edited || a.pager != nil {
		t.Fatal("e (the Edit button's letter) should edit")
	}

	// a review keeps its own buttons and the first letter of each works
	picked := -1
	a.pager = &pager{title: "Review", lines: []string{"+x"}, diff: true, buttons: []string{"Apply", "Discard"}, pick: func(i int) tea.Cmd { picked = i; return nil }}
	a.onKey("d")
	if picked != 1 || a.pager != nil {
		t.Fatalf("d should press Discard, got %d", picked)
	}
}
