package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestPHPScreen(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 50})
	a.section, a.focus = secPHP, focusContent
	v := ansi.Strip(a.View())
	for _, want := range []string{"PHP 8.3.36", "memory_limit", "256M", "America/Toronto", "max_input_time", "-1  (default)", "Extensions (", "opcache.enable"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q", want)
		}
	}
	if os.Getenv("TSA_SHOW") != "" {
		t.Log("\n" + v)
	}
}
