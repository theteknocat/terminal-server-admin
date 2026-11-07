package ui

import (
	"fmt"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

// visBans is the bans the list shows: all of them, or those matching the search. Every selection works on this list.
func (a *App) visBans() []firewall.Ban {
	if a.fw == nil {
		return nil
	}
	if a.fwQuery == "" {
		return a.fw.Bans
	}
	var out []firewall.Ban
	for _, b := range a.fw.Bans {
		if firewall.MatchBan(b, a.fwQuery) {
			out = append(out, b)
		}
	}
	return out
}

func (a *App) bansTitle(shown, all int) string {
	if a.fwQuery != "" {
		return fmt.Sprintf("Bans (%d of %d)", shown, all)
	}
	return fmt.Sprintf("Bans (%d)", all)
}

// startFwSearch (/ on the Bans list) opens the search line, with the current filter in it.
func (a *App) startFwSearch() tea.Cmd {
	a.fwIn = newInput(a.fwQuery, 30, 60)
	a.fwIn.Focus()
	a.fwSearching, a.fwFollow, a.fwTop = true, true, true
	return nil
}

// fwSearchKey handles typing in the search line: the list filters as you type, enter keeps the filter, esc clears it.
func (a *App) fwSearchKey(m tea.KeyMsg) tea.Cmd {
	switch m.String() {
	case "enter":
		a.fwSearching = false
		a.fwIn.Blur()
		return nil
	case "esc":
		a.clearFwSearch()
		return nil
	}
	var cmd tea.Cmd
	a.fwIn, cmd = a.fwIn.Update(m)
	if v := a.fwIn.Value(); v != a.fwQuery {
		a.fwQuery, a.fwCur, a.fwFollow, a.fwTop = v, 0, true, true
	}
	return cmd
}

func (a *App) clearFwSearch() {
	a.fwSearching, a.fwQuery, a.fwCur, a.fwFollow, a.fwTop = false, "", 0, true, true
	a.fwIn = textinput.Model{}
}

// fwSearchBar is the first line of the Bans box, always shown so the search can be found: like the Logs filter bar, a key
// in the accent colour, "search:" and the value.
func (a *App) fwSearchBar(in int) []string {
	key := fg(cAccent).Bold(true).Render("/") + " " + fg(cText).Render("search: ")
	switch {
	case a.fwSearching:
		return []string{"  " + key + "[" + pad(a.fwIn.View(), a.fwIn.Width+1) + "]", ""}
	case a.fwQuery != "":
		return []string{"  " + key + fg(cAmber).Render(a.fwQuery) + fg(cMute).Render("   ") + k("esc") + fg(cMute).Render(" clear"), ""}
	}
	return []string{"  " + key + fg(cMute).Render("none"), ""}
}
