package ui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

const sidebarW = 26

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (a *App) spinner() string { return spinFrames[a.tick%len(spinFrames)] }

// Version is the app version shown at the foot of the menu; main sets it.
var Version = "dev"

// View hands the screen to Bubble Tea, with the terminal modes the app runs in.
func (a *App) View() tea.View {
	v := tea.NewView(a.render())
	v.AltScreen, v.MouseMode = true, tea.MouseModeCellMotion
	return v
}

// render is the whole screen as text.
func (a *App) render() string {
	if a.w < 72 || a.h < 20 {
		return lipgloss.Place(max(a.w, 1), max(a.h, 1), lipgloss.Center, lipgloss.Center, "Terminal too small (need 72x20)")
	}
	bh := a.h - chrome // header + 2 status rows + footer
	cw := a.w - sidebarW
	var side, content string
	if f := a.under; a.hv != nil && f != nil && f.w == a.w && f.h == a.h {
		// the health view hides the panes: keep the copy drawn when it opened (redrawing the Overview made keys lag)
		side, content, a.zones = f.side, f.content, f.zones
	} else {
		side = pane("Menu", a.sideLines(bh-2), sidebarW, bh, a.focus == focusMenu)
		var clines []string
		clines, a.zones = harvest(a.contentLines(cw-4, bh-2))
		content = pane(sections[a.section].name, clines, cw, bh, a.focus == focusContent)
		a.under = nil
		if a.hv != nil {
			a.under = &frozenPanes{a.w, a.h, side, content, a.zones}
		}
	}
	a.dlg, a.dz = nil, nil
	screen := a.nm(strings.Join([]string{a.header(), a.strip(), lipgloss.JoinHorizontal(lipgloss.Top, side, content), a.footer()}, "\n"))
	place := func(top string) { // draws a dialog and remembers where it is, for the mouse
		screen = overlay(screen, top, a.w, a.h)
		lines := plainLines(top)
		tw := 0
		for _, l := range lines {
			tw = max(tw, len([]rune(l)))
		}
		a.dlg = &dlg{x: max(0, (a.w-tw)/2), y: max(0, (a.h-len(lines))/2), lines: lines, zones: a.dz}
		a.dz = nil
	}
	if a.form != nil {
		place(a.nm(a.formView()))
	}
	if a.pf != nil {
		place(a.pfView())
	}
	if a.dd != nil {
		place(a.nm(a.ddView()))
	}
	if a.dbd != nil {
		place(a.nm(a.dbdView()))
	}
	if a.bd != nil {
		place(a.bdView())
	}
	if a.ns != nil {
		place(a.nm(a.newSiteView()))
	}
	if a.editor != nil {
		place(a.editorView())
	}
	if a.hv != nil {
		place(a.healthViewRender())
	}
	if a.sd != nil {
		place(a.setupView())
	}
	if a.showLog {
		place(a.logView())
	} else if a.progressUp() {
		place(a.progressView())
	}
	if a.pager != nil {
		place(a.pagerView())
	}
	if a.picker != nil {
		place(a.pickerView())
	}
	if a.modal != nil {
		place(a.nm(a.modalView()))
	}
	return a.stampToast(screen) // passing messages float over the top right, above everything
}

func (a *App) header() string {
	left := " ◈ Terminal Server Admin"
	tags := ""
	for _, t := range []struct {
		on  bool
		txt string
	}{{a.opts.Demo, "DEMO"}, {a.opts.DryRun, "DRY RUN"}, {a.opts.Root != "", "FIXTURES"}} {
		if t.on {
			tags += " [" + t.txt + "]"
		}
	}
	right := a.host + tags + "  " + time.Now().Format("15:04:05") + " "
	s := left + strings.Repeat(" ", max(1, a.w-lipgloss.Width(left)-lipgloss.Width(right))) + right
	return lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Render(fitW(s, a.w))
}

// strip is the always-visible two-row status bar: services, then system vitals.
func (a *App) strip() string {
	var chips []string
	for _, u := range units {
		s, ok := a.services[u]
		name := strings.TrimSuffix(u, ".timer")
		switch {
		case !ok:
			chips = append(chips, fg(cMute).Render(a.svcMark(u, "◌")+" "+name))
		case s == "active":
			chips = append(chips, fg(cGreen).Render(a.svcMark(u, "●"))+" "+fg(cText).Render(name))
		default:
			chips = append(chips, fg(cRed).Render(a.svcMark(u, "✖"))+" "+fg(cText).Render(name)+" "+fg(cRed).Render(s))
		}
	}
	m := a.metrics
	sep := fg(cDim).Render("  │  ")
	pct := func(used, total uint64) float64 {
		if total == 0 {
			return 0
		}
		return float64(used) / float64(total)
	}
	mini := func(label string, f float64) string {
		return fg(cMute).Render(label+" ") + segBar(f, 8) + fmt.Sprintf(" %3.0f%%", f*100)
	}
	vit := fg(cMute).Render("up ") + humanDur(m.Uptime) + sep +
		fg(cMute).Render("load ") + fmt.Sprintf("%.2f %.2f %.2f", m.Load[0], m.Load[1], m.Load[2]) + sep +
		mini("mem", pct(m.MemUsed, m.MemTotal)) + sep + mini("swap", pct(m.SwapUsed, m.SwapTotal)) + sep + mini("disk", pct(m.DiskUsed, m.DiskTotal))
	return onBg(" "+strings.Join(chips, "   "), a.w, cPanel) + "\n" + onBg(" "+vit, a.w, cPanel)
}

