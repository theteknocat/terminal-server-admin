package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/db"
)

// dbDelDlg deletes a database (its users used nowhere else, its site links, optionally its backups), or, for a backup
// set whose database is already gone, just those backups. It follows the delete-site dialog: tick, type the name, button.
type dbDelDlg struct {
	d        db.DB
	drop     []string // users dropped with it (no rights anywhere else)
	keep     []string // users with rights elsewhere too: they only lose this database
	backups  bool
	in       textinput.Model
	order    []int // focus stops: delFiles (the backups tick, if offered), delConfirm, delButtons
	at, btn  int
	msg      string
	btnNames []string
}

func (d *dbDelDlg) cur() int        { return d.order[d.at] }
func (d *dbDelDlg) confirmed() bool { return strings.TrimSpace(d.in.Value()) == d.d.Name }
func (d *dbDelDlg) cancel() int     { return len(d.btnNames) - 1 }
func (d *dbDelDlg) focus() {
	if d.cur() == delConfirm {
		d.in.Focus()
	} else {
		d.in.Blur()
	}
}

// openDBDelete opens the dialog for the selected database (D on the Databases list).
func (a *App) openDBDelete() {
	if a.dbs == nil || len(a.dbs.DBs) == 0 {
		return
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return
	}
	d := a.dbs.DBs[a.dbCur]
	if err := (db.DeleteSpec{Name: d.Name}).Validate(); err != nil {
		a.alert("Can't delete this database", err.Error())
		return
	}
	g := &dbDelDlg{d: d, in: newInput("", 34, 64), btnNames: []string{"Backup and delete", "Delete only", "Cancel"}}
	if d.Orphan {
		g.btnNames, g.backups = []string{"Delete backups", "Cancel"}, true
	}
	for _, u := range d.Users {
		elsewhere := a.dbs.UsedElsewhere(u, d.Name)
		for _, o := range a.dbs.DBs {
			if o.Name != d.Name && slices.Contains(o.Users, u) {
				elsewhere = true
			}
		}
		if elsewhere {
			g.keep = append(g.keep, u)
		} else {
			g.drop = append(g.drop, u)
		}
	}
	g.order = []int{delConfirm, delButtons}
	if len(d.Backups) > 0 && !d.Orphan {
		g.order = []int{delFiles, delConfirm, delButtons}
	}
	g.focus()
	a.dbd = g
}

func (a *App) dbdKey(msg tea.KeyMsg) tea.Cmd {
	g := a.dbd
	k := msg.String()
	g.msg = ""
	disabled := func(i int) bool { return i < g.cancel() && !g.confirmed() }
	if i := accessKey(k, g.btnNames, g.cur() == delButtons, disabled); i >= 0 {
		return a.dbdPress(i)
	}
	switch k {
	case "esc":
		a.dbd = nil
		return nil
	case "up", "shift+tab":
		g.at = (g.at + len(g.order) - 1) % len(g.order)
		g.focus()
		return nil
	case "down", "tab":
		g.at = (g.at + 1) % len(g.order)
		g.focus()
		return nil
	}
	switch g.cur() {
	case delFiles:
		if k == " " || k == "enter" {
			g.backups = !g.backups
		}
	case delConfirm:
		if k == "enter" {
			g.at++
			g.focus()
			return nil
		}
		var cmd tea.Cmd
		g.in, cmd = g.in.Update(msg)
		return cmd
	case delButtons:
		switch k {
		case "left", "h":
			g.btn = (g.btn + len(g.btnNames) - 1) % len(g.btnNames)
		case "right", "l":
			g.btn = (g.btn + 1) % len(g.btnNames)
		case "enter", " ":
			return a.dbdPress(g.btn)
		}
	}
	return nil
}

// dbdPress acts on a button: the last one cancels, the others need the name typed.
func (a *App) dbdPress(i int) tea.Cmd {
	g := a.dbd
	if i == g.cancel() {
		a.dbd = nil
		return nil
	}
	if !g.confirmed() {
		g.msg = "Type " + g.d.Name + " to confirm"
		return nil
	}
	backupFirst := !g.d.Orphan && i == 0
	spec := db.DeleteSpec{Name: g.d.Name, DropDB: !g.d.Orphan, Users: g.drop, Backups: g.backups, KeepTsa: backupFirst}
	if err := spec.Validate(); err != nil {
		g.msg = err.Error()
		return nil
	}
	a.dbd = nil
	var script, show []string
	if backupFirst {
		script = append(script, db.DumpScript(dbBackupRoot, g.d.Name, g.d.Bytes, time.Now()))
		show = append(show, "mariadb-dump "+g.d.Name+" > "+dbBackupRoot+"/"+db.TsaDir+"/"+g.d.Name+"/…")
	}
	script = append(script, db.DeleteScript(dbBackupRoot, spec))
	if spec.DropDB {
		show = append(show, "DROP DATABASE "+g.d.Name)
	}
	for _, u := range spec.Users {
		show = append(show, "DROP USER "+u)
	}
	if spec.Backups {
		show = append(show, "rm -rf the backup directories of "+g.d.Name)
	}
	links := a.dbs.Links
	if len(g.d.Sites) > 0 {
		for _, s := range g.d.Sites {
			links = links.Toggled(g.d.Name, s)
		}
		script = append(script, db.LinksScript(links))
		show = append(show, "unlink "+strings.Join(g.d.Sites, ", "))
	}
	title, ok := "Delete database "+g.d.Name, "Deleted database "+g.d.Name
	if g.d.Orphan {
		title, ok = "Delete backups of "+g.d.Name, "Deleted the backups of "+g.d.Name
	}
	name := g.d.Name
	return a.run(jobSpec{title: title, target: "db:" + name, okMsg: ok, script: strings.Join(script, ""), show: strings.Join(show, " · "),
		afterFail: func() tea.Cmd { // a later step can fail after an earlier one changed things: show what is there now
			if a.opts.Demo {
				return nil
			}
			a.dbs = nil
			return a.loadDatabases()
		},
		onOK: func() tea.Cmd {
			if a.opts.Demo && a.dbs != nil { // the demo data is fixed: drop it by hand
				a.dbs.DBs = slices.DeleteFunc(a.dbs.DBs, func(x db.DB) bool { return x.Name == name })
				a.dbs.Links = links
				a.dbCur = max(0, min(a.dbCur, len(a.dbs.DBs)-1))
				return nil
			}
			a.dbs = nil
			return a.loadDatabases()
		}})
}

