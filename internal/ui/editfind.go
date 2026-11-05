package ui

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// findBar is the editor's find / replace strip. Matching ignores case.
type findBar struct {
	q, r textinput.Model
	repl bool // the replace field is showing
	onR  bool // focus is on it
	msg  string
}

func newFindBar(repl bool) *findBar {
	b := &findBar{q: newInput("", 30, 200), r: newInput("", 30, 200), repl: repl}
	b.q.Focus()
	return b
}

func (b *findBar) in() *textinput.Model {
	if b.onR {
		return &b.r
	}
	return &b.q
}

func (b *findBar) focus(r bool) {
	b.onR = r && b.repl
	b.q.Blur()
	b.r.Blur()
	b.in().Focus()
}

// lines returns the bar's screen rows.
func (b *findBar) view() []string {
	l := []string{fg(cFaint).Render("Find     ") + "[" + pad(b.q.View(), 30) + "]  " + fg(cAmber).Render(b.msg)}
	if b.repl {
		l = append(l, fg(cFaint).Render("Replace  ")+"["+pad(b.r.View(), 30)+"]  "+fg(cMute).Render("ctrl+r replace   ctrl+a all   tab switch"))
	}
	return l
}

// cursorPos is the cursor as (line, column in runes) of the logical text.
func (e *editor) cursorPos() (int, int) {
	li := e.ta.LineInfo()
	return e.ta.Line(), li.StartColumn + li.ColumnOffset
}

func (e *editor) goTo(line, col int) {
	for i := 0; i < 200000 && e.ta.Line() > line; i++ {
		e.ta.CursorUp()
	}
	for i := 0; i < 200000 && e.ta.Line() < line; i++ {
		e.ta.CursorDown()
	}
	e.ta.SetCursor(col)
}

type pos struct{ line, col int }

// allMatches lists every match of q (ignoring case) in reading order.
func allMatches(text, q string) []pos {
	if q == "" {
		return nil
	}
	q = strings.ToLower(q)
	var out []pos
	for i, l := range strings.Split(text, "\n") {
		low := strings.ToLower(l)
		for from := 0; ; {
			j := strings.Index(low[from:], q)
			if j < 0 {
				break
			}
			out = append(out, pos{i, utf8.RuneCountInString(low[:from+j])})
			from += j + max(1, len(q))
		}
	}
	return out
}

// jump moves to the next (or previous) match from the cursor, wrapping round; inclusive keeps a match under the cursor.
func (e *editor) jump(fwd, inclusive bool) {
	b := e.find
	ms := allMatches(e.ta.Value(), b.q.Value())
	if len(ms) == 0 {
		b.msg = "no match"
		if b.q.Value() == "" {
			b.msg = ""
		}
		return
	}
	cl, cc := e.cursorPos()
	at := -1
	if fwd {
		for i, m := range ms {
			if m.line > cl || (m.line == cl && (m.col > cc || (inclusive && m.col == cc))) {
				at = i
				break
			}
		}
		if at < 0 {
			at = 0
		}
	} else {
		for i := len(ms) - 1; i >= 0; i-- {
			if ms[i].line < cl || (ms[i].line == cl && ms[i].col < cc) {
				at = i
				break
			}
		}
		if at < 0 {
			at = len(ms) - 1
		}
	}
	e.goTo(ms[at].line, ms[at].col)
	b.msg = strconv.Itoa(at+1) + " of " + strconv.Itoa(len(ms))
}

// replaceOne replaces the match under the cursor (if there is one), then moves to the next.
func (e *editor) replaceOne() {
	b := e.find
	l, c := e.cursorPos()
	q := []rune(b.q.Value())
	lines := strings.Split(e.ta.Value(), "\n")
	if len(q) > 0 && l < len(lines) {
		r := []rune(lines[l])
		if c+len(q) <= len(r) && strings.EqualFold(string(r[c:c+len(q)]), string(q)) {
			lines[l] = string(r[:c]) + b.r.Value() + string(r[c+len(q):])
			e.ta.SetValue(strings.Join(lines, "\n"))
			e.goTo(l, c+utf8.RuneCountInString(b.r.Value()))
		}
	}
	e.jump(true, true)
}

func (e *editor) replaceAll() {
	b := e.find
	n := len(allMatches(e.ta.Value(), b.q.Value()))
	if n == 0 {
		return
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(b.q.Value()))
	e.ta.SetValue(re.ReplaceAllLiteralString(e.ta.Value(), b.r.Value()))
	e.top()
	b.msg = "replaced " + strconv.Itoa(n)
}

// findKey handles a key while the find bar has focus. Keys it doesn't use fall through to false.
func (e *editor) findKey(msg tea.KeyMsg) (handled bool, cmd tea.Cmd) {
	b := e.find
	switch msg.String() {
	case "esc":
		e.find = nil
		e.paint()
		return true, nil
	case "enter", "down":
		e.jump(true, false)
	case "up":
		e.jump(false, false)
	case "tab", "shift+tab":
		b.focus(!b.onR)
	case "ctrl+r":
		if !b.repl {
			b.repl = true
			e.paint()
		} else {
			e.replaceOne()
		}
	case "ctrl+a":
		if b.repl {
			e.replaceAll()
		}
	case "ctrl+s":
		return false, nil
	default:
		before := b.q.Value()
		*b.in(), cmd = b.in().Update(msg)
		if b.q.Value() != before {
			e.jump(true, true) // search as you type
		}
	}
	return true, cmd
}
