package ui

import (
	"os"
	"regexp"
	"strconv"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"strings"

	"tsa/internal/nginx"
)

// editor is the built-in, deliberately simple text editor (no undo, no syntax colouring).
type editor struct {
	ta   textarea.Model
	row  row
	orig string
	// a failed save leaves the text here; errMsg is nginx's complaint, errLine (1-based, 0 = unknown) where.
	errMsg  string
	errLine int
	errRow  int                       // errLine's first screen row inside the text area (wrapped lines count), -1 = none
	h       int                       // textarea rows available when no error row is showing
	title   string                    // overrides the "Edit · <file>" title (files other than a vhost)
	save    func(text string) tea.Cmd // overrides the vhost save pipeline
	find    *findBar
}

const (
	errMark = "\u200b" // zero-width tag the prompt hook puts on the flagged row; editorView finds and removes it
	gutter  = 2        // permanent right-hand margin column: holds the ● on a flagged row
)

var (
	errAt   = regexp.MustCompile(`:(\d+)\s*$`)
	errName = regexp.MustCompile(`"([^"]+)"`)
	cErrBg  = lipgloss.Color("#4a2a3a")
)

// fail records why a save was rejected (nginx -t output) and puts the cursor on the offending line.
func (e *editor) fail(lines []string) {
	e.errMsg, e.errLine, e.errRow = "", 0, -1
	for _, l := range lines {
		if t := strings.TrimSpace(l); strings.Contains(t, "[emerg]") || strings.Contains(t, "[crit]") {
			e.errMsg = strings.TrimPrefix(t, "nginx: ")
			if m := errAt.FindStringSubmatch(t); m != nil {
				e.errLine, _ = strconv.Atoi(m[1])
			}
			// nginx cites the line where a directive ENDS (its ;), so a typo'd name on an earlier line
			// is flagged a line or more late: walk back to the line that starts with the quoted name.
			if n := errName.FindStringSubmatch(t); n != nil && e.errLine > 0 && strings.Contains(t, "unknown directive") {
				ls := strings.Split(e.ta.Value(), "\n")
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
		e.ta.CursorStart()
		for i := 0; i < 100000 && e.ta.Line() > e.errLine-1; i++ {
			e.ta.CursorUp()
		}
		for i := 0; i < 100000 && e.ta.Line() < e.errLine-1; i++ {
			e.ta.CursorDown()
		}
		e.ta.SetCursor(0)
		e.errRow = e.screenRow(e.errLine - 1)
	}
	e.paint()
}

// screenRow is the row of the text area (wrapped lines counted) where logical line n starts.
func (e *editor) screenRow(n int) int {
	c := e.ta // a copy: moving its cursor leaves the real one alone
	for i := 0; i < 100000 && (c.Line() > 0 || c.LineInfo().RowOffset > 0); i++ {
		c.CursorUp()
	}
	r := 0
	for ; r < 100000 && c.Line() < n; r++ {
		c.CursorDown()
	}
	return r
}

// paint applies styles and sizes that depend on the error state.
func (e *editor) paint() {
	bg, num := cSelBg, fg(cAccent).Background(cSelBg)
	if e.errMsg != "" && e.errLine > 0 && e.ta.Line() == e.errLine-1 { // cursor on the flagged line: red, not blue
		bg, num = cErrBg, fg(cRed).Background(cErrBg)
	}
	e.ta.FocusedStyle.CursorLine = lipgloss.NewStyle().Background(bg)
	e.ta.FocusedStyle.CursorLineNumber = num
	e.ta.Focus() // re-point the model at the styles above (Update leaves it reading a stale copy)
	// the error takes a text row, so the shortcut hints stay visible
	h := e.h
	if e.errMsg != "" {
		h--
	}
	if e.find != nil {
		h -= len(e.find.view())
	}
	e.ta.SetHeight(max(3, h))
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
		a.note("Cannot read " + nginx.Base(r.File) + ": " + err.Error())
		return nil
	}
	return a.openEditor(&editor{row: r, orig: orig}, orig)
}

// openEditor shows e with text in it (e.orig is what the file holds now).
func (a *App) openEditor(e *editor, text string) tea.Cmd {
	ta := textarea.New()
	ta.Prompt = ""
	ta.CharLimit = 0
	ta.MaxHeight = 100000
	ta.ShowLineNumbers = true
	ta.Cursor.SetMode(cursor.CursorStatic)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle().Background(cSelBg)
	ta.FocusedStyle.LineNumber = fg(cMute)
	ta.FocusedStyle.CursorLineNumber = fg(cAccent).Background(cSelBg)
	ta.FocusedStyle.Text = fg(cText)
	ta.FocusedStyle.Base = lipgloss.NewStyle()
	ta.SetValue(text) // leaves the cursor at the end
	e.ta = ta
	e.top()
	a.editor = e
	a.editor.errRow = -1
	a.editor.ta.SetPromptFunc(0, func(i int) string { // tags the flagged row; i counts screen rows
		if e := a.editor; e != nil && i == e.errRow {
			return errMark
		}
		return ""
	})
	a.editor.resize(a)
	return a.editor.ta.Focus()
}

func (e *editor) resize(a *App) {
	e.ta.SetWidth(max(20, a.w-8-4))
	e.h = a.logRows()
	e.paint()
}

func (e *editor) dirty() bool { return e.ta.Value() != e.orig }

func (a *App) editorKey(msg tea.KeyMsg) tea.Cmd {
	e := a.editor
	if e.find != nil {
		if ok, cmd := e.findKey(msg); ok {
			e.paint()
			return cmd
		}
	}
	switch msg.String() {
	case "ctrl+f", "ctrl+r":
		if e.find == nil {
			e.find = newFindBar(msg.String() == "ctrl+r")
			e.paint()
			return nil
		}
	case "ctrl+s":
		if e.save != nil {
			return e.save(e.ta.Value())
		}
		f, err := os.CreateTemp("", "tsa-*.conf")
		if err != nil {
			a.note(err.Error())
			return nil
		}
		f.WriteString(e.ta.Value())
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
	case "tab":
		e.ta.InsertString("    ")
		return nil
	}
	var cmd tea.Cmd
	before := e.ta.Value()
	e.ta, cmd = e.ta.Update(msg)
	if e.errMsg != "" && e.ta.Value() != before {
		e.errMsg, e.errLine, e.errRow = "", 0, -1 // edited since the failure: stop flagging it
	}
	e.paint()
	return cmd
}

func (a *App) editorView() string {
	e := a.editor
	ow, oh := a.w-8, a.h-4
	e.paint() // the cursor may have moved onto or off the flagged line
	lines := strings.Split(e.ta.View(), "\n")
	for i, l := range lines {
		if strings.Contains(l, errMark) { // the flagged row: red text on red, wherever the cursor is
			l = strings.ReplaceAll(l, errMark, "")
			if e.ta.Line() != e.errLine-1 { // (the cursor line is already red)
				l = lipgloss.NewStyle().Background(cErrBg).Foreground(cRed).Render(ansi.Strip(l))
			}
			lines[i] = l
		}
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
	lines = append(lines, fg(cMute).Render("ctrl+s review & save   ctrl+f find   ctrl+r replace   esc close   (no undo)"))
	return frame(title, lines, ow, oh, cAccent, cAccent)
}

// top puts the cursor on the first character of the file (SetValue leaves it at the end).
func (e *editor) top() {
	for i := 0; i < 200000 && (e.ta.Line() > 0 || e.ta.LineInfo().RowOffset > 0); i++ {
		e.ta.CursorUp()
	}
	e.ta.CursorStart()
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
	e.errMsg, e.errLine, e.errRow = "", 0, -1
	for _, l := range lastLines(lines, 3) {
		e.errMsg += l + " "
	}
	e.errMsg = strings.TrimSpace(e.errMsg)
	e.paint()
}
