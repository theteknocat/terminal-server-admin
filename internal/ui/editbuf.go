package ui

import (
	"image/color"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
)

// buf is the editor's text: a slice of lines and a cursor (column in runes). Drawing touches only the visible rows,
// so the cost of a keypress doesn't depend on the size of the file.
type buf struct {
	lines    []string
	row, col int
	want     int // column to return to when moving up/down over shorter lines
	top      int // first visible line
	left     int // first visible screen column (long lines scroll sideways; nothing wraps)
}

func (b *buf) set(s string) {
	b.lines = strings.Split(s, "\n")
	b.row, b.col, b.want, b.top, b.left = 0, 0, 0, 0, 0
}

func (b *buf) value() string { return strings.Join(b.lines, "\n") }

func (b *buf) runes() []rune { return []rune(b.lines[b.row]) }

func (b *buf) clamp() {
	b.row = max(0, min(b.row, len(b.lines)-1))
	b.col = max(0, min(b.col, len([]rune(b.lines[b.row]))))
}

func (b *buf) moveTo(row, col int) {
	b.row, b.col = row, col
	b.clamp()
	b.want = b.col
}

// insert adds text (which may hold newlines) at the cursor.
func (b *buf) insert(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	r := b.runes()
	head, tail := string(r[:b.col]), string(r[b.col:])
	parts := strings.Split(s, "\n")
	if len(parts) == 1 {
		b.lines[b.row] = head + s + tail
		b.col += len([]rune(s))
	} else {
		last := parts[len(parts)-1]
		repl := append([]string{head + parts[0]}, parts[1:len(parts)-1]...)
		repl = append(repl, last+tail)
		b.lines = append(b.lines[:b.row], append(repl, b.lines[b.row+1:]...)...)
		b.row += len(parts) - 1
		b.col = len([]rune(last))
	}
	b.want = b.col
}

// newline splits the line, carrying its indentation to the new one.
func (b *buf) newline() {
	indent := ""
	for _, c := range b.lines[b.row] {
		if c != ' ' && c != '\t' {
			break
		}
		indent += string(c)
	}
	if len(indent) > b.col { // splitting inside the indent
		indent = indent[:b.col]
	}
	b.insert("\n" + indent)
}

func (b *buf) backspace() bool {
	if b.col > 0 {
		r := b.runes()
		b.lines[b.row] = string(r[:b.col-1]) + string(r[b.col:])
		b.col--
	} else if b.row > 0 {
		prev := []rune(b.lines[b.row-1])
		b.lines[b.row-1] += b.lines[b.row]
		b.lines = append(b.lines[:b.row], b.lines[b.row+1:]...)
		b.row--
		b.col = len(prev)
	} else {
		return false
	}
	b.want = b.col
	return true
}

func (b *buf) del() bool {
	r := b.runes()
	if b.col < len(r) {
		b.lines[b.row] = string(r[:b.col]) + string(r[b.col+1:])
	} else if b.row < len(b.lines)-1 {
		b.lines[b.row] += b.lines[b.row+1]
		b.lines = append(b.lines[:b.row+1], b.lines[b.row+2:]...)
	} else {
		return false
	}
	return true
}

func (b *buf) left1() {
	if b.col > 0 {
		b.col--
	} else if b.row > 0 {
		b.row--
		b.col = len(b.runes())
	}
	b.want = b.col
}

func (b *buf) right1() {
	if b.col < len(b.runes()) {
		b.col++
	} else if b.row < len(b.lines)-1 {
		b.row++
		b.col = 0
	}
	b.want = b.col
}

func (b *buf) vert(d int) {
	b.row = max(0, min(len(b.lines)-1, b.row+d))
	b.col = min(b.want, len(b.runes()))
}

func isWord(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' }

func (b *buf) wordLeft() {
	if b.col == 0 {
		b.left1()
		return
	}
	r := b.runes()
	for b.col > 0 && !isWord(r[b.col-1]) {
		b.col--
	}
	for b.col > 0 && isWord(r[b.col-1]) {
		b.col--
	}
	b.want = b.col
}

func (b *buf) wordRight() {
	r := b.runes()
	if b.col >= len(r) {
		b.right1()
		return
	}
	for b.col < len(r) && !isWord(r[b.col]) {
		b.col++
	}
	for b.col < len(r) && isWord(r[b.col]) {
		b.col++
	}
	b.want = b.col
}

// scroll keeps the cursor inside a window of rows lines and cols columns.
func (b *buf) scroll(rows, cols int) {
	if b.row < b.top {
		b.top = b.row
	}
	if b.row >= b.top+rows {
		b.top = b.row - rows + 1
	}
	b.top = max(0, min(b.top, max(0, len(b.lines)-rows)))
	v := visualCol(b.runes(), b.col)
	if v < b.left {
		b.left = v
	}
	if v >= b.left+cols-1 {
		b.left = v - cols + 2
	}
	b.left = max(0, b.left)
}

const tabW = 4

// visualCol is the screen column of rune index col once tabs are expanded.
func visualCol(r []rune, col int) int {
	v := 0
	for i := 0; i < col && i < len(r); i++ {
		if r[i] == '\t' {
			v += tabW - v%tabW
		} else {
			v++
		}
	}
	return v
}

// token classes
const (
	tPlain = iota
	tComment
	tKey
	tString
	tNumber
	tVar
	tPunct
	tSection
)

var tokStyle = map[byte]lipgloss.Style{
	tPlain:   fg(cText),
	tComment: fg(cMute),
	tKey:     fg(cAccent),
	tString:  fg(cGreen),
	tNumber:  fg(cAmber),
	tVar:     fg(cPurple),
	tPunct:   fg(cFaint),
	tSection: fg(cCyan).Bold(true),
}

func isDigitish(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '-' || s[i] == '.') {
		i++
	}
	if i == 0 {
		return false
	}
	switch strings.ToLower(s[i:]) {
	case "", "k", "m", "g", "s", "ms", "h", "d", "kb", "mb", "gb":
		return true
	}
	return false
}

