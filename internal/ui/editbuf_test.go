package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBufEditing(t *testing.T) {
	var b buf
	b.set("  one\ntwo")
	b.moveTo(0, 5)
	b.newline()
	if b.value() != "  one\n  \ntwo" || b.row != 1 || b.col != 2 {
		t.Errorf("newline keeps indent: %q at %d,%d", b.value(), b.row, b.col)
	}
	b.insert("a\nb\nc")
	if b.value() != "  one\n  a\nb\nc\ntwo" || b.row != 3 || b.col != 1 {
		t.Errorf("multi-line insert: %q at %d,%d", b.value(), b.row, b.col)
	}
	b.moveTo(2, 0)
	b.backspace()
	if b.value() != "  one\n  ab\nc\ntwo" || b.row != 1 || b.col != 3 {
		t.Errorf("backspace joins lines: %q at %d,%d", b.value(), b.row, b.col)
	}
	b.moveTo(1, 4)
	b.del()
	if b.value() != "  one\n  abc\ntwo" {
		t.Errorf("delete at end joins: %q", b.value())
	}
}

func TestEditorSpeedAndColour(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	e := &editor{title: "php.ini", kind: "ini"}
	a.openEditor(e, "[PHP]\n; a comment\nmemory_limit = 128M\ndisplay_errors = Off\ndate.timezone = \"UTC\"\n"+strings.Repeat("; some comment line in php.ini that is moderately long\nmemory_limit = 128M\n", 950))
	if !strings.Contains(a.View(), "\x1b[") {
		t.Error("expected coloured output")
	}
	v := ansi.Strip(a.View())
	if !strings.Contains(v, "1 [PHP]") || !strings.Contains(v, "memory_limit = 128M") {
		t.Errorf("view:\n%s", v)
	}
	start := time.Now()
	for i := 0; i < 50; i++ {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
		_ = a.View()
	}
	per := time.Since(start) / 50
	t.Logf("1900 lines: %v per keypress+view", per)
	if per > 8*time.Millisecond {
		t.Errorf("typing is too slow: %v", per)
	}
}

func TestEditorAltArrowsPage(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	e := &editor{title: "x"}
	a.openEditor(e, strings.Repeat("line\n", 200))
	a.Update(tea.KeyMsg{Type: tea.KeyDown, Alt: true})
	if e.b.row != e.rows() {
		t.Errorf("alt+down should move one page (%d rows), got row %d", e.rows(), e.b.row)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyUp, Alt: true})
	if e.b.row != 0 {
		t.Errorf("alt+up should move back, got row %d", e.b.row)
	}
}
