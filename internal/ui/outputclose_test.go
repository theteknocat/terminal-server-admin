package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The output overlay draws its Close button focused, so enter has to press it.
func TestEnterClosesOutput(t *testing.T) {
	a := loadedApp(t)
	for _, running := range []bool{false, true} {
		a.job, a.showLog = &job{title: "x", lines: []string{"$ x"}, running: running}, true
		if a.onKey("enter"); a.showLog {
			t.Errorf("running=%v: enter must close the output", running)
		}
	}
}

// A manual edit keeps the editor open until the save succeeds: the progress dialog and the output must be on top of it,
// on screen and for the keys.
func TestOutputOverEditor(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secSites, focusContent
	a.startEditor()
	if a.editor == nil {
		t.Fatal("no editor")
	}
	text := a.editor.value()
	enter := func() { a.Update(tea.KeyMsg{Type: tea.KeyEnter}) }

	a.job = &job{title: "Save x", lines: []string{"$ x"}, running: true, progress: true}
	if v := ansi.Strip(a.View()); !strings.Contains(v, "Show details") {
		t.Fatal("the progress dialog is hidden behind the editor")
	}
	enter() // Show details
	if v := ansi.Strip(a.View()); !a.showLog || !strings.Contains(v, "Output · Save x") {
		t.Fatalf("show details: showLog=%v", a.showLog)
	}
	a.job.running, a.job.err = false, errors.New("boom") // failed: the editor stays
	enter()                                              // Close
	if a.showLog || a.editor == nil || a.editor.value() != text {
		t.Fatalf("enter must close the output and leave the text alone: showLog=%v", a.showLog)
	}
}
