package ui

import (
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"tsa/internal/db"
)

// openCreateDB asks for the new database's name and its user's (empty = the database name).
func (a *App) openCreateDB() {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	m := &modal{title: "New database", buttons: []string{"Next", "Cancel"}, labels: []string{"Database", "User"},
		body:   []string{"Creates the database (utf8mb4) and a user with all", "privileges on it alone (not GRANT), at " + db.AppHost + "."},
		inputs: []textinput.Model{newInput("", 36, 64), newInput("", 36, 80)}}
	m.inputs[1].Placeholder = "same as the database"
	m.focusInput(0)
	m.live = func() ckResult { r, _, _ := a.createCheck(m.inputs[0].Value(), m.inputs[1].Value()); return r }
	m.pick = func(i int) tea.Cmd {
		if r, name, user := a.createCheck(m.inputs[0].Value(), m.inputs[1].Value()); i == 0 && r.ready {
			a.askCreateDB(name, user)
		}
		return nil
	}
	a.modal = m
}

// createCheck judges the fields as they are typed. The job checks again on the server (a user with no privileges on any
// database is invisible here).
func (a *App) createCheck(name, user string) (ckResult, string, string) {
	name, user = strings.TrimSpace(name), strings.TrimSpace(user)
	if user == "" {
		user = name
	}
	bad := func(s string) (ckResult, string, string) {
		return ckResult{lines: []string{fg(cRed).Render(s)}, bad: true}, name, user
	}
	switch {
	case name == "":
		return ckResult{lines: []string{fg(cMute).Render("Letters, digits and _ only.")}}, name, user
	case !db.ValidName(name):
		return bad("Database: letters, digits and _ only (up to 64).")
	case !db.ValidUser(user):
		return bad("User: letters, digits, _ and - only (up to 80).")
	}
	var note []string
	if a.dbs != nil {
		for _, d := range a.dbs.DBs {
			if d.Name == name && !d.Orphan {
				return bad("Database " + name + " already exists.")
			}
			if d.Name == name {
				note = append(note, fg(cAmber).Render("Old backups exist under this name (they stay apart)."))
			}
			for _, u := range d.Users {
				if u == user+"@"+db.AppHost {
					return bad("User " + u + " already exists (on " + d.Name + ").")
				}
			}
		}
	}
	return ckResult{lines: append([]string{fg(cGreen).Render("✔ ") + fg(cMute).Render("user "+user+"@"+db.AppHost)}, note...), ready: true}, name, user
}

// askCreateDB shows the SQL (password masked) before anything runs.
func (a *App) askCreateDB(name, user string) {
	body := []string{fg(cMute).Render("Runs as root through mariadb:"), ""}
	for _, l := range strings.Split(strings.TrimSpace(db.CreateSQL(name, user, "••••••")), "\n") {
		body = append(body, "  "+l)
	}
	body = append(body, "", fg(cMute).Render("The password is generated now and shown once, never saved."))
	a.modal = &modal{title: "Create database " + name + "?", buttons: []string{"Create", "Cancel"}, body: body,
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			return a.createDB(name, user)
		}}
}

// createDB writes the SQL with the password to a root-only file in /run (never a command line or the job output),
// runs the job, and on success shows the password once.
func (a *App) createDB(name, user string) tea.Cmd {
	pw := db.GenPassword()
	path := "/run/tsa-newdb.sql" // never written in demo mode
	var cleanup func()
	if !a.opts.Demo {
		f, err := os.CreateTemp("/run", "tsa-newdb-*.sql") // mode 0600, root's
		if err != nil {
			a.note("Could not write the SQL file: " + err.Error())
			return nil
		}
		path = f.Name()
		_, err = f.WriteString(db.CreateSQL(name, user, pw))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		cleanup = func() { os.Remove(path) } // the script removes it too; this covers a job that never started
		if err != nil {
			cleanup()
			a.note("Could not write the SQL file: " + err.Error())
			return nil
		}
	}
	return a.run(jobSpec{title: "Create database " + name, target: "db:" + name, okMsg: "Created database " + name,
		script: db.CreateScript(name, user, path), cleanup: cleanup,
		show: "mariadb < " + path + "   (" + strings.ReplaceAll(strings.TrimSpace(db.CreateSQL(name, user, "••••••")), "\n", " ") + ")",
		onOK: func() tea.Cmd {
			a.showPassword(name, user, pw, false)
			if a.opts.Demo && a.dbs != nil { // the demo data is fixed: add it by hand
				a.dbs.DBs = append([]db.DB{{Name: name, Charset: "utf8mb4", Users: []string{user + "@" + db.AppHost}}}, a.dbs.DBs...)
				return nil
			}
			a.dbs = nil
			return a.loadDatabases()
		}})
}

// showPassword is the one time the password is on screen. c sends it to the clipboard with OSC 52, which the terminal
// may or may not allow and never confirms, so the dialog says "sent", and selecting it by hand is the fallback.
func (a *App) showPassword(name, user, pw string, sent bool) {
	body := []string{"Database " + name + " and user " + user + "@" + db.AppHost + " are ready.", "",
		fg(cMute).Render("Password (shown once, never saved):"), "", "  " + fg(cText).Bold(true).Render(pw), ""}
	if sent {
		body = append(body, fg(cGreen).Render("Sent to clipboard."))
	} else {
		body = append(body, fg(cMute).Render("c copies (if your terminal allows), or select it yourself"))
	}
	a.modal = &modal{title: "Database created", buttons: []string{"Copy", "Link to site", "Done"}, body: body,
		pick: func(i int) tea.Cmd {
			switch i {
			case 0:
				termenv.Copy(pw)
				a.showPassword(name, user, pw, true)
			case 1:
				a.linkNew(name)
			}
			return nil
		}}
}

// linkNew opens the site picker for a database just created (the reload that brings it in has usually arrived by now).
func (a *App) linkNew(name string) {
	if a.dbs != nil {
		for i, d := range a.dbs.DBs {
			if d.Name == name && !d.Orphan {
				a.dbCur, a.dbPane = i, 0
				a.openLinkPicker()
				return
			}
		}
	}
	a.note("Still loading: press s on " + name + " to link it")
}
