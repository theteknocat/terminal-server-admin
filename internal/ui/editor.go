package ui

import (
	"os"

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
	a.editor.resize(a)
	return a.editor.ta.Focus()
}

func (e *editor) resize(a *App) {
	e.ta.SetWidth(max(20, a.w-8-4))
	e.ta.SetHeight(a.logRows())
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
	e.ta, cmd = e.ta.Update(msg)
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
	lines = append(lines, fg(cMute).Render("ctrl+s review & save   esc close   (no undo)"))
	return frame(title, lines, ow, oh, cAccent, cAccent)
}