// classify gives each rune of a line a token class. kind is "nginx", "ini" or "" for plain text.
func classify(line []rune, kind string) []byte {
	cls := make([]byte, len(line))
	n := len(line)
	switch kind {
	case "ini":
		i := 0
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		switch {
		case i >= n:
		case line[i] == ';' || line[i] == '#':
			fill(cls, i, n, tComment)
		case line[i] == '[':
			fill(cls, i, n, tSection)
		default:
			eq := -1
			for j := i; j < n; j++ {
				if line[j] == '=' {
					eq = j
					break
				}
			}
			if eq < 0 {
				return cls
			}
			fill(cls, i, eq, tKey)
			cls[eq] = tPunct
			valueClasses(line, cls, eq+1, true)
		}
	case "nginx":
		i := 0
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i < n && line[i] == '#' {
			fill(cls, i, n, tComment)
			return cls
		}
		// the first word of a statement is the directive
		j := i
		for j < n && line[j] != ' ' && line[j] != '\t' && line[j] != ';' && line[j] != '{' && line[j] != '}' {
			j++
		}
		fill(cls, i, j, tKey)
		valueClasses(line, cls, j, false)
	}
	return cls
}

func fill(cls []byte, a, b int, c byte) {
	for i := a; i < b && i < len(cls); i++ {
		cls[i] = c
	}
}

// valueClasses colours the rest of a line: strings, $variables, numbers, punctuation, and a trailing comment.
func valueClasses(line []rune, cls []byte, from int, ini bool) {
	n := len(line)
	for i := from; i < n; {
		c := line[i]
		switch {
		case c == '"' || c == '\'':
			j := i + 1
			for j < n && line[j] != c {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			j = min(n-1, j)
			fill(cls, i, j+1, tString)
			i = j + 1
		case (c == ';' && ini) || (c == '#' && !ini && (i == 0 || line[i-1] == ' ' || line[i-1] == ';')):
			fill(cls, i, n, tComment)
			return
		case c == '$' && !ini:
			j := i + 1
			for j < n && (isWord(line[j])) {
				j++
			}
			fill(cls, i, j, tVar)
			i = j
		case c == ';' || c == '{' || c == '}' || c == '=':
			cls[i] = tPunct
			i++
		case c == ' ' || c == '\t':
			i++
		default:
			j := i
			for j < n && line[j] != ' ' && line[j] != '\t' && line[j] != ';' && line[j] != '{' && line[j] != '}' && line[j] != '"' && line[j] != '\'' {
				j++
			}
			if w := string(line[i:j]); isDigitish(w) {
				fill(cls, i, j, tNumber)
			} else if ini && (strings.EqualFold(w, "on") || strings.EqualFold(w, "off") || strings.EqualFold(w, "true") || strings.EqualFold(w, "false") || strings.EqualFold(w, "none")) {
				fill(cls, i, j, tNumber)
			}
			i = max(j, i+1)
		}
	}
}

// renderLine draws the part of a line between screen columns left and left+width. cur is the cursor's rune index
// (-1 = none); bg, when set, is the row's background (cursor line, flagged line).
func renderLine(line string, kind string, left, width, cur, sel int, bg color.Color, curStyle lipgloss.Style) string {
	r := []rune(line)
	cls := classify(r, kind)
	var out strings.Builder
	v := 0
	type seg struct {
		c   rune
		cls byte
		cur bool
	}
	var segs []seg
	emit := func(c rune, k byte, isCur bool) {
		if v >= left && v < left+width {
			segs = append(segs, seg{c, k, isCur})
		}
		v++
	}
	for i, c := range r {
		if c == '\t' {
			w := tabW - v%tabW
			for k := 0; k < w; k++ {
				emit(' ', cls[i], i >= cur && i < cur+max(1, sel) && (i == cur && k == 0 || i > cur))
			}
			continue
		}
		emit(c, cls[i], cur >= 0 && i >= cur && i < cur+max(1, sel))
	}
	if cur == len(r) {
		emit(' ', tPlain, true)
	}
	var run strings.Builder
	var runCls byte = 255
	flush := func() {
		if run.Len() > 0 {
			st := tokStyle[runCls]
			if bg != nil {
				st = st.Background(bg)
			}
			out.WriteString(st.Render(run.String()))
			run.Reset()
		}
	}
	for _, s := range segs {
		if s.cur {
			flush()
			runCls = 255
			out.WriteString(curStyle.Render(string(s.c)))
			continue
		}
		if s.cls != runCls {
			flush()
			runCls = s.cls
		}
		run.WriteRune(s.c)
	}
	flush()
	return out.String()
}
