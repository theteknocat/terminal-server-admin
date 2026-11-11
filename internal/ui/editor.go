package ui

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/nginx"
)

// editor is the built-in, deliberately simple text editor (no undo, no wrapping; nginx and ini files are coloured).
type editor struct {
	b    buf
	row  row
	orig string
	// a failed save leaves the text here; errMsg is the check's complaint, errLine (1-based, 0 = unknown) where.
	errMsg  string
	errLine int
	h       int                       // text rows available when no error or find row is showing
	title   string                    // overrides the "Edit · <file>" title (files other than a vhost)
	kind    string                    // highlighting: "nginx", "ini" or ""
	save    func(text string) tea.Cmd // overrides the vhost save pipeline
	find    *findBar
}

const gutter = 2 // permanent right-hand margin column: holds the ● on a flagged row

var (
	errAt   = regexp.MustCompile(`:(\d+)\s*$`)
	errName = regexp.MustCompile(`"([^"]+)"`)
	cErrBg  = lipgloss.Color("#4a2a3a")
)

func (e *editor) value() string         { return e.b.value() }
func (e *editor) cursorPos() (int, int) { return e.b.row, e.b.col }
func (e *editor) goTo(line, col int)    { e.b.moveTo(line, col) }
func (e *editor) top()                  { e.b.moveTo(0, 0) }

// setValue replaces the text and puts the cursor at the top.
func (e *editor) setValue(s string) { e.b.set(s) }

// fail records why a save was rejected (nginx -t output) and puts the cursor on the offending line.
func (e *editor) fail(lines []string) {
	e.errMsg, e.errLine = "", 0
	for _, l := range lines {
		if t := strings.TrimSpace(l); strings.Contains(t, "[emerg]") || strings.Contains(t, "[crit]") {
			e.errMsg = strings.TrimPrefix(t, "nginx: ")
			if m := errAt.FindStringSubmatch(t); m != nil {
				e.errLine, _ = strconv.Atoi(m[1])
			}
			// nginx cites the line where a directive ENDS (its ;), so a typo'd name on an earlier line
			// is flagged a line or more late: walk back to the line that starts with the quoted name.
			if n := errName.FindStringSubmatch(t); n != nil && e.errLine > 0 && strings.Contains(t, "unknown directive") {
				ls := e.b.lines
				for i := e.errLine - 1; i >= 0 && i >= e.errLine-10 && i < len(ls); i-- {
					if strings.HasPrefix(strings.TrimSpace(ls[i]), n[1]) {
						e.errLine = i + 1
						break
					}
				}
			}
			break
		}
	}
	if e.errMsg == "" {
		e.errMsg = "save failed, config restored (see the job output)"
	}
	if e.errLine > 0 {
		e.goTo(e.errLine-1, 0)
	}
}

