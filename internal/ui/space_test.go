package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSpaceKey(t *testing.T) {
	if s := (tea.KeyMsg{Type: tea.KeySpace}).String(); s != " " {
		t.Fatalf("space key reports %q", s)
	}
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.Update(tea.KeyMsg{Type: tea.KeySpace})
	if a.modal == nil {
		t.Fatal("space should open the enable/disable dialog")
	}
}