func (a *App) footer() string {
	nav := []string{"1:↑/↓ select", "3:alt+↑/↓ page", "3:alt+←/→ top/end"}
	scroll := []string{"1:↑/↓ scroll", "3:alt+↑/↓ page", "3:alt+←/→ top/end"}
	tail := []string{"2:r reload", "0:esc menu", "0:q quit", "0:? help"}
	var items []string
	var busy string
	switch {
	case a.busy():
		busy = fg(cAccent).Render(a.spinner()) + " " + a.job.title + "…"
		items = []string{"1:o watch output"}
	case a.focus == focusMenu:
		items = []string{"1:↑/↓ section", "1:enter/→ open", "3:I icons", "3:T theme", "3:S setup", "0:q quit", "0:? help"}
		if a.job != nil {
			items = append(items, "3:o last output")
		}
	case a.section == secCerts:
		items = append([]string{"1:↑/↓ select", "1:enter/R renew", "2:F force", "2:d dry-run", "2:t timer", "3:o last output"}, tail...)
	case a.section == secFirewall && a.cfocus == stopAllow:
		items = append(append(append([]string{}, nav...), "1:u remove", "1:a allow an IP", "2:b block address/range", "2:tab next box"), tail...)
	case a.section == secFirewall && a.fwSearching:
		items = []string{"1:enter keep filter", "0:esc clear filter"}
	case a.section == secFirewall && a.cfocus == stopBans:
		items = append(append(append([]string{}, nav...), "1:enter details", "1:u unblock", "1:/ search", "2:B block its network", "2:a allow an IP", "2:b block address/range", "2:tab next box"), tail...)
	case a.section == secFirewall:
		items = append(append(append([]string{}, scroll...), "1:space/enter expand or collapse", "2:a allow an IP", "2:b block address/range", "2:tab next box"), tail...)
	case a.section == secDatabases && a.dbPane == 1:
		items = append([]string{"1:↑/↓ select", "1:enter download", "1:i restore", "1:tab databases", "1:esc databases", "2:pgup/pgdn page"}, tail...)
	case a.section == secDatabases:
		items = append([]string{"1:↑/↓ select", "1:tab backups", "1:e export", "2:i import", "1:n new", "1:s link site", "2:D delete", "1:esc menu", "2:pgup/pgdn page"}, tail...)
	case a.section == secPHP:
		items = append(append(append([]string{}, scroll...), "1:space/enter show or hide extensions", "1:e edit defaults"), tail...)
	case a.section == secLogs:
		items = append(append(append([]string{}, nav...), "1:enter details", "1:/ search", "2:a/e source", "3:d 444", "2:2-5 status", "2:l choose log", "2:B block IP", "2:L live", "3:c clear"), tail...)
	case a.section == secSites:
		items = append([]string{"1:↑/↓ select", "1:enter settings", "1:n new site", "2:d databases", "2:e export db", "2:D delete", "2:v view/edit", "2:space enable/disable", "3:o last output"}, tail...)
	case a.section == secOverview:
		items = append(append([]string{}, scroll...), append([]string{"1:enter health history"}, tail...)...)
	default:
		items = append([]string{"1:↑/↓ select"}, tail...)
	}
	w := a.w - 2
	var lines []string
	switch {
	default:
		if busy != "" {
			lines = append(lines, busy)
		}
		lines = append(lines, renderHints(hs(items...), w, footerRows-len(lines))...)
	}
	var out []string
	for i := 0; i < footerRows; i++ {
		l := ""
		if i < len(lines) {
			l = " " + lines[i]
		}
		out = append(out, onBg(l, a.w, cPanel))
	}
	return strings.Join(out, "\n")
}

