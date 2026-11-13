package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The demo data must load (a missing source once left the screen on "Reading databases" for good), and the long
// backup list must scroll with the arrows once Tab gives it the keyboard.
func TestDatabasesScreen(t *testing.T) {
	for _, nerd := range []bool{false, true} {
		a := loadedApp(t)
		a.nerd = nerd
		a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		a.section, a.focus = secDatabases, focusContent
		cmd := a.ensureDatabases()
		if cmd == nil {
			t.Fatal("databases did not start loading")
		}
		a.Update(cmd())
		checkFrame(t, a, "databases")
		v := ansi.Strip(a.View())
		if !strings.Contains(v, "mementopoodles") || strings.Contains(v, "Reading databases") {
			t.Fatalf("demo databases not shown:\n%s", v)
		}
		if strings.Contains(v, "monthly") && !strings.Contains(v, "shown") {
			t.Fatal("the long list should be cut to a window")
		}
		a.Update(tea.KeyMsg{Type: tea.KeyEnter})
		a.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if a.dbPane != 0 || a.focus != focusContent {
			t.Fatal("esc from the backups should go back to the databases, not the menu")
		}
		a.Update(tea.KeyMsg{Type: tea.KeyTab})
		if a.dbPane != 1 {
			t.Fatal("tab should move to the backups")
		}
		a.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
		a.Update(tea.KeyMsg{Type: tea.KeyTab})
		a.Update(tea.KeyMsg{Type: tea.KeyLeft})
		a.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if a.dbPane != 1 {
			t.Fatal("enter should open the backups")
		}
		for i := 0; i < 25; i++ {
			a.Update(tea.KeyMsg{Type: tea.KeyDown})
		}
		checkFrame(t, a, "databases scrolled")
		a.Update(tea.KeyMsg{Type: tea.KeyEsc})
		a.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if a.focus != focusMenu {
			t.Fatal("a second esc should reach the menu")
		}
		a.focus = focusContent
		a.dbPane = 1
		if v = ansi.Strip(a.View()); !strings.Contains(v, "monthly") {
			t.Fatalf("scrolling did not reach the last backups:\n%s", v)
		}
	}
}

// Linking in the demo: s opens the site picker, enter saves (demo runner), and both screens show the new link.
func TestDatabaseLinks(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	for a.dbs.DBs[a.dbCur].Name != "scratch" {
		a.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if a.picker == nil {
		t.Fatal("s should open the site picker")
	}
	for !strings.HasSuffix(a.picker.items[a.picker.sel], "misc.peter-epp.dev") {
		a.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if got := a.dbs.Links.SitesOf("misc.peter-epp.dev"); len(got) != 1 || got[0] != "scratch" {
		t.Fatalf("link not saved: %v", got)
	}
	checkFrame(t, a, "databases linked")
	a.section = secSites
	for a.rows[a.siteCur].Domain != "misc.peter-epp.dev" {
		a.siteCur++
	}
	if v := ansi.Strip(a.View()); !strings.Contains(v, "scratch (backup none)") {
		t.Fatalf("Sites detail should show the linked database:\n%s", v)
	}
	// and back from the Sites screen: d lists the databases, scratch ticked; enter unlinks it
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if a.picker == nil {
		t.Fatal("d should open the database picker")
	}
	for !strings.HasSuffix(a.picker.items[a.picker.sel], "scratch") {
		a.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	if !strings.HasPrefix(a.picker.items[a.picker.sel], "✔") {
		t.Fatal("scratch should be ticked")
	}
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if len(a.dbs.Links.SitesOf("misc.peter-epp.dev")) != 0 {
		t.Fatal("unlink from the Sites screen not saved")
	}
}

// A long name goes on its own line, cut with …, and the dialog never outgrows a narrow screen.
func TestPickerLongName(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 72, Height: 20})
	long := strings.Repeat("very-long-database-name-", 4)
	a.picker = &picker{title: "Link database", lead: "Select site for", name: long, enter: "link/unlink", items: []string{"  " + long, "  short"}}
	checkFrame(t, a, "picker long name")
	v := ansi.Strip(a.View())
	for _, want := range []string{"Link database", "Select site for", "…", "↵ link/unlink", "esc cancel"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
}