func (a *App) dbdView() string {
	g, d := a.dbd, a.dbd.d
	w := min(a.w-8, 84)
	iw := w - 4
	wrap1 := func(prefix, s string, st lipgloss.Style) []string {
		var out []string
		for i, ln := range wrap(s, iw-len([]rune(prefix))-2) {
			p := prefix
			if i > 0 {
				p = strings.Repeat(" ", len([]rune(prefix)))
			}
			out = append(out, "  "+st.Render(p+ln))
		}
		return out
	}
	head := "Delete "
	if d.Orphan {
		head = "Delete the backups of "
	}
	l := []string{"", "  " + fg(cAccent).Bold(true).Render(head) + fg(cText).Bold(true).Render(trunc(d.Name, iw-24)), ""}
	if !d.Orphan {
		contents := fmt.Sprintf("%d tables, %s", d.Tables, humanBytes(uint64(d.Bytes)))
		if d.Tables == 0 {
			contents = "empty (no tables)"
		}
		sites := "no site"
		if len(d.Sites) > 0 {
			sites = strings.Join(d.Sites, ", ") + " (the link is removed)"
		}
		l = append(l, wrap1("• ", "Contents: "+contents, fg(cText))...)
		l = append(l, wrap1("• ", "Linked to: "+sites, fg(cText))...)
		if len(g.drop) > 0 {
			l = append(l, wrap1("• ", "Users dropped: "+strings.Join(g.drop, ", "), fg(cText))...)
		} else {
			l = append(l, wrap1("• ", "Users dropped: none", fg(cText))...)
		}
		if len(g.keep) > 0 {
			why := " also have rights elsewhere"
			if a.dbs.NoGrants {
				why = " (couldn't check their other rights)"
			}
			l = append(l, wrap1("• ", strings.Join(g.keep, ", ")+why+": kept, losing access to this one only", fg(cMute))...)
		}
	}
	nb := fmt.Sprintf("%d backups, newest %s", len(d.Backups), ago(d.Last()))
	if len(d.Backups) == 0 {
		nb = "no backups"
	}
	l = append(l, wrap1("• ", "Backups: "+nb, fg(cText))...)
	l = append(l, "")
	rowAt := func(stop int, text string) string {
		if g.cur() == stop {
			return tag(stop) + onBg(fg(cAccent).Render("▌ ")+text, iw, cSelBg)
		}
		return tag(stop) + "  " + text
	}
	switch {
	case d.Orphan:
		l = append(l, "  "+fg(cRed).Bold(true).Render(fmt.Sprintf("⚠ All %d backups will be DELETED.", len(d.Backups))))
	case len(d.Backups) > 0:
		box := "[ ]"
		if g.backups {
			box = fg(cRed).Render("[x]")
		}
		l = append(l, rowAt(delFiles, box+" Also delete its backups"))
	}
	if !d.Orphan {
		l = append(l, wrap1("", "Backup and delete first saves a dump in "+dbBackupRoot+"/"+db.TsaDir+"/"+d.Name+", which is deleted after 24 h: download it to keep it.", fg(cMute))...)
	}
	l = append(l, "", rowAt(delConfirm, fg(cFaint).Render("Type ")+fg(cAmber).Bold(true).Render(trunc(d.Name, iw-40))+fg(cFaint).Render(" to confirm  ")+"["+pad(g.in.View(), g.in.Width)+"]"))
	sel := -1
	if g.cur() == delButtons {
		sel = g.btn
	}
	brow := buttonRow(g.btnNames, nil, sel, func(i int) bool { return i < g.cancel() && !g.confirmed() }, func(i int) bool { return i < g.cancel() })
	msg := ""
	if g.msg != "" {
		m := trunc(g.msg, iw-4)
		msg = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cAmber).Bold(true).Render(m)
	}
	l = append(l, "", msg, footerRow(iw, hs("1:↑/↓ move", "1:space tick"), brow))
	l, a.dz = harvest(l)
	title := "Delete database"
	if d.Orphan {
		title = "Delete backups"
	}
	return frame(title, l, w, len(l)+2, cRed, cRed)
}

func (a *App) dbdMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	g, dl := a.dbd, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(dl.lines[ly], lx, g.btnNames); i >= 0 && strings.Contains(dl.lines[ly], g.btnNames[0]) {
		g.btn = i
		g.at = len(g.order) - 1
		return a.dbdKey(enterKey)
	}
	if id, ok := dl.zones[ly-1]; ok {
		for i, s := range g.order {
			if s == id {
				g.at = i
				g.focus()
				if id == delFiles {
					return a.dbdKey(spaceKey)
				}
			}
		}
	}
	return nil
}