func (a *App) sideLines(h int) []string {
	lines := []string{""}
	for i, s := range sections {
		txt := fmt.Sprintf(" %s  %s", a.icon(i), s.name)
		switch {
		case i == a.section && a.focus == focusMenu:
			lines = append(lines, onBg(fg(cDark).Bold(true).Render(txt), sidebarW-4, cAccent))
		case i == a.section:
			lines = append(lines, onBg(fg(cAccent).Bold(true).Render(txt), sidebarW-4, cSelBg))
		case !s.ready:
			lines = append(lines, fg(cDim).Render(txt+"  soon"))
		default:
			lines = append(lines, fg(cText).Render(txt))
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	return append(lines, fg(cDim).Render(" tsa "+Version))
}

func (a *App) contentLines(w, h int) []string {
	if !sections[a.section].ready {
		return []string{"", fg(cMute).Render("  Coming soon.")}
	}
	switch a.section {
	case secSites:
		return a.sitesLines(w)
	case secCerts:
		return a.certsLines(w)
	case secLogs:
		return a.logsLines(w, h)
	case secPHP:
		return a.phpLines(w, h)
	case secFirewall:
		return a.fwLines(w, h)
	case secDatabases:
		return a.dbLines(w, h)
	}
	return a.overviewLines(w, h)
}

func (a *App) modalView() string {
	m := a.modal
	iw := 44
	for _, l := range m.body {
		iw = max(iw, lipgloss.Width(l)+4)
	}
	if len(m.inputs) > 0 {
		iw = max(iw, 54)
	}
	var btns []string
	keys := buttonKeys(m.buttons)
	for i, b := range m.buttons {
		btns = append(btns, button(b, "", keys[i], i == m.sel, m.disabled(i), m.danger))
	}
	row := strings.Join(btns, "  ")
	lines := []string{""}
	for i, l := range m.body {
		if i == 0 {
			l = fg(cText).Bold(true).Render(l)
		}
		lines = append(lines, "  "+l)
	}
	if len(m.inputs) > 0 {
		lines = append(lines, "")
		for i, in := range m.inputs {
			lab := pad(m.labels[i], 9)
			if i == m.at {
				lab = fg(cAccent).Render(lab)
			} else {
				lab = fg(cFaint).Render(lab)
			}
			lines = append(lines, "  "+lab+"["+pad(in.View(), in.Width()+1)+"]")
			if m.chip != "" && i == m.chipAt {
				st := lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Padding(0, 1)
				if m.onChip {
					st = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 1)
				}
				lines = append(lines, "  "+strings.Repeat(" ", 9)+st.Render(m.chip)) // the button's left edge sits under the field's [
			}
		}
		if m.live != nil {
			r := m.live()
			c := cAmber
			if r.bad {
				c = cRed
			}
			lines = append(lines, "")
			for _, ln := range r.lines {
				for _, w := range wrap(ln, iw-4) {
					lines = append(lines, "  "+fg(c).Render(w))
				}
			}
		}
	}
	if m.corner != nil { // top right, on the heading line
		if c := m.corner(); c != "" && len(lines) > 1 {
			lines[1] += strings.Repeat(" ", max(1, iw+1-lipgloss.Width(lines[1])-lipgloss.Width(c))) + c
		}
	}
	lines = append(lines, "", strings.Repeat(" ", max(0, (iw-lipgloss.Width(row))/2))+row, "")
	c := cAccent
	if m.danger {
		c = cRed
	}
	return frame(m.title, lines, iw+4, len(lines)+2, c, c)
}

func colorize(l string) string {
	low := strings.ToLower(l)
	switch {
	case strings.HasPrefix(l, "$ "), strings.HasPrefix(l, stepMark):
		return fg(cAccent).Bold(strings.HasPrefix(l, stepMark)).Render(l)
	case strings.HasPrefix(l, "✔") || strings.Contains(low, "congratulations") || strings.Contains(low, "(success)") || strings.Contains(low, "is ok") || strings.Contains(low, "successful"):
		return fg(cGreen).Render(l)
	case strings.HasPrefix(l, "✖") || strings.Contains(low, "error") || strings.Contains(low, "fail"):
		return fg(cRed).Render(l)
	}
	return fg(cText).Render(l)
}

func (a *App) logView() string {
	j := a.job
	ow, oh := a.w-8, a.h-chrome
	rows := a.logRows()
	start := max(0, len(j.lines)-rows)
	if !a.follow {
		start = min(a.logTop, start)
	}
	var lines []string
	for _, l := range j.lines[start:min(len(j.lines), start+rows)] {
		lines = append(lines, colorize(l))
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	state := fg(cGreen).Render("✔ done")
	if j.running {
		state = fg(cAccent).Render(a.spinner() + " running")
	} else if j.err != nil {
		state = fg(cRed).Render("✖ failed")
	}
	lines = append(lines, footerRow(ow-4, a.outputHints(), buttonRow([]string{"Close"}, nil, 0, nil, nil)))
	return frame("Output · "+j.title+"  "+state, lines, ow, oh, cAccent, cAccent)
}

type frozenPanes struct {
	w, h          int
	side, content string
	zones         map[int]int
}
