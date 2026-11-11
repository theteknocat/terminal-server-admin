package ui

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/nginx"
)

const phpIniPath = "/etc/php.ini"

type phpField struct {
	key, label, unit string
	kind             int // 0 number, 1 text, 2 on/off
	in               textinput.Model
	start            string // what the field held when the form opened
	on, startOn      bool
}

// phpForm edits the most common php.ini defaults.
type phpForm struct {
	text   string // php.ini as read
	fields []*phpField
	sel    int // 0..len(fields)-1 = fields, len(fields) = the buttons
	btn    int
	msg    string
}

var phpButtons = []string{"Review & save", "Edit php.ini", "Cancel"}

var reTZ = regexp.MustCompile(`^[A-Za-z_]+(/[A-Za-z0-9_+-]+)*$`)

func (a *App) openPHPForm() tea.Cmd {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	files := a.src.PHPFiles()
	if len(files) == 0 {
		a.alert("Can't open php.ini", "Cannot read "+phpIniPath)
		return nil
	}
	if a.php == nil {
		a.loadPHP()
	}
	f := &phpForm{text: files[0]}
	add := func(key, label, unit string, kind int, def string) {
		p := &phpField{key: key, label: label, unit: unit, kind: kind}
		raw, set := a.php.vals[key]
		if !set {
			raw = def
		}
		w := 12
		if kind == 1 {
			w = 28
		}
		p.in = newInput("", w, 40)
		switch kind {
		case 2:
			p.on = strings.ToLower(raw) == "on" || raw == "1" || strings.ToLower(raw) == "true" || strings.ToLower(raw) == "yes"
			p.startOn = p.on
		default:
			if set {
				p.start = raw
				if unit == "MB" {
					if mb := nginx.SizeToMB(raw); mb != "" {
						p.start = mb
					}
				}
			}
			p.in.SetValue(p.start)
			p.in.Placeholder = def
			if unit == "MB" {
				p.in.Placeholder = nginx.SizeToMB(def)
			}
		}
		f.fields = append(f.fields, p)
	}
	add("memory_limit", "Memory limit", "MB", 0, "128M")
	add("upload_max_filesize", "Max upload size", "MB", 0, "2M")
	add("post_max_size", "Max input size", "MB", 0, "8M")
	add("max_execution_time", "Max execution time", "seconds", 0, "30")
	add("max_input_time", "Max input time", "seconds", 0, "-1")
	add("max_input_vars", "Max input vars", "", 0, "1000")
	add("max_file_uploads", "Max file uploads", "", 0, "20")
	add("date.timezone", "Timezone", "", 1, "UTC")
	add("display_errors", "Display errors", "", 2, "1")
	a.pf = f
	f.focus()
	return nil
}

func (f *phpForm) focus() {
	for i, p := range f.fields {
		if i == f.sel {
			p.in.Focus()
		} else {
			p.in.Blur()
		}
	}
}

// change is the value to write for a field, if the user changed it.
func (p *phpField) change() (string, bool) {
	if p.kind == 2 {
		if p.on == p.startOn {
			return "", false
		}
		if p.on {
			return "On", true
		}
		return "Off", true
	}
	v := strings.TrimSpace(p.in.Value())
	if v == "" || v == p.start {
		return "", false
	}
	if p.unit == "MB" && v != "-1" {
		v += "M"
	}
	return v, true
}

// apply validates the form and returns php.ini text with the changes made.
func (f *phpForm) apply() (string, error) {
	text := f.text
	for _, p := range f.fields {
		v, ok := p.change()
		if !ok {
			continue
		}
		raw := strings.TrimSuffix(v, "M")
		switch {
		case p.kind == 1:
			if !reTZ.MatchString(v) {
				return "", errMsg(p.label + ": use a name like America/Toronto")
			}
		case p.kind == 0:
			n, err := strconv.Atoi(raw)
			lo := 1
			switch p.key {
			case "max_execution_time":
				lo = 0
			case "max_input_time", "memory_limit":
				lo = -1 // -1 = no limit
			}
			if err != nil || n < lo {
				return "", errMsg(p.label + ": enter a whole number")
			}
		}
		text = nginx.SetIni(text, p.key, v)
	}
	up, post := f.size("upload_max_filesize"), f.size("post_max_size")
	if up > 0 && post > 0 && post < up {
		return "", errMsg("Max input size must be at least the max upload size")
	}
	return text, nil
}

