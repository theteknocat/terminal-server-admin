package ui

import (
	"os"
	"os/user"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"tsa/internal/db"
)

// askBackupNow confirms a dump of one database into tsa's own short-lived folder.
func (a *App) askBackupNow(d db.DB) {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	if d.Orphan || !db.ValidName(d.Name) {
		a.note("Nothing to back up")
		return
	}
	a.modal = &modal{title: "Back up " + d.Name + "?", buttons: []string{"Back up", "Cancel"},
		body: []string{"Dumps " + d.Name + " (" + humanBytes(uint64(d.Bytes)) + ") into", dbBackupRoot + "/" + db.TsaDir + "/" + d.Name + "/.", "",
			fg(cAmber).Render("tsa's backups are deleted after 24 h: download it to keep it.")},
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			name := d.Name
			return a.run(jobSpec{title: "Back up " + name, target: "db:" + name, okMsg: "Backed up " + name,
				script: db.DumpScript(dbBackupRoot, name, d.Bytes), show: "mariadb-dump " + name + " | gzip > " + dbBackupRoot + "/" + db.TsaDir + "/" + name + "/…",
				onOK: func() tea.Cmd {
					if a.opts.Demo && a.dbs != nil { // the demo data is fixed: add the dump by hand
						for i := range a.dbs.DBs {
							if a.dbs.DBs[i].Name == name {
								b := db.Backup{File: "tsa_" + name + time.Now().Format("_2006-01-02_15h04m05") + ".sql.gz", Period: db.TsaDir, Time: time.Now(), Size: d.Bytes / 25}
								a.dbs.DBs[i].Backups = append([]db.Backup{b}, a.dbs.DBs[i].Backups...)
							}
						}
						return nil
					}
					a.dbs = nil
					return a.loadDatabases()
				}})
		}}
}

// siteBackup is b on the Sites screen: back up the site's database, choosing first when it has several.
func (a *App) siteBackup() {
	if len(a.rows) == 0 || a.dbs == nil {
		return
	}
	site := a.rows[a.siteCur].Domain
	var mine []db.DB
	for _, n := range a.dbs.Links.SitesOf(site) {
		for _, d := range a.dbs.DBs {
			if d.Name == n && !d.Orphan {
				mine = append(mine, d)
			}
		}
	}
	switch len(mine) {
	case 0:
		a.note("No database linked to " + site + " (d to link one)")
	case 1:
		a.askBackupNow(mine[0])
	default:
		items := make([]string, len(mine))
		for i, d := range mine {
			items[i] = d.Name
		}
		a.picker = &picker{title: "Back up database", lead: "Select database for", name: site, enter: "back up", items: items, pick: func(i int) tea.Cmd {
			a.picker = nil
			a.askBackupNow(mine[i])
			return nil
		}}
	}
}

// sudoUser is who ran sudo tsa, with their home folder: downloads are staged there for them to scp.
func (a *App) sudoUser() (name, home string, ok bool) {
	if a.opts.Demo {
		return "peter", "/home/peter", true
	}
	name = os.Getenv("SUDO_USER")
	if name == "" || name == "root" {
		return "", "", false
	}
	u, err := user.Lookup(name)
	if err != nil {
		return "", "", false
	}
	return name, u.HomeDir, true
}

// askDownload stages the selected backup in the sudo user's home and then gives the scp command (enter on a backup).
func (a *App) askDownload(d db.DB, b db.Backup) {
	src := dbBackupRoot + "/" + b.Period + "/" + d.Name + "/" + b.File
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	who, home, ok := a.sudoUser()
	if !ok {
		a.alert("Can't stage a download", "tsa doesn't know which account to copy it to (start it with sudo from your own account). The file is "+src)
		return
	}
	script, err := db.StageScript(dbBackupRoot, src, home, who)
	if err != nil {
		a.alert("Can't stage a download", err.Error())
		return
	}
	dest := home + "/" + db.DownloadsDir + "/" + b.File
	a.modal = &modal{title: "Download backup", buttons: []string{"Copy to my home", "Cancel"},
		body: []string{b.File, humanBytes(uint64(b.Size)) + ", " + b.Time.Format("2006-01-02 15:04"), "",
			"Copies it to " + filepath.Dir(dest) + " (yours, mode 600),", "then shows the command to fetch it.",
			fg(cAmber).Render("The copy is deleted after 24 h.")},
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			return a.run(jobSpec{title: "Stage " + b.File, target: "db:" + d.Name, okMsg: "Copied to " + dest, script: script,
				show: "install -m 600 -o " + who + " " + src + " " + filepath.Dir(dest) + "/",
				onOK: func() tea.Cmd { a.showFetch(dest, home, false); return nil }})
		}}
}

// showFetch gives the scp command for a staged file; c sends it to the clipboard (OSC 52).
func (a *App) showFetch(dest, home string, sent bool) {
	host, _ := os.Hostname()
	rel := dest
	if r, err := filepath.Rel(home, dest); err == nil {
		rel = r
	}
	cmd := "scp " + host + ":" + rel + " ."
	body := []string{"Copied to " + dest + ".", "", fg(cMute).Render("From your own computer (use your SSH alias for the host):"), "", "  " + fg(cText).Bold(true).Render(cmd), ""}
	if sent {
		body = append(body, fg(cGreen).Render("Sent to clipboard."))
	} else {
		body = append(body, fg(cMute).Render("c copies (if your terminal allows), or select it yourself"))
	}
	a.modal = &modal{title: "Ready to download", buttons: []string{"Copy command", "Done"}, body: body,
		pick: func(i int) tea.Cmd {
			if i == 0 {
				termenv.Copy(cmd)
				a.showFetch(dest, home, true)
			}
			return nil
		}}
}
