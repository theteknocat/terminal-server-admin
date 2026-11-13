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

// Creating a database in the demo: n, a name, Next, Create; the password shows once and never reaches the job output.
func TestCreateDatabase(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if a.modal == nil || len(a.modal.inputs) != 2 {
		t.Fatal("n should open the new database dialog")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("mementopoodles")})
	if r := a.modal.live(); r.ready {
		t.Fatal("an existing database name must be refused")
	}
	for range "mementopoodles" {
		a.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("shop")})
	checkFrame(t, a, "new database")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.modal == nil || !strings.Contains(a.modal.title, "shop") {
		t.Fatal("Next should show the SQL review")
	}
	if v := ansi.Strip(a.View()); !strings.Contains(v, "GRANT ALL PRIVILEGES ON `shop`.*") || !strings.Contains(v, "••••••") {
		t.Fatalf("review should show the masked SQL:\n%s", v)
	}
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if a.modal == nil || a.modal.title != "Database created" {
		t.Fatalf("password dialog not shown: %+v", a.modal)
	}
	var pw string
	for _, l := range a.modal.body {
		if s := strings.TrimSpace(ansi.Strip(l)); len(s) == 24 && !strings.Contains(s, " ") {
			pw = s
		}
	}
	if pw == "" {
		t.Fatal("no password in the dialog")
	}
	if strings.Contains(strings.Join(a.job.lines, "\n"), pw) {
		t.Fatal("the password must never be in the job output")
	}
	checkFrame(t, a, "password")
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.dbs.DBs[0].Name != "shop" {
		t.Fatal("the new database should be listed")
	}
}

// Deleting in the demo: D, the dialog describes it, buttons stay off until the name is typed, Delete only removes it.
func TestDeleteDatabase(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	pick := func(name string) {
		for a.dbCur = 0; a.dbs.DBs[a.dbCur].Name != name; a.dbCur++ {
		}
	}
	key := func(s string) tea.Cmd {
		var m tea.KeyMsg
		switch s {
		case "tab", "right", "enter", "esc", "space":
			m = map[string]tea.KeyMsg{"tab": {Type: tea.KeyTab}, "right": {Type: tea.KeyRight}, "enter": {Type: tea.KeyEnter}, "esc": {Type: tea.KeyEsc}, "space": spaceKey}[s]
		default:
			m = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
		}
		_, cmd := a.Update(m)
		return cmd
	}
	pick("lechiencollars")
	key("D")
	if a.dbd == nil {
		t.Fatal("D should open the delete dialog")
	}
	checkFrame(t, a, "delete database")
	v := ansi.Strip(a.View())
	for _, want := range []string{"341 tables", "lechiencollars.ca (the link is removed)", "lechien@127.0.0.1", "Also delete its backups", "Backup and delete", "Delete only"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	key("esc")
	pick("scratch")
	key("D")
	if v := ansi.Strip(a.View()); !strings.Contains(v, "empty (no tables)") && !strings.Contains(v, "3 tables") {
		t.Fatalf("contents line missing:\n%s", v)
	}
	key("tab") // to the buttons without typing: nothing may run
	key("right")
	key("enter")
	if a.dbd == nil || a.job != nil && a.job.title == "Delete database scratch" {
		t.Fatal("must not delete before the name is typed")
	}
	a.dbd.at = 0 // back to the confirm field
	a.dbd.focus()
	key("scratch")
	key("tab")
	a.dbd.btn = 1 // Delete only
	drive(a, key("enter"))
	for _, d := range a.dbs.DBs {
		if d.Name == "scratch" {
			t.Fatal("scratch should be gone")
		}
	}
	pick("princessfarms") // an orphan set: only its backups go
	key("D")
	if v := ansi.Strip(a.View()); !strings.Contains(v, "Delete the backups of princessfarms") || strings.Contains(v, "Backup and delete") {
		t.Fatalf("orphan dialog:\n%s", v)
	}
}

// Back up now and download in the demo: b adds a tsa dump; enter on a backup stages it and shows the scp command.
func TestBackupAndDownload(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	n := len(a.dbs.DBs[0].Backups)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	if a.modal == nil || !strings.Contains(ansi.Strip(a.View()), "deleted after 24 h") {
		t.Fatal("b should ask, warning about the 24 h life")
	}
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if b := a.dbs.DBs[0].Backups; len(b) != n+1 || b[0].Period != "tsa" {
		t.Fatalf("no new tsa backup: %d → %d", n, len(b))
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.modal == nil || a.modal.title != "Download backup" {
		t.Fatal("enter on a backup should offer the download")
	}
	checkFrame(t, a, "download")
	_, cmd = a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if a.modal == nil || a.modal.title != "Ready to download" || !strings.Contains(ansi.Strip(a.View()), "scp ") {
		t.Fatalf("scp command not shown: %+v", a.modal)
	}
	// on the Sites screen, b backs up the site's linked database
	a.modal = nil
	a.section = secSites
	for a.rows[a.siteCur].Domain != "mementopoodles.ca" {
		a.siteCur++
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	if a.modal == nil || a.modal.title != "Back up mementopoodles?" {
		t.Fatalf("Sites b: %+v", a.modal)
	}
}
