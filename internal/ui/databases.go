package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/db"
)

const dbBackupRoot = "/var/backups/db"

// realDatabases asks MariaDB (the app is root) and reads the AutoMariaDBBackup tree. In fixture mode (--root) the query
// outputs come from <root>/databases/{schemas,users}.txt and the tree from <root>/var/backups/db.
func realDatabases(root string) func() db.Snapshot {
	run := execRun
	if root != "" {
		run = func(name string, args ...string) (string, error) {
			f := "users.txt"
			if strings.HasPrefix(args[len(args)-1], "select s.schema_name") {
				f = "schemas.txt"
			}
			return readText(filepath.Join(root, "databases", f))
		}
	}
	list := func(dir string) ([]db.Entry, error) {
		es, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			return nil, err
		}
		var out []db.Entry
		for _, e := range es {
			var size int64
			if fi, err := e.Info(); err == nil && !e.IsDir() {
				size = fi.Size()
			}
			out = append(out, db.Entry{Name: e.Name(), Size: size})
		}
		return out, nil
	}
	read := func(p string) (string, error) { return readText(filepath.Join(root, p)) }
	return func() db.Snapshot { return db.Gather(run, list, read, dbBackupRoot) }
}

type dbMsg struct{ s db.Snapshot }

func (a *App) loadDatabases() tea.Cmd {
	if a.dbLoading {
		return nil
	}
	if a.src.Databases == nil { // never leave the screen on its spinner
		a.dbs = &db.Snapshot{Err: "no data source"}
		return nil
	}
	a.dbLoading = true
	f := a.src.Databases
	return func() tea.Msg { return dbMsg{f()} }
}

// ensureDatabases starts the first load when the Databases screen, or the Sites screen (which shows each site's
// databases), comes on screen.
func (a *App) ensureDatabases() tea.Cmd {
	if (a.section == secDatabases || a.section == secSites) && a.dbs == nil {
		return a.loadDatabases()
	}
	return nil
}

func (a *App) dbStore(m dbMsg) {
	a.dbLoading = false
	a.dbs = &m.s
	a.dbCur = min(a.dbCur, max(0, len(m.s.DBs)-1))
}

// dbBkTag is where the click tags of the backup rows start (the database rows use 0..n).
const dbBkTag = 1000

func (a *App) dbKey(k string) tea.Cmd {
	n, nb := 0, 0
	if a.dbs != nil {
		n = len(a.dbs.DBs)
		if a.dbCur < n {
			nb = len(a.dbs.DBs[a.dbCur].Backups)
		}
	}
	cur, last := &a.dbCur, n-1
	if a.dbPane == 1 {
		cur, last = &a.bkCur, nb-1
	}
	move := func(to int) {
		to = max(0, min(max(0, last), to))
		if cur == &a.dbCur && to != a.dbCur {
			a.bkCur = 0
		}
		*cur = to
	}
	switch k {
	case "up", "k":
		move(*cur - 1)
	case "down", "j":
		move(*cur + 1)
	case "pgup", "alt+up":
		move(*cur - 10)
	case "pgdown", "alt+down":
		move(*cur + 10)
	case "home", "g":
		move(0)
	case "end", "G":
		move(last)
	case "tab", "shift+tab":
		if a.dbPane == 0 && nb > 0 {
			a.dbPane = 1
		} else {
			a.dbPane = 0
		}
	case "enter", "right", "l":
		if a.dbPane == 1 && k == "enter" {
			d := a.dbs.DBs[a.dbCur]
			a.askDownload(d, d.Backups[a.bkCur])
		} else if nb > 0 {
			a.dbPane = 1
		}
	case "e":
		if a.dbPane == 0 && n > 0 {
			a.askExport(a.dbs.DBs[a.dbCur])
		}
	case "i":
		if n == 0 {
			break
		}
		d := a.dbs.DBs[a.dbCur]
		if a.dbPane == 1 && !d.Orphan { // restore the selected backup
			a.askImport(d, importable{backupPath(d, d.Backups[a.bkCur]), backupLabel(d.Backups[a.bkCur])})
		} else if a.dbPane == 0 {
			a.openImport(d)
		}
	case "r":
		a.dbs = nil
		return a.loadDatabases()
	case "s":
		if a.dbPane == 0 && n > 0 {
			a.openLinkPicker()
		}
	case "n":
		a.openCreateDB()
	case "D":
		if a.dbPane == 0 {
			a.openDBDelete()
		}
	}
	return nil
}

