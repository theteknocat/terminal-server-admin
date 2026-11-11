package ui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// pager is a scrollable read-only overlay: used for viewing a config and for reviewing a diff
// (with Apply/Discard buttons).
type pager struct {
	title   string
	lines   []string
	diff    bool
	help    bool
	raw     bool // lines are already styled
	top     int
	buttons []string
	sel     int
	selSet  bool
	pick    func(i int) tea.Cmd
	cancel  func()                    // esc/q: dismiss without choosing
	edit    func() tea.Cmd            // e (viewer only): built-in editor
	more    []string                  // extra footer hints ("1:B block") for the keys in extra
	extra   map[string]func() tea.Cmd // other keys that close the pager and start something (log entry: B blocks the client)
}

// pbtn is a button of the pager's footer.
type pbtn struct {
	label, note string
	act         func() tea.Cmd
}

// pagerBtns are the pager's buttons. A review (diff) has its own (Apply/Discard). A viewer gets Close, Edit where it can,
// and a button for each extra key of its opener whose hint reads "<letter> <label starting with that letter>".
func (a *App) pagerBtns() []pbtn {
	p := a.pager
	var out []pbtn
	if len(p.buttons) > 0 {
		for i, b := range p.buttons {
			i := i
			out = append(out, pbtn{label: b, act: func() tea.Cmd { a.pager = nil; return p.pick(i) }})
		}
		return out
	}
	for _, m := range p.more {
		_, rest, _ := strings.Cut(m, ":")
		key, label, _ := strings.Cut(rest, " ")
		if f, ok := p.extra[key]; ok && len([]rune(key)) == 1 && label != "" && strings.EqualFold(label[:1], key) {
			out = append(out, pbtn{label: strings.ToUpper(label[:1]) + label[1:], act: func() tea.Cmd { a.pager = nil; return f() }})
		}
	}
	if p.edit != nil {
		out = append(out, pbtn{label: "Edit", act: func() tea.Cmd { a.pager = nil; return p.edit() }})
	}
	return append(out, pbtn{label: "Close", act: func() tea.Cmd {
		a.pager = nil
		if p.cancel != nil {
			p.cancel()
		}
		return nil
	}})
}

// pagerHints are the navigation keys shown on the left of the pager's footer (the buttons are on the right).
func (a *App) pagerHints() []hint {
	h := hs("1:↑/↓ scroll", "2:alt+↑/↓ page", "3:g top", "3:G end")
	// extra keys of the opener that did not become buttons stay hints
	btns := a.pagerBtns()
	have := map[string]bool{}
	for _, b := range btns {
		have[strings.ToLower(b.label[:1])] = true
	}
	for _, m := range a.pager.more {
		_, rest, _ := strings.Cut(m, ":")
		if key, _, _ := strings.Cut(rest, " "); !have[strings.ToLower(key)] {
			h = append(h, hs(m)...)
		}
	}
	return h
}

func (a *App) pagerRows() int { return a.baseRows() }

func (a *App) pagerLabels() []string {
	var l []string
	for _, b := range a.pagerBtns() {
		l = append(l, b.label)
	}
	return l
}

// pagerSel is the focused button: a review keeps the one its opener chose; a viewer starts on Close, so enter closes as before.
func (a *App) pagerSel() int {
	p := a.pager
	if len(p.buttons) == 0 && !p.selSet {
		p.sel, p.selSet = len(a.pagerBtns())-1, true
	}
	return p.sel
}

func (a *App) pagerKey(k string) tea.Cmd {
	p := a.pager
	rows := a.pagerRows()
	maxTop := max(0, len(p.lines)-rows)
	if f, ok := p.extra[k]; ok {
		a.pager = nil
		return f()
	}
	btns := a.pagerBtns()
	if i := accessKey(k, a.pagerLabels(), true, nil); i >= 0 { // a button's letter
		return btns[i].act()
	}
	switch k {
	case "up", "k":
		p.top--
	case "down", "j":
		p.top++
	case "pgup", "alt+up":
		p.top -= rows
	case "pgdown", " ", "alt+down":
		p.top += rows
	case "g", "home", "alt+left":
		p.top = 0
	case "G", "end", "alt+right":
		p.top = maxTop
	case "left", "h", "shift+tab":
		a.pagerSel()
		p.sel = (p.sel + len(btns) - 1) % len(btns)
	case "right", "l", "tab":
		a.pagerSel()
		p.sel = (p.sel + 1) % len(btns)
	case "esc", "q":
		a.pager = nil
		if p.cancel != nil {
			p.cancel()
		}
		return nil
	case "enter":
		return btns[min(a.pagerSel(), len(btns)-1)].act()
	}
	p.top = min(max(0, p.top), maxTop)
	return nil
}

func colorizeDiff(l string) string {
	switch {
	case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		return fg(cMute).Bold(true).Render(l)
	case strings.HasPrefix(l, "@@"):
		return fg(cCyan).Render(l)
	case strings.HasPrefix(l, "+"):
		return fg(cGreen).Render(l)
	case strings.HasPrefix(l, "-"):
		return fg(cRed).Render(l)
	}
	return fg(cText).Render(l)
}

func colorizeConf(l string) string {
	t := strings.TrimSpace(l)
	switch {
	case strings.HasPrefix(t, "#"):
		return fg(cMute).Render(l)
	case strings.HasPrefix(t, "server") || strings.HasPrefix(t, "location"):
		return fg(cAccent).Render(l)
	}
	return fg(cText).Render(l)
}

func (a *App) pagerView() string {
	p := a.pager
	ow, oh := a.w-8, a.h-chrome
	rows := a.pagerRows()
	var lines []string
	for _, l := range p.lines[min(p.top, len(p.lines)):min(len(p.lines), p.top+rows)] {
		if p.raw {
			lines = append(lines, l)
		} else if p.diff {
			lines = append(lines, colorizeDiff(l))
		} else if p.help {
			lines = append(lines, colorizeHelp(l))
		} else {
			lines = append(lines, colorizeConf(l))
		}
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	btns := a.pagerBtns()
	var labels []string
	for _, b := range btns {
		labels = append(labels, b.label)
	}
	lines = append(lines, footerRow(ow-4, a.pagerHints(), buttonRow(labels, nil, a.pagerSel(), nil, nil)))
	return frame(p.title, lines, ow, oh, cAccent, cAccent)
}

// unifiedDiff shells out to diff -u (diffutils); falls back to showing the new content.
func unifiedDiff(orig, next, name string) []string {
	write := func(s string) string {
		f, err := os.CreateTemp("", "tsa-diff-*")
		if err != nil {
			return ""
		}
		f.WriteString(s)
		f.Close()
		return f.Name()
	}
	pa, pb := write(orig), write(next)
	defer os.Remove(pa)
	defer os.Remove(pb)
	out, _ := exec.Command("diff", "-u", "--label", "a/"+name, "--label", "b/"+name, pa, pb).Output() // exit 1 just means "differs"
	if len(out) == 0 {
		return append([]string{"(diff unavailable — showing the new content)", ""}, strings.Split(next, "\n")...)
	}
	return strings.Split(strings.TrimRight(string(out), "\n"), "\n")
}

func colorizeHelp(l string) string {
	switch {
	case strings.HasPrefix(l, "## "):
		return fg(cAccent).Bold(true).Render(strings.TrimPrefix(l, "## "))
	case strings.HasPrefix(l, "    "):
		return colorizeConf(l)
	}
	return fg(cText).Render(l)
}