// size is a field's value in MB as the form would leave it (0 = unset / not a plain size).
func (f *phpForm) size(key string) int {
	for _, p := range f.fields {
		if p.key == key {
			v := strings.TrimSpace(p.in.Value())
			if v == "" {
				v = p.in.Placeholder
			}
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}

type errMsg string

func (e errMsg) Error() string { return string(e) }

func (a *App) pfKey(msg tea.KeyMsg) tea.Cmd {
	f := a.pf
	k := msg.String()
	n := len(f.fields)
	f.msg = ""
	switch k {
	case "esc":
		a.pf = nil
		return nil
	case "ctrl+s":
		return a.pfReview()
	case "up", "shift+tab":
		f.sel = (f.sel + n) % (n + 1)
		f.focus()
		return nil
	case "down", "tab":
		f.sel = (f.sel + 1) % (n + 1)
		f.focus()
		return nil
	}
	if f.sel == n { // buttons
		switch k {
		case "left", "h":
			f.btn = (f.btn + len(phpButtons) - 1) % len(phpButtons)
		case "right", "l":
			f.btn = (f.btn + 1) % len(phpButtons)
		case "enter", " ":
			switch f.btn {
			case 0:
				return a.pfReview()
			case 1:
				return a.pfEdit()
			default:
				a.pf = nil
			}
		}
		return nil
	}
	p := f.fields[f.sel]
	if p.kind == 2 {
		if k == " " || k == "enter" || k == "left" || k == "right" {
			p.on = !p.on
		}
		return nil
	}
	if k == "enter" {
		f.sel++
		f.focus()
		return nil
	}
	if p.kind == 0 && msg.Type == tea.KeyRunes && strings.Trim(string(msg.Runes), "0123456789-") != "" {
		return nil // numbers only
	}
	var cmd tea.Cmd
	p.in, cmd = p.in.Update(msg)
	return cmd
}

func (a *App) pfReview() tea.Cmd {
	next, err := a.pf.apply()
	if err != nil {
		a.pf.msg = err.Error()
		return nil
	}
	if next == a.pf.text {
		a.pf.msg = "No changes"
		return nil
	}
	return a.phpIniReview(a.pf.text, next)
}

func (a *App) pfEdit() tea.Cmd {
	next, err := a.pf.apply()
	if err != nil {
		a.pf.msg = err.Error()
		return nil
	}
	orig := a.pf.text
	a.pf = nil
	e := &editor{orig: orig, title: "php.ini", kind: "ini"}
	e.save = func(text string) tea.Cmd {
		if text == orig {
			a.note("No changes")
			return nil
		}
		return a.phpIniReview(orig, text)
	}
	return a.openEditor(e, next)
}

// phpIniReview shows the diff, then applies it: backup, write, check, graceful php-fpm reload.
func (a *App) phpIniReview(orig, next string) tea.Cmd {
	f, err := os.CreateTemp("", "tsa-*.ini")
	if err != nil {
		a.alert("Error", err.Error())
		return nil
	}
	f.WriteString(next)
	f.Close()
	tmp := f.Name()
	cleanup := func() { os.Remove(tmp) }
	a.pager = &pager{title: "Review changes · php.ini", lines: unifiedDiff(orig, next, "php.ini"), diff: true,
		buttons: []string{"Apply", "Discard"}, cancel: cleanup,
		pick: func(i int) tea.Cmd {
			if i != 0 {
				cleanup()
				return nil
			}
			a.pf = nil
			return a.run(jobSpec{title: "Save php.ini", okMsg: "Saved", cleanup: cleanup,
				script: nginx.PHPIniScript(phpIniPath, tmp, nginx.BackupDir),
				show:   "write " + phpIniPath + " && check it && php-fpm -t && systemctl reload php-fpm   (backup: " + nginx.BackupDir + ")",
				onFail: func(lines []string) {
					if a.editor != nil {
						a.editor.failText(lines)
					}
				},
				onOK: func() tea.Cmd {
					a.editor = nil
					a.php = nil
					return nil
				}})
		}}
	return nil
}

func (a *App) pfView() string {
	f := a.pf
	w := min(a.w-8, 70)
	iw := w - 4
	n := len(f.fields)
	var l []string
	l = append(l, "", "  "+fg(cAccent).Bold(true).Render("Defaults for every site (php.ini)"))
	for i, p := range f.fields {
		txt := fg(cFaint).Render(pad(p.label, 20))
		switch p.kind {
		case 2:
			box := "[ ]"
			if p.on {
				box = fg(cAccent).Render("[x]")
			}
			txt += box
		default:
			txt += "[" + pad(p.in.View(), p.in.Width) + "]"
			if p.unit != "" {
				txt += " " + p.unit
			}
		}
		if i == f.sel {
			l = append(l, tag(i)+onBg(fg(cAccent).Render("▌ ")+txt, iw, cSelBg))
		} else {
			l = append(l, tag(i)+"  "+txt)
		}
	}
	var btns []string
	for i, b := range phpButtons {
		s := lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Padding(0, 2)
		if f.sel == n && i == f.btn {
			s = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 2)
		}
		btns = append(btns, s.Render(b))
	}
	brow := strings.Join(btns, "  ")
	msg := ""
	if f.msg != "" {
		m := trunc(f.msg, iw-4)
		msg = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cAmber).Bold(true).Render(m)
	}
	l = append(l, "", strings.Repeat(" ", max(0, (iw-lipgloss.Width(brow))/2))+brow, msg)
	l = append(l, hintLines(hs("1:↑/↓ move", "1:space toggle", "1:ctrl+s review & save", "0:esc cancel"), iw, "  ")...)
	l, a.dz = harvest(l)
	return frame("PHP defaults", l, w, len(l)+2, cAccent, cAccent)
}
