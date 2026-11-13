package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/db"
)

// askExport dumps a database and stages the dump in the sudo user's ~/tsa-transfer in one job (e on the list).
func (a *App) askExport(d db.DB) {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	if d.Orphan || !db.ValidName(d.Name) {
		a.note("Nothing to export")
		return
	}
	who, home, ok := a.sudoUser()
	if !ok {
		a.alert("Can't export", "tsa doesn't know which account to copy it to (start it with sudo from your own account).")
		return
	}
	at := time.Now()
	src := db.DumpPath(dbBackupRoot, d.Name, at)
	stage, err := db.StageScript(dbBackupRoot, src, home, who)
	if err != nil {
		a.alert("Can't export", err.Error())
		return
	}
	dest := home + "/" + db.TransferDir + "/" + filepath.Base(src)
	a.modal = &modal{title: "Export " + d.Name + "?", buttons: []string{"Export", "Cancel"},
		body: []string{"Dumps " + d.Name + " (" + humanBytes(uint64(d.Bytes)) + ") and copies the dump to", filepath.Dir(dest) + ", then shows the command to fetch it.", "",
			fg(cAmber).Render("Both copies are deleted after 24 h.")},
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			return a.run(jobSpec{title: "Export " + d.Name, target: "db:" + d.Name, okMsg: "Exported " + d.Name,
				script: db.DumpScript(dbBackupRoot, d.Name, d.Bytes, at) + stage, show: "mariadb-dump " + d.Name + " | gzip, then install -m 600 -o " + who + " into " + filepath.Dir(dest),
				onOK: func() tea.Cmd { a.showFetch(dest, home, false); return nil }})
		}}
}

// importable is a file that can be imported: one the user put in ~/tsa-transfer, or a backup.
type importable struct {
	path, label string
}

// uploads lists the .sql/.sql.gz files in the sudo user's ~/tsa-transfer (newest first). The folder is opened as an
// os.Root so a symlink in it can't point the import at another file; only regular files are offered.
func (a *App) uploads() []importable {
	_, home, ok := a.sudoUser()
	if !ok {
		return nil
	}
	dir := home + "/" + db.TransferDir
	if a.opts.Demo {
		return []importable{{dir + "/shop-2026-11-01.sql.gz", "~/" + db.TransferDir + "/shop-2026-11-01.sql.gz  2M"}}
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer r.Close()
	f, err := r.Open(".")
	if err != nil {
		return nil
	}
	es, _ := f.ReadDir(-1)
	f.Close()
	type up struct {
		importable
		t time.Time
	}
	var ups []up
	for _, e := range es {
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || !(strings.HasSuffix(e.Name(), ".sql") || strings.HasSuffix(e.Name(), ".sql.gz")) {
			continue
		}
		ups = append(ups, up{importable{dir + "/" + e.Name(), "~/" + db.TransferDir + "/" + e.Name() + "  " + humanBytes(uint64(fi.Size()))}, fi.ModTime()})
	}
	sort.Slice(ups, func(i, j int) bool { return ups[i].t.After(ups[j].t) })
	out := make([]importable, len(ups))
	for i, u := range ups {
		out[i] = u.importable
	}
	return out
}

func backupPath(d db.DB, b db.Backup) string {
	return dbBackupRoot + "/" + b.Period + "/" + d.Name + "/" + b.File
}

func backupLabel(b db.Backup) string {
	return b.Period + " " + b.Time.Format("2006-01-02 15:04") + "  " + humanBytes(uint64(b.Size))
}

// openImport is i on the list: choose a file from ~/tsa-transfer or one of the database's backups.
func (a *App) openImport(d db.DB) {
	if d.Orphan {
		a.note("This database no longer exists: create it first (n), then import")
		return
	}
	choices := a.uploads()
	for _, b := range d.Backups {
		choices = append(choices, importable{backupPath(d, b), backupLabel(b)})
	}
	if len(choices) == 0 {
		a.note("Nothing to import: put a .sql or .sql.gz in ~/" + db.TransferDir + " (scp it there)")
		return
	}
	items := make([]string, len(choices))
	for i, c := range choices {
		items[i] = c.label
	}
	a.picker = &picker{title: "Import", lead: "Select a file to load into", name: d.Name, enter: "choose", items: items, pick: func(i int) tea.Cmd {
		a.picker = nil
		a.askImport(d, choices[i])
		return nil
	}}
}

// askImport says what an import replaces and wants the database name typed before it runs.
func (a *App) askImport(d db.DB, src importable) {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	at := time.Now()
	script, err := db.ImportScript(dbBackupRoot, d.Name, d.Charset, src.path, d.Bytes, at)
	if err != nil {
		a.alert("Can't import", err.Error())
		return
	}
	contents := humanBytes(uint64(d.Bytes)) + " in " + fmt.Sprint(d.Tables) + " tables"
	if d.Tables == 0 {
		contents = "nothing (it is empty)"
	}
	m := &modal{title: "Import into " + d.Name, buttons: []string{"Import", "Cancel"}, danger: true, labels: []string{"Type " + d.Name},
		body: []string{"From: " + src.label, "",
			fg(cRed).Bold(true).Render("Replaces everything in " + d.Name + ": " + contents + "."),
			fg(cMute).Render("It is backed up first (kept 24 h), and its users keep their access.")},
		inputs: []textinput.Model{newInput("", 36, 64)}}
	m.focusInput(0)
	m.live = func() ckResult {
		if strings.TrimSpace(m.inputs[0].Value()) == d.Name {
			return ckResult{ready: true}
		}
		return ckResult{lines: []string{fg(cMute).Render("Type the database name to confirm.")}}
	}
	m.pick = func(i int) tea.Cmd {
		if i != 0 || !m.live().ready {
			return nil
		}
		return a.run(jobSpec{title: "Import into " + d.Name, target: "db:" + d.Name, okMsg: "Imported into " + d.Name, script: script, progress: true,
			show:      "mariadb-dump " + d.Name + " (backup), DROP + CREATE DATABASE " + d.Name + ", load " + src.path,
			afterFail: func() tea.Cmd { return a.reloadDatabases() },
			onOK:      func() tea.Cmd { return a.reloadDatabases() }})
	}
	a.modal = m
}

func (a *App) reloadDatabases() tea.Cmd {
	if a.opts.Demo {
		return nil
	}
	a.dbs = nil
	return a.loadDatabases()
}
