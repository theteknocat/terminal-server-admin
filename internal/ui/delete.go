package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/nginx"
)

// delDlg is the delete-site dialog.
type delDlg struct {
	row      row
	cert     string // certificate that will be deleted ("" = none)
	certNote string // why a certificate is kept, or that there is none
	dir      string // the site's directory that can be deleted ("" = not offered)
	dirNote  string // why it isn't offered
	files    bool
	in       textinput.Model
	order    []int // focus stops: delFiles (if offered), delConfirm, delButtons
	at       int
	btn      int
	msg      string
}

const (
	delFiles = iota
	delConfirm
	delButtons
)

var delButtonNames = []string{"Delete site", "Cancel"}

func (d *delDlg) cur() int { return d.order[d.at] }

// expect is what has to be typed: the domain, or the folder's name when its files go too.
func (d *delDlg) expect() string {
	if d.files {
		return d.dir[strings.LastIndex(d.dir, "/")+1:]
	}
	return d.row.Domain
}

func (d *delDlg) confirmed() bool { return strings.TrimSpace(d.in.Value()) == d.expect() }

func (d *delDlg) focus() {
	if d.cur() == delConfirm {
		d.in.Focus()
	} else {
		d.in.Blur()
	}
}

func (a *App) openDelete() tea.Cmd {
	if len(a.rows) == 0 {
		return nil
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	r := a.rows[a.siteCur]
	if r.Default {
		a.note("That is the catch-all server, not a site")
		return nil
	}
	d := &delDlg{row: r}
	if err := (nginx.DeleteSpec{File: r.File, Domain: r.Domain}).Validate(); err != nil {
		a.alert("Can't delete this site", err.Error())
		return nil
	}
	// the certificate goes with the site, unless another vhost still uses it
	switch {
	case r.CertName == "":
		d.certNote = "This site has no certificate."
	default:
		d.cert = r.CertName
		for _, o := range a.rows {
			if o.File != r.File && o.CertName == r.CertName {
				d.cert, d.certNote = "", "Its certificate "+r.CertName+" is also used by "+o.Domain+", so it is kept."
				break
			}
		}
	}
	// its files can be deleted only when nothing else uses that directory
	switch dir := nginx.SiteDir(r.Webroot); {
	case r.Webroot == "":
		d.dirNote = "This site serves no files from a webroot."
	case dir == "":
		d.dirNote = "Its webroot " + r.Webroot + " is outside " + nginx.VhostsRoot + ", so it can't be deleted from here."
	default:
		d.dir = dir
		for _, o := range a.rows {
			if o.File != r.File && o.Webroot != "" && nginx.SiteDir(o.Webroot) == dir {
				d.dir, d.dirNote = "", dir+" is also used by "+o.Domain+", so its files can't be deleted from here."
				break
			}
		}
		if d.dir != "" && !a.src.DirExists(dir) {
			d.dir, d.dirNote = "", dir+" doesn't exist."
		}
	}
	d.in = newInput("", 34, 100)
	if d.dir != "" {
		d.order = []int{delFiles, delConfirm, delButtons}
		d.at = 1
	} else {
		d.order = []int{delConfirm, delButtons}
	}
	d.focus()
	a.dd = d
	return nil
}

func (a *App) ddKey(msg tea.KeyMsg) tea.Cmd {
	d := a.dd
	k := msg.String()
	d.msg = ""
	switch k {
	case "esc":
		a.dd = nil
		return nil
	case "up", "shift+tab":
		d.at = (d.at + len(d.order) - 1) % len(d.order)
		d.focus()
		return nil
	case "down", "tab":
		d.at = (d.at + 1) % len(d.order)
		d.focus()
		return nil
	}
	switch d.cur() {
	case delFiles:
		if k == " " || k == "enter" {
			d.files = !d.files
		}
	case delConfirm:
		if k == "enter" {
			d.at++
			d.focus()
			return nil
		}
		var cmd tea.Cmd
		d.in, cmd = d.in.Update(msg)
		return cmd
	case delButtons:
		switch k {
		case "left", "h":
			d.btn = (d.btn + 1) % 2
		case "right", "l":
			d.btn = (d.btn + 1) % 2
		case "enter", " ":
			if d.btn == 1 {
				a.dd = nil
				return nil
			}
			return a.ddRun()
		}
	}
	return nil
}

// ddRun starts the deletion once the confirmation text matches.
func (a *App) ddRun() tea.Cmd {
	d := a.dd
	if !d.confirmed() {
		d.msg = "Type " + d.expect() + " to confirm"
		return nil
	}
	spec := nginx.DeleteSpec{File: d.row.File, Domain: d.row.Domain, CertName: d.cert}
	if d.files {
		spec.Root = d.dir
	}
	if err := spec.Validate(); err != nil {
		d.msg = err.Error()
		return nil
	}
	a.dd = nil
	show := "mv " + d.row.File + " " + nginx.BackupDir + "/ && nginx -t && systemctl reload nginx, then delete " + d.row.Domain + "'s log files"
	if spec.CertName != "" {
		show += ", certbot delete --cert-name " + spec.CertName
	}
	if spec.Root != "" {
		show += ", rm -rf " + spec.Root
	}
	return a.run(jobSpec{title: "Delete " + d.row.Domain, target: "site:" + d.row.Domain, okMsg: "Deleted",
		afterFail: func() tea.Cmd { // a late step (certificate, files) can fail after the vhost is already gone
			if a.opts.Demo {
				return nil
			}
			return tea.Batch(a.loadVhosts(), a.loadCerts())
		}, script: nginx.DeleteScript(spec, nginx.BackupDir), show: show,
		onOK: func() tea.Cmd {
			if a.opts.Demo {
				var keep []row
				for _, r := range a.rows {
					if r.File != d.row.File {
						keep = append(keep, r)
					}
				}
				a.rows = keep
				a.siteCur = max(0, min(a.siteCur, len(a.rows)-1))
				return nil
			}
			return tea.Batch(a.loadVhosts(), a.loadCerts())
		}})
}

func (a *App) ddView() string {
	d := a.dd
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
	l := []string{"", "  " + fg(cAccent).Bold(true).Render("Delete ") + fg(cText).Bold(true).Render(d.row.Domain), "", "  " + fg(cText).Render("This will:")}
	l = append(l, wrap1("• ", "remove the vhost "+nginx.Base(d.row.File)+" (a copy is kept in "+nginx.BackupDir+")", fg(cText))...)
	l = append(l, wrap1("• ", "delete its own log files (access and error, rotated copies too)", fg(cText))...)
	if d.cert != "" {
		l = append(l, "", "  "+fg(cRed).Bold(true).Render("⚠ Its certificate "+d.cert+" will be DELETED."))
		l = append(l, wrap1("  ", "certbot removes it and stops renewing it. A new one can be issued later, but this one can't be restored.", fg(cMute))...)
	} else {
		l = append(l, wrap1("• ", d.certNote, fg(cMute))...)
	}
	l = append(l, "")
	if d.files {
		l = append(l, "  "+fg(cRed).Bold(true).Render("⚠ Its files in "+d.dir+" WILL be deleted."))
	} else if d.dir != "" {
		l = append(l, "  "+fg(cGreen).Bold(true).Render("Its files in "+d.dir+" will NOT be deleted."))
	} else {
		l = append(l, wrap1("", d.dirNote+" Its files will NOT be deleted.", fg(cGreen))...)
	}
	rowAt := func(stop int, text string) string {
		if d.cur() == stop {
			return tag(stop) + onBg(fg(cAccent).Render("▌ ")+text, iw, cSelBg)
		}
		return tag(stop) + "  " + text
	}
	if d.dir != "" {
		box := "[ ]"
		if d.files {
			box = fg(cRed).Render("[x]")
		}
		l = append(l, rowAt(delFiles, box+" Also delete its files ("+d.dir+")"))
	}
	l = append(l, "", rowAt(delConfirm, fg(cFaint).Render("Type ")+fg(cAmber).Bold(true).Render(d.expect())+fg(cFaint).Render(" to confirm  ")+"["+pad(d.in.View(), d.in.Width)+"]"))
	var btns []string
	for i, b := range delButtonNames {
		s := lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Padding(0, 2)
		if d.cur() == delButtons && i == d.btn {
			s = lipgloss.NewStyle().Background(cRed).Foreground(cDark).Bold(true).Padding(0, 2)
			if i == 1 {
				s = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 2)
			}
		} else if i == 0 && !d.confirmed() {
			s = s.Foreground(cDim)
		}
		btns = append(btns, s.Render(b))
	}
	brow := strings.Join(btns, "  ")
	msg := ""
	if d.msg != "" {
		m := trunc(d.msg, iw-4)
		msg = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cAmber).Bold(true).Render(m)
	}
	l = append(l, "", strings.Repeat(" ", max(0, (iw-lipgloss.Width(brow))/2))+brow, msg)
	l = append(l, hintLines(hs("1:↑/↓ move", "1:space tick", "0:esc cancel"), iw, "  ")...)
	l, a.dz = harvest(l)
	return frame("Delete site", l, w, len(l)+2, cRed, cRed)
}

func (a *App) ddMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	d, dl := a.dd, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(dl.lines[ly], lx, delButtonNames); i >= 0 && strings.Contains(dl.lines[ly], delButtonNames[0]) {
		d.btn = i
		d.at = len(d.order) - 1
		return a.ddKey(enterKey)
	}
	if id, ok := dl.zones[ly-1]; ok {
		for i, s := range d.order {
			if s == id {
				d.at = i
				d.focus()
				if id == delFiles {
					return a.ddKey(spaceKey)
				}
			}
		}
	}
	return nil
}