func (a *App) startEditor() tea.Cmd {
	if len(a.rows) == 0 {
		return nil
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	r := a.rows[a.siteCur]
	orig, err := a.src.ReadConfig(r.File)
	if err != nil {
		a.alert("Can't open "+nginx.Base(r.File), err.Error())
		return nil
	}
	return a.openEditor(&editor{row: r, orig: orig, kind: "nginx"}, orig)
}

// openEditor shows e with text in it (e.orig is what the file holds now).
func (a *App) openEditor(e *editor, text string) tea.Cmd {
	e.setValue(text)
	a.editor = e
	e.resize(a)
	return nil
}

func (e *editor) resize(a *App) { e.h = max(3, a.baseRows()) }

// editorHints are the hints left of the editor's buttons.
func editorHints() []hint { return hs("2:alt+↑/↓ page", "3:(no undo)") }

// editorButtons are the footer buttons with their Ctrl keys (no shortcut letters: the editor takes typing). Replace is left
// out of a narrow dialog; its key still works.
func editorButtons(width int) (labels, notes []string) {
	labels, notes = []string{"Review & save", "Find", "Replace", "Close"}, []string{"^S", "^F", "^R", ""}
	if width < 90 {
		labels, notes = []string{"Review & save", "Find", "Close"}, []string{"^S", "^F", ""}
	}
	return
}

// rows is how many text rows show: the error and find strips take theirs.
func (e *editor) rows() int {
	h := e.h
	if e.errMsg != "" {
		h--
	}
	if e.find != nil {
		h -= len(e.find.view())
	}
	return max(3, h)
}

func (e *editor) dirty() bool { return e.value() != e.orig }

// edited is called after any change to the text: a flagged error no longer applies.
func (e *editor) edited() {
	e.errMsg, e.errLine = "", 0
}

func (a *App) editorKey(msg tea.KeyMsg) tea.Cmd {
	e := a.editor
	if e.find != nil {
		if ok, cmd := e.findKey(msg); ok {
			return cmd
		}
	}
	b := &e.b
	k := msg.String()
	switch k {
	case "ctrl+f", "ctrl+r":
		e.find = newFindBar(k == "ctrl+r")
		return nil
	case "ctrl+s":
		if e.save != nil {
			return e.save(e.value())
		}
		f, err := os.CreateTemp("", "tsa-*.conf")
		if err != nil {
			a.alert("Error", err.Error())
			return nil
		}
		f.WriteString(e.value())
		f.Close()
		return a.onEdited(editDone{row: e.row, orig: e.orig, tmp: f.Name()})
	case "esc":
		if !e.dirty() {
			a.editor = nil
			return nil
		}
		a.modal = &modal{title: "Discard changes?", danger: true, buttons: []string{"Keep editing", "Discard"},
			body: []string{e.name(), "", "You have unsaved edits."},
			pick: func(i int) tea.Cmd {
				if i == 1 {
					a.editor = nil
				}
				return nil
			}}
		return nil
	case "left":
		b.left1()
	case "right":
		b.right1()
	case "up":
		b.vert(-1)
	case "down":
		b.vert(1)
	case "pgup", "alt+up":
		b.vert(-e.rows())
	case "pgdown", "alt+down":
		b.vert(e.rows())
	case "alt+left", "alt+b":
		b.wordLeft()
	case "alt+right", "alt+f":
		b.wordRight()
	case "home", "ctrl+a":
		b.moveTo(b.row, 0)
	case "end", "ctrl+e":
		b.moveTo(b.row, len(b.runes()))
	case "ctrl+home":
		b.moveTo(0, 0)
	case "ctrl+end":
		b.moveTo(len(b.lines)-1, len(b.lines[len(b.lines)-1]))
	case "enter":
		b.newline()
		e.edited()
	case "backspace":
		if b.backspace() {
			e.edited()
		}
	case "delete", "ctrl+d":
		if b.del() {
			e.edited()
		}
	case "tab":
		b.insert("    ")
		e.edited()
	case "ctrl+k": // delete the rest of the line
		b.lines[b.row] = string(b.runes()[:b.col])
		e.edited()
	default:
		switch {
		case msg.Type == tea.KeySpace:
			b.insert(" ")
			e.edited()
		case msg.Type == tea.KeyRunes && !msg.Alt:
			b.insert(string(msg.Runes)) // a paste may hold newlines
			e.edited()
		}
	}
	return nil
}

func (a *App) editorView() string {
	e := a.editor
	ow, oh := a.w-8, a.h-chrome
	iw := ow - 4
	rows := e.rows()
	b := &e.b
	numW := len(strconv.Itoa(len(b.lines)))
	textW := max(10, iw-numW-1-gutter)
	b.scroll(rows, textW)

	curStyle := lipgloss.NewStyle().Reverse(true)
	var lines []string
	for i := b.top; i < b.top+rows; i++ {
		if i >= len(b.lines) {
			lines = append(lines, "")
			continue
		}
		var bg lipgloss.Color
		num, mark := fg(cMute), " "
		switch {
		case e.errMsg != "" && i == e.errLine-1:
			bg, num, mark = cErrBg, fg(cRed), fg(cRed).Background(cErrBg).Render("●")
		case i == b.row:
			bg, num = cSelBg, fg(cAccent)
		}
		cur := -1
		if i == b.row {
			cur = b.col
		}
		body := renderLine(b.lines[i], e.kind, b.left, textW, cur, e.matchLen(i), bg, curStyle)
		padSt := lipgloss.NewStyle()
		if bg != "" {
			padSt = padSt.Background(bg)
			num = num.Background(bg)
		}
		fillN := max(0, textW-lipgloss.Width(body))
		lines = append(lines, num.Render(strings.Repeat(" ", numW-len(strconv.Itoa(i+1)))+strconv.Itoa(i+1)+" ")+body+padSt.Render(strings.Repeat(" ", fillN))+padSt.Render(" ")+mark)
	}
	title := "Edit · " + e.name()
	if e.dirty() {
		title += "  " + fg(cAmber).Render("● modified")
	}
	if e.errMsg != "" {
		lines = append(lines, fg(cRed).Render(trunc("✖ "+e.errMsg+"  (config restored, edits kept)", ow-6)))
	}
	if e.find != nil {
		lines = append(lines, e.find.view()...)
	}
	labels, notes := editorButtons(ow)
	lines = append(lines, footerRow(ow-4, editorHints(), buttonRowKeys(labels, notes, make([]rune, len(labels)), -1, nil, nil)))
	return frame(title, lines, ow, oh, cAccent, cAccent)
}

// name is the file being edited, for titles.
func (e *editor) name() string {
	if e.title != "" {
		return e.title
	}
	return nginx.Base(e.row.File)
}

// failText shows why a save was rejected (the check's own output) without a line to flag.
func (e *editor) failText(lines []string) {
	e.errMsg, e.errLine = "", 0
	for _, l := range lastLines(lines, 3) {
		e.errMsg += l + " "
	}
	e.errMsg = strings.TrimSpace(e.errMsg)
}

// matchLen is the length of the find match sitting under the cursor on line i (0 if none), so it shows selected.
func (e *editor) matchLen(i int) int {
	if e.find == nil || i != e.b.row {
		return 0
	}
	q := []rune(e.find.q.Value())
	r := e.b.runes()
	if len(q) == 0 || e.b.col+len(q) > len(r) || !strings.EqualFold(string(r[e.b.col:e.b.col+len(q)]), string(q)) {
		return 0
	}
	return len(q)
}