// openLinkPicker lists the sites with a tick on those linked to the selected database; picking one links or unlinks it.
func (a *App) openLinkPicker() {
	d := a.dbs.DBs[a.dbCur]
	if d.Orphan {
		a.note("This database no longer exists: nothing to link")
		return
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	var sites []string
	for _, r := range a.rows {
		sites = append(sites, r.Domain)
	}
	for _, s := range d.Sites { // a linked site whose vhost is gone can still be unlinked
		if !slices.Contains(sites, s) {
			sites = append(sites, s)
		}
	}
	if len(sites) == 0 {
		a.note("No sites found")
		return
	}
	items := make([]string, len(sites))
	for i, s := range sites {
		items[i] = "  " + s
		if slices.Contains(d.Sites, s) {
			items[i] = "✔ " + s
		}
	}
	name := d.Name
	a.picker = &picker{title: "Link database", lead: "Select site for", name: name, enter: "link/unlink", items: items, pick: func(i int) tea.Cmd {
		a.picker = nil
		return a.toggleLink(name, sites[i])
	}}
}

// openDBPicker is the same from the Sites screen: the databases, with a tick on those linked to the selected site.
func (a *App) openDBPicker() {
	if len(a.rows) == 0 {
		return
	}
	if a.dbs == nil || a.dbs.Err != "" {
		a.note("The databases are not loaded yet")
		return
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	site := a.rows[a.siteCur].Domain
	var names, items []string
	for _, d := range a.dbs.DBs {
		if d.Orphan {
			continue
		}
		mark := "  "
		if slices.Contains(d.Sites, site) {
			mark = "✔ "
		}
		names, items = append(names, d.Name), append(items, mark+d.Name)
	}
	if len(names) == 0 {
		a.note("No databases found")
		return
	}
	a.picker = &picker{title: "Link database", lead: "Select database for", name: site, enter: "link/unlink", items: items, pick: func(i int) tea.Cmd {
		a.picker = nil
		return a.toggleLink(names[i], site)
	}}
}

// toggleLink links or unlinks a database and a site, saving the links file in a job.
func (a *App) toggleLink(name, site string) tea.Cmd {
	nl := a.dbs.Links.Toggled(name, site)
	verb := "Linked"
	if slices.Contains(a.dbs.Links[name], site) {
		verb = "Unlinked"
	}
	return a.run(jobSpec{title: "Save database links", target: "db:" + name, script: db.LinksScript(nl), okMsg: fmt.Sprintf("%s %s and %s", verb, name, site),
		onOK: func() tea.Cmd { a.setLinks(nl); return nil }})
}

// setLinks puts a saved links map into the data on screen, so no reload is needed.
func (a *App) setLinks(l db.Links) {
	if a.dbs == nil {
		return
	}
	a.dbs.Links = l
	for i := range a.dbs.DBs {
		a.dbs.DBs[i].Sites = l[a.dbs.DBs[i].Name]
	}
}

// siteDBLine is the Sites detail line naming the site's databases and how old their newest backup is.
func (a *App) siteDBLine(domain string) string {
	if a.dbs == nil {
		return kv(" Databases", fg(cMute).Render(a.spinner()), 14)
	}
	names := a.dbs.Links.SitesOf(domain)
	if len(names) == 0 {
		return kv(" Databases", fg(cMute).Render("none linked (d to link one)"), 14)
	}
	var parts []string
	for _, n := range names {
		age := fg(cRed).Render("database missing")
		for _, d := range a.dbs.DBs {
			if d.Name == n && !d.Orphan {
				age = "backup " + backupAge(d)
			}
		}
		parts = append(parts, n+" ("+age+")")
	}
	return kv(" Databases", strings.Join(parts, "  "), 14)
}

// follow moves a list window (first visible row top, rows tall) just far enough to show row cur.
func follow(top, cur, rows int) int {
	if cur < top {
		top = cur
	}
	if cur >= top+rows {
		top = cur - rows + 1
	}
	return max(0, top)
}

// ago says how long ago t was, coarsely.
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", max(1, int(d.Minutes())))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// backupAge colours the age of the newest backup: the daily job should leave one under ~26 h.
func backupAge(d db.DB) string {
	last := d.Last()
	switch age := time.Since(last); {
	case last.IsZero():
		return fg(cRed).Render("none")
	case age <= 26*time.Hour:
		return fg(cGreen).Render(ago(last))
	case age <= 72*time.Hour:
		return fg(cAmber).Render(ago(last))
	default:
		return fg(cRed).Render(ago(last))
	}
}

func (a *App) dbLines(w, h int) []string {
	if a.dbs == nil {
		return []string{"", "  " + fg(cAccent).Render(a.spinner()) + " " + fg(cMute).Render("Reading databases…")}
	}
	if a.dbs.Err != "" {
		return []string{"", fg(cRed).Render("  MariaDB not readable: " + trunc(a.dbs.Err, max(10, w-24)))}
	}
	const fixed = 2 + 10 + 8 + 12 + 14 + 5
	name := max(14, w-fixed)
	l := []string{fg(cMute).Bold(true).Render(fmt.Sprintf("  %-2s%-*s %9s %7s %-11s %s", "", name, "NAME", "SIZE", "TABLES", "CHARSET", "LAST BACKUP"))}
	n := len(a.dbs.DBs)
	if n == 0 {
		return append(l, "", "  No databases found.")
	}
	a.dbCur = min(a.dbCur, n-1)
	d := a.dbs.DBs[a.dbCur]
	if len(d.Backups) == 0 {
		a.dbPane = 0
	}
	// Both lists scroll inside their own window, so the arrows and the wheel always have somewhere to go: the databases
	// get half of what is left (at least 3 rows), the backups the rest. Tab moves between them.
	const overhead = 8 // header, blank, rule, title, blank, sites, users, backups line
	listRows := min(n, max(3, (h-overhead)/2))
	bkRows := max(3, h-overhead-listRows)
	a.dbTop = follow(min(a.dbTop, max(0, n-listRows)), a.dbCur, listRows)
	for i := a.dbTop; i < min(n, a.dbTop+listRows); i++ {
		d := a.dbs.DBs[i]
		nm, size, tables, cs := fg(cText).Bold(true).Render(pad(trunc(d.Name, name), name)), humanBytes(uint64(d.Bytes)), fmt.Sprint(d.Tables), d.Charset
		if d.Orphan {
			nm, size, tables, cs = fg(cDim).Render(pad(trunc(d.Name+" (no database)", name), name)), "", "", ""
		}
		line := a.mark(i, a.dbCur) + "  " + nm + " " + fg(cMute).Render(fmt.Sprintf("%9s %7s %-11s", size, tables, cs)) + " " + backupAge(d)
		if a.dbPane == 1 { // the backups have the keyboard: no highlight bar here
			l = append(l, tag(i)+line)
		} else {
			l = append(l, a.selRow(line, i, a.dbCur, w))
		}
	}
	l = append(l, "", fg(cDim).Render(strings.Repeat("─", w)), fg(cAccent).Bold(true).Render(" "+d.Name), "")
	if !d.Orphan {
		sites := fg(cMute).Render("none (s to link)")
		if len(d.Sites) > 0 {
			sites = strings.Join(d.Sites, "  ")
		}
		l = append(l, kv(" Sites", sites, 14))
	}
	if d.Orphan {
		l = append(l, kv(" Note", "backups exist but this database does not", 14))
	} else if len(d.Users) == 0 {
		l = append(l, kv(" Users", "none with privileges on this database", 14))
	} else {
		l = append(l, kv(" Users", strings.Join(d.Users, "  "), 14))
	}
	if len(d.Backups) == 0 {
		return clip(append(l, kv(" Backups", fg(cRed).Render("none found"), 14)), h)
	}
	a.bkCur = min(a.bkCur, len(d.Backups)-1)
	a.bkTop = follow(min(a.bkTop, max(0, len(d.Backups)-bkRows)), a.bkCur, bkRows)
	count := fmt.Sprintf("%d", len(d.Backups))
	if len(d.Backups) > bkRows {
		count += fmt.Sprintf(" (%d-%d shown)", a.bkTop+1, min(len(d.Backups), a.bkTop+bkRows))
	}
	l = append(l, kv(" Backups", count, 14))
	for i := a.bkTop; i < min(len(d.Backups), a.bkTop+bkRows); i++ {
		b := d.Backups[i]
		line := a.markIf(a.dbPane == 1, i, a.bkCur) + fg(cMute).Render(fmt.Sprintf("%-8s %s  %9s  %s", b.Period, b.Time.Format("2006-01-02 15:04"), humanBytes(uint64(b.Size)), ago(b.Time)))
		if a.dbPane == 1 {
			l = append(l, a.selRow(line, dbBkTag+i, dbBkTag+a.bkCur, w))
		} else {
			l = append(l, tag(dbBkTag+i)+line)
		}
	}
	return clip(l, h)
}

// markIf is mark for a list that only shows its selection while it has the keyboard.
func (a *App) markIf(on bool, i, cur int) string {
	if on {
		return a.mark(i, cur)
	}
	return "  "
}

func clip(l []string, h int) []string {
	if len(l) > h {
		return l[:h]
	}
	return l
}

// demoDatabases is made-up data for --demo, with times relative to now.
func demoDatabases() db.Snapshot {
	now := time.Now()
	mk := func(period string, back time.Duration, size int64) db.Backup {
		t := now.Add(-back)
		return db.Backup{File: period + "_x.sql.gz", Period: period, Time: t, Size: size}
	}
	links := db.Links{"mementopoodles": {"mementopoodles.ca"}, "lechiencollars": {"lechiencollars.ca"}, "portfolio": {"peter-epp.dev"}}
	s := db.Snapshot{Links: links, DBs: []db.DB{
		{Name: "mementopoodles", Charset: "utf8mb4", Tables: 329, Bytes: 72 << 20, Users: []string{"mementopoodles@127.0.0.1"},
			Backups: manyBackups(mk)},
		{Name: "lechiencollars", Charset: "utf8mb4", Tables: 341, Bytes: 65 << 20, Users: []string{"lechien@127.0.0.1"},
			Backups: []db.Backup{mk("daily", 4*time.Hour, 2700000)}},
		{Name: "portfolio", Charset: "utf8mb4", Tables: 12, Bytes: 1 << 20, Users: []string{"peter-portfolio@127.0.0.1"},
			Backups: []db.Backup{mk("daily", 5*24*time.Hour, 40000)}},
		{Name: "scratch", Charset: "utf8mb4", Tables: 3, Bytes: 64 << 10},
		{Name: "princessfarms", Orphan: true, Backups: []db.Backup{mk("daily", 118*24*time.Hour, 1200000)}},
	}}
	for i := range s.DBs {
		s.DBs[i].Sites = links[s.DBs[i].Name]
	}
	return s
}

// manyBackups is a long history (7 daily, 8 weekly, 12 monthly, newest first) so scrolling can be tried in --demo.
func manyBackups(mk func(string, time.Duration, int64) db.Backup) []db.Backup {
	var out []db.Backup
	for i := 0; i < 7; i++ {
		out = append(out, mk("daily", time.Duration(4+24*i)*time.Hour, 2867000+int64(i)*900))
	}
	for i := 0; i < 8; i++ {
		out = append(out, mk("weekly", time.Duration(24*(7+7*i))*time.Hour, 2850000+int64(i)*1500))
	}
	for i := 0; i < 12; i++ {
		out = append(out, mk("monthly", time.Duration(24*(30+30*i))*time.Hour, 2800000+int64(i)*3000))
	}
	return out
}
