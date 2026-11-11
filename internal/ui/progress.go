package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// stepMark starts a line of a job's output that names the step now starting ("▸ Issuing the certificate"). The progress
// dialog shows the steps; the output view shows them as headings.
const stepMark = "▸ "

// progressUp reports whether the progress dialog is showing: from the moment a job that asked for one starts until its
// confirmation is closed. (A failed job gets the failure dialog instead.) Opening the output hides it, closing the
// output brings it back.
func (a *App) progressUp() bool {
	j := a.job
	return j != nil && j.progress && !a.showLog && !j.dismissed && (j.running || j.err == nil)
}

func (a *App) progressKey(k string) tea.Cmd {
	j := a.job
	finished := !j.running
	labels := []string{"Show details"}
	if finished {
		labels = append(labels, "Close")
	}
	switch accessKey(k, labels, true, nil) {
	case 0:
		a.showLog, a.follow = true, true
		return nil
	case 1:
		j.dismissed = true
		return nil
	}
	switch k {
	case "o":
		a.showLog, a.follow = true, true
	case "left", "right", "h", "l", "tab", "shift+tab":
		if finished {
			j.sel = 1 - j.sel
		}
	case "enter", " ":
		if !finished || j.sel == 0 {
			a.showLog, a.follow = true, true
		} else {
			j.dismissed = true
		}
	case "esc", "q":
		if finished {
			j.dismissed = true
		}
	}
	return nil
}

func (a *App) progressView() string {
	j := a.job
	const iw = 52
	finished := !j.running
	var l []string
	l = append(l, "")
	done := j.done
	if len(done) > 6 {
		done = done[len(done)-6:]
	}
	for _, s := range done {
		l = append(l, "  "+fg(cGreen).Render("✔ ")+fg(cMute).Render(s))
	}
	if finished {
		msg := j.okMsg
		if msg == "" {
			msg = "Finished"
		}
		l = append(l, "", "  "+fg(cGreen).Bold(true).Render("✔ "+msg))
	} else {
		cur := j.step
		if cur == "" { // a script without step lines: show its latest output
			cur = "Starting…"
			for i := len(j.lines) - 1; i >= 2; i-- {
				if t := strings.TrimSpace(j.lines[i]); t != "" {
					cur = trunc(t, iw-6)
					break
				}
			}
		}
		l = append(l, "  "+fg(cAccent).Render(a.spinner()+" ")+fg(cText).Bold(true).Render(cur))
	}
	labels := []string{"Show details"}
	if finished {
		labels = append(labels, "Close")
	}
	keys := buttonKeys(labels)
	var bs []string
	for i, lb := range labels {
		bs = append(bs, button(lb, "", keys[i], !finished || j.sel == i, false, false))
	}
	row := strings.Join(bs, "  ")
	l = append(l, "", strings.Repeat(" ", max(0, (iw-lipgloss.Width(row))/2))+row, "")
	return frame(j.title, l, iw+4, len(l)+2, cAccent, cAccent)
}
