package ui

import (
	"os"
	"regexp"
	"strconv"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	h       int // textarea rows available when no error row is showing
}

var errAt = regexp.MustCompile(`:(\d+)\s*$`)

// fail records why a save was rejected (nginx -t output) and puts the cursor on the offending line.
func (e *editor) fail(lines []string) {
	e.errMsg, e.errLine = "", 0
	for _, l := range lines {
		if t := strings.TrimSpace(l); strings.Contains(t, "[emerg]") || strings.Contains(t, "[crit]") {
			e.errMsg = strings.TrimPrefix(t, "nginx: ")
			if m := errAt.FindStringSubmatch(t); m != nil {
				e.errLine, _ = strconv.Atoi(m[1])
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
	}
	e.paint()
}

// paint colours the cursor line red while an error is showing.
func (e *editor) paint() {
	bg, num := cSelBg, fg(cAccent).Background(cSelBg)
	if e.errMsg != "" {
		bg, num = lipgloss.Color("#4a2a3a"), fg(cRed).Background(lipgloss.Color("#4a2a3a"))
	}
	e.ta.FocusedStyle.Prompt = fg(cRed).Bold(true)
	e.ta.FocusedStyle.CursorLine = lipgloss.NewStyle().Background(bg)
	e.ta.FocusedStyle.CursorLineNumber = num
	// the error takes a text row, so the shortcut hints stay visible
	if e.errMsg != "" {
		e.ta.SetHeight(max(3, e.h-1))
	} else {
		e.ta.SetHeight(e.h)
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
		a.note("Cannot read " + nginx.Base(r.File) + ": " + err.Error())
		return nil
	}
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
	ta.SetValue(orig)
	ta.CursorStart()
	a.editor = &editor{ta: ta, row: r, orig: orig}
	// margin marker: ✖ beside the line nginx rejected (set before the first resize/SetWidth)
	a.editor.ta.SetPromptFunc(2, func(i int) string {
		if e := a.editor; e != nil && e.errLine > 0 && i == e.errLine-1 {
			return "✖ "
		}
		return "  "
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
	switch msg.String() {
	case "ctrl+s":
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
			body: []string{nginx.Base(e.row.File), "", "You have unsaved edits."},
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
		e.errMsg, e.errLine = "", 0 // edited since the failure: stop flagging it
		e.paint()
	}
	return cmd
}

func (a *App) editorView() string {
	e := a.editor
	ow, oh := a.w-8, a.h-4
	lines := strings.Split(e.ta.View(), "\n")
	title := "Edit · " + nginx.Base(e.row.File)
	if e.dirty() {
		title += "  " + fg(cAmber).Render("● modified")
	}
	if e.errMsg != "" {
		lines = append(lines, fg(cRed).Render(trunc("✖ "+e.errMsg+"  (config restored, edits kept)", ow-6)))
	}
	lines = append(lines, fg(cMute).Render("ctrl+s review & save   esc close   (no undo)"))
	return frame(title, lines, ow, oh, cAccent, cAccent)
}
