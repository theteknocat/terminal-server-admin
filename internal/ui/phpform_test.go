package ui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func press(a *App, keys ...string) {
	for _, k := range keys {
		var m tea.KeyPressMsg
		switch k {
		case "enter":
			m = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "tab":
			m = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			m = tea.KeyPressMsg{Code: tea.KeyDown}
		case "ctrl+s":
			m = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
		case "ctrl+f":
			m = tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}
		case "ctrl+r":
			m = tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
		case "ctrl+a":
			m = tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
		case "backspace":
			m = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			m = typed(k)
		}
		a.Update(m)
	}
}

func TestPHPFormReview(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secPHP, focusContent
	press(a, "e")
	if a.pf == nil {
		t.Fatal("e should open the form")
	}
	if os.Getenv("TSA_SHOW") != "" {
		t.Log("\n" + ansi.Strip(a.render()))
	}
	// memory limit 256 -> 512
	press(a, "backspace", "backspace", "backspace", "5", "1", "2")
	press(a, "ctrl+s")
	if a.pager == nil {
		t.Fatalf("review diff should open (msg %q)", a.pf.msg)
	}
	d := strings.Join(a.pager.lines, "\n")
	if !strings.Contains(d, "memory_limit = 512M") {
		t.Errorf("diff:\n%s", d)
	}
}

func TestEditorFindReplace(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	e := &editor{title: "php.ini", orig: ""}
	a.openEditor(e, "alpha\nbeta Foo\ngamma\nfoo again\n")
	press(a, "ctrl+f", "f", "o", "o")
	if l, c := e.cursorPos(); l != 1 || c != 5 {
		t.Errorf("first match should be line 1 col 5, got %d,%d", l, c)
	}
	press(a, "enter")
	if l, c := e.cursorPos(); l != 3 || c != 0 {
		t.Errorf("next match should be line 3 col 0, got %d,%d", l, c)
	}
	press(a, "enter") // wraps
	if l, _ := e.cursorPos(); l != 1 {
		t.Errorf("should wrap to line 1, got %d", l)
	}
	press(a, "ctrl+r", "tab", "b", "a", "r", "ctrl+a")
	if v := e.value(); v != "alpha\nbeta bar\ngamma\nbar again\n" {
		t.Errorf("replace all: %q", v)
	}
	press(a, "esc")
	if e.find != nil {
		t.Error("esc should close the bar")
	}
}

func TestEditorOpensAtTop(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	e := &editor{title: "x"}
	a.openEditor(e, strings.Repeat("a line that is here\n", 200))
	if l, c := e.cursorPos(); l != 0 || c != 0 {
		t.Errorf("cursor should open at the top, got line %d col %d", l, c)
	}
	if !strings.Contains(ansi.Strip(a.render()), "1 a line") {
		t.Error("view should start at line 1")
	}
}

func TestIconChoice(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	a.focus = focusMenu
	press(a, "I")
	if a.modal == nil || a.modal.title != "Icons" {
		t.Fatal("I should open the icon dialog")
	}
	if v := ansi.Strip(a.render()); !strings.Contains(v, "Nerd Font") || !strings.Contains(v, "") {
		t.Errorf("dialog should preview both sets:\n%s", v)
	}
	a.modal.pick(1)
	a.modal = nil
	if !a.nerd || !strings.Contains(a.render(), nerdIcons[1]) {
		t.Error("menu should use the nerd icons")
	}
	if v := a.render(); !strings.Contains(v, nerdServices["nginx"]) || strings.Contains(v, "✖") {
		t.Error("status strip should use the nerd service icons and marks")
	}
}
