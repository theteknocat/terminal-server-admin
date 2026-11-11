package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func TestToastFloatsAndFades(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.note("Writes are disabled in --dry-run / fixture mode")
	lines := strings.Split(ansi.Strip(a.View()), "\n")
	if len(lines) != a.h {
		t.Fatalf("screen height %d, want %d", len(lines), a.h)
	}
	for i, l := range lines {
		if lipgloss.Width(l) != a.w {
			t.Fatalf("row %d is %d wide, want %d: %q", i, lipgloss.Width(l), a.w, l)
		}
	}
	top := strings.Join(lines[:10], "\n")
	foot := strings.Join(lines[len(lines)-footerRows:], "\n")
	if !strings.Contains(top, "Writes are disabled") || strings.Contains(foot, "Writes are disabled") {
		t.Fatalf("the toast belongs at the top right, not in the footer:\n%s\n---\n%s", top, foot)
	}
	a.tick += 40
	if strings.Contains(ansi.Strip(a.View()), "Writes are disabled") {
		t.Fatal("the toast should have gone by itself")
	}
	a.alert("Can't open x.conf", "permission denied")
	if a.modal == nil || !strings.Contains(ansi.Strip(a.View()), "permission denied") {
		t.Fatal("an error is a dialog")
	}
}
