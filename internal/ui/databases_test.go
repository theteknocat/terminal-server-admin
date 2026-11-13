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

// Download in the demo: enter on an existing backup stages it and shows the scp command; e on Sites exports the site's database.
func TestDownloadAndSiteExport(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.modal == nil || a.modal.title != "Download backup" {
		t.Fatal("enter on a backup should offer the download")
	}
	checkFrame(t, a, "download")
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drive(a, cmd)
	if a.modal == nil || a.modal.title != "Ready to download" || !strings.Contains(ansi.Strip(a.View()), "scp ") {
		t.Fatalf("scp command not shown: %+v", a.modal)
	}
	a.modal = nil
	a.section = secSites
	for a.rows[a.siteCur].Domain != "mementopoodles.ca" {
		a.siteCur++
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	if a.modal == nil || a.modal.title != "Export mementopoodles?" {
		t.Fatalf("Sites e: %+v", a.modal)
	}
}

// Export and import in the demo: e stages a dump; i offers uploads and backups, and runs only once the name is typed.
func TestExportImport(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secDatabases, focusContent
	a.Update(a.ensureDatabases()())
	runes := func(s string) tea.Cmd { _, c := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}); return c }
	enter := func() tea.Cmd { _, c := a.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }
	runes("e")
	if a.modal == nil || a.modal.title != "Export mementopoodles?" {
		t.Fatalf("e: %+v", a.modal)
	}
	drive(a, enter())
	if a.modal == nil || a.modal.title != "Ready to download" {
		t.Fatalf("export should end with the scp command: %+v", a.modal)
	}
	a.modal = nil
	runes("i")
	if a.picker == nil || !strings.Contains(a.picker.items[0], "tsa-transfer") {
		t.Fatal("i should list the uploads first")
	}
	enter()
	if a.modal == nil || a.modal.title != "Import into mementopoodles" {
		t.Fatalf("import dialog: %+v", a.modal)
	}
	checkFrame(t, a, "import")
	if v := ansi.Strip(a.View()); !strings.Contains(v, "Replaces everything in mementopoodles") {
		t.Fatalf("must say what it replaces:\n%s", v)
	}
	if cmd := enter(); cmd != nil || a.job != nil && strings.HasPrefix(a.job.title, "Import") {
		t.Fatal("must not import before the name is typed")
	}
	if a.modal == nil {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
		enter()
	}
	runes("mementopoodles")
	drive(a, enter())
	if a.job == nil || a.job.title != "Import into mementopoodles" || a.job.running {
		t.Fatalf("import did not run: %+v", a.job)
	}
	// i on a selected backup restores it (first close the finished job's progress dialog)
	for i := 0; a.progressUp() && i < 3; i++ {
		a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	runes("i")
	if a.modal == nil || !strings.Contains(strings.Join(a.modal.body, " "), "From: tsa ") && !strings.Contains(strings.Join(a.modal.body, " "), "From: daily ") {
		t.Fatalf("restore dialog: %+v", a.modal)
	}
}
