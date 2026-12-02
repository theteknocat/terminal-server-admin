package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestDeleteSiteDialogAndFlow(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 44})
	a.section, a.focus = secSites, focusContent
	a.siteCur = siteIdx(a, "misc.peter-epp.dev")
	press(a, "D")
	if a.dd == nil {
		t.Fatal("D should open the delete dialog")
	}
	v := ansi.Strip(a.View())
	for _, want := range []string{"Delete misc.peter-epp.dev", "will be DELETED", "will NOT be deleted", "Also delete its files", "log files"} {
		if !strings.Contains(v, want) {
			t.Errorf("dialog should say %q:\n%s", want, v)
		}
	}
	// enter on the buttons without the confirmation text refuses
	a.dd.at = len(a.dd.order) - 1
	a.dd.btn = 0
	press(a, "enter")
	if a.dd == nil || !strings.Contains(a.dd.msg, "Type misc.peter-epp.dev") {
		t.Fatalf("it must refuse without the typed confirmation: %+v", a.dd)
	}
	// ticking the files option changes the warning and what must be typed
	a.dd.at = 0
	a.dd.focus()
	press(a, " ")
	v = ansi.Strip(a.View())
	if !a.dd.files || !strings.Contains(v, "WILL be deleted") || strings.Contains(v, "will NOT be deleted") || a.dd.expect() != "misc" {
		t.Errorf("with files ticked the dialog must say so and ask for the folder name (%q):\n%s", a.dd.expect(), v)
	}
	press(a, " ") // untick
	a.dd.at = 1
	a.dd.focus()
	for _, r := range "misc.peter-epp.dev" {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if !a.dd.confirmed() {
		t.Fatal("typing the domain confirms")
	}
	a.dd.at = len(a.dd.order) - 1
	a.dd.btn = 0
	n := len(a.rows)
	cmd := a.ddKey(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if a.dd != nil || len(a.rows) != n-1 || siteIdx(a, "misc.peter-epp.dev") >= 0 && a.rows[siteIdx(a, "misc.peter-epp.dev")].Domain == "misc.peter-epp.dev" {
		t.Errorf("the site should be gone (demo): %d -> %d rows", n, len(a.rows))
	}
}

func TestDeleteSiteGuards(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 44})
	a.section, a.focus = secSites, focusContent
	// two vhosts share one docroot: its files can't be deleted from either
	a.siteCur = siteIdx(a, "marina.example.com")
	press(a, "D")
	if a.dd == nil {
		t.Fatal("dialog should open")
	}
	if a.dd.dir != "" || !strings.Contains(a.dd.dirNote, "also used by") {
		t.Errorf("a shared docroot must not offer file deletion: dir %q note %q", a.dd.dir, a.dd.dirNote)
	}
	if v := ansi.Strip(a.View()); strings.Contains(v, "Also delete its files") || !strings.Contains(v, "will NOT be deleted") {
		t.Errorf("no files checkbox, and the files note stays:\n%s", v)
	}
	press(a, "esc")
	if a.dd != nil {
		t.Error("esc cancels")
	}
	// the catch-all server is not a site
	for i, r := range a.rows {
		if r.Default {
			a.siteCur = i
			press(a, "D")
			if a.dd != nil {
				t.Error("the default server must not be deletable")
			}
		}
	}
}
