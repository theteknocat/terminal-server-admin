package ui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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
	pick    func(i int) tea.Cmd
	cancel  func()                    // esc/q: dismiss without choosing
	edit    func() tea.Cmd            // e (viewer only): built-in editor
	more    []string                  // extra footer hints ("1:B block") for the keys in extra
	extra   map[string]func() tea.Cmd // other keys that close the pager and start something (log entry: B blocks the client)
}

// pagerHints are the keys shown under the pager: its own, plus the extras its opener named.
func (a *App) pagerHints() []hint {
	p := a.pager
	h := hs("1:↑/↓ scroll", "2:alt+↑/↓ page", "3:g top", "3:G end", "0:esc close")
	if p.edit != nil {
		h = hs("1:↑/↓ scroll", "1:e edit", "0:esc close")
	}
	h = append(h, hs(p.more...)...)
	if len(p.buttons) > 0 {
		h = hs("1:↑/↓ scroll", "1:←/→ choose", "1:enter confirm", "0:esc cancel")
	}
	return h
}

func (a *App) pagerRows() int {
	r := a.baseRows() - extraHintRows(a.pagerHints(), a.w-12)
	if len(a.pager.buttons) > 0 {
		r -= 2
	}
	return max(1, r)
}

func (a *App) pagerKey(k string) tea.Cmd {
	p := a.pager
	rows := a.pagerRows()
	maxTop := max(0, len(p.lines)-rows)
	if f, ok := p.extra[k]; ok {
		a.pager = nil
		return f()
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
		if n := len(p.buttons); n > 0 {
			p.sel = (p.sel + n - 1) % n
		}
	case "right", "l", "tab":
		if n := len(p.buttons); n > 0 {
			p.sel = (p.sel + 1) % n
		}
	case "e":
		if p.edit != nil {
			a.pager = nil
			return p.edit()
		}
	case "esc", "q":
		a.pager = nil
		if p.cancel != nil {
			p.cancel()
		}
		return nil
	case "enter":
		a.pager = nil
		if len(p.buttons) > 0 {
			return p.pick(p.sel)
		}
		return nil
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
	if len(p.buttons) > 0 {
		var btns []string
		for i, b := range p.buttons {
			st := lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Padding(0, 2)
			if i == p.sel {
				st = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 2)
			}
			btns = append(btns, st.Render(b))
		}
		row := strings.Join(btns, "  ")
		lines = append(lines, "", strings.Repeat(" ", max(0, (ow-4-lipgloss.Width(row))/2))+row)
	}
	lines = append(lines, hintLines(a.pagerHints(), ow-4, "")...)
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
