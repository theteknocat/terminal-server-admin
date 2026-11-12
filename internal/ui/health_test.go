package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestHealthCardDemo(t *testing.T) {
	a := NewApp(Opts{Demo: true})
	a.hist, a.histMax = a.src.Samples(time.Now().Add(-24*time.Hour)), a.src.FPMMax()
	a.services = map[string]string{"nginx": "active", "mariadb": "failed"}
	a.rows = a.rowsOrFail(t)
	lines := a.healthCard(42)
	txt := ansi.Strip(strings.Join(lines, "\n"))
	t.Log("\n" + txt)
	for _, want := range []string{"Last 24 hours", "5xx", "Workers", "peak 6/6", "Mem free", "php-fpm at 6/6 workers for 12 min", "… and 1 more"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(txt, "disabled") || strings.Contains(txt, "All services running") || strings.Contains(txt, "mariadb") || strings.Contains(txt, "expires") {
		t.Error("old lines still shown")
	}
	for _, ln := range lines {
		if w := ansi.StringWidth(ln); w > 42 {
			t.Errorf("line wider than the card (%d): %q", w, ansi.Strip(ln))
		}
	}
}

func TestHealthView(t *testing.T) {
	a := loadedApp(t)
	a.Update(a.loadSamples()())
	key := func(s string) {
		t.Helper()
		switch s {
		case "enter", "left", "right", "esc":
			a.Update(tea.KeyMsg{Type: map[string]tea.KeyType{"enter": tea.KeyEnter, "left": tea.KeyLeft, "right": tea.KeyRight, "esc": tea.KeyEsc}[s]})
		default:
			a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
		}
	}
	for _, sz := range [][2]int{{72, 20}, {100, 30}, {140, 40}, {200, 55}} {
		a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		a.section, a.focus = secOverview, focusContent
		key("enter")
		if a.hv == nil {
			t.Fatal("enter on the Overview did not open the health view")
		}
		for _, w := range []string{"+", "+", "-", "-", "-", "-"} { // 24 h -> 1 h, then out to 30 d
			checkFrame(t, a, "health view "+hWins[a.hv.win].label)
			key(w)
		}
		key("e")
		key("E")
		key("left")
		key("right")
		checkFrame(t, a, "health view moved")
		key("t")
		if a.pager == nil || !strings.Contains(strings.Join(a.pager.lines, "\n"), "Events") {
			t.Fatal("t did not open the plain text")
		}
		checkFrame(t, a, "health text")
		key("esc")
		key("esc")
		if a.hv != nil || a.pager != nil {
			t.Fatal("esc did not close the views")
		}
	}
	a.Update(tea.WindowSizeMsg{Width: 150, Height: 45})
	key("enter")
	t.Log("\n" + ansi.Strip(a.View()))
}

func TestOverviewScrolls(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	a.section, a.focus = secOverview, focusContent
	seen := func(want string) bool { return strings.Contains(ansi.Strip(a.View()), want) }
	if seen("stats.peter-epp.dev") {
		t.Fatal("the last certificate should be below the fold at 24 rows")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyDown})
	if a.ovScroll != 1 {
		t.Fatal("down did not scroll a line")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("G")})
	if !seen("stats.peter-epp.dev") {
		t.Fatal("scrolling down never reached the last certificate")
	}
	checkFrame(t, a, "scrolled overview")
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if seen("stats.peter-epp.dev") || a.ovScroll != 0 {
		t.Fatal("g did not return to the top")
	}
}

func TestSiteStatusList(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	txt := ansi.Strip(strings.Join(a.sitesCard(50), "\n"))
	t.Log("\n" + txt)
	for _, want := range []string{"SITE", "CERT", "✖ old-site.example", "certificate about to expire", "webroot missing", "⚠ misc.peter-epp.dev", "certificate renewal is due", "✔ peter-epp.dev", "○ lechiencollars.ca"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(txt, "Certificates") {
		t.Error("old certificate list header still there")
	}
	for _, ln := range a.sitesCard(50) {
		if w := ansi.StringWidth(ln); w > 50 {
			t.Errorf("line wider than the card (%d): %q", w, ansi.Strip(ln))
		}
	}
}

func TestHealthSnapshots(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.section, a.focus = secOverview, focusContent
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(a.hv.snaps) != 2 {
		t.Fatalf("demo snapshots in the 24 h window: %d", len(a.hv.snaps))
	}
	view := ansi.Strip(a.View())
	if !strings.Contains(view, "◆") || !strings.Contains(view, "s snapshot") {
		t.Error("no snapshot marker or hint")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")}) // the cursor is at "now": nothing near
	if a.pager != nil {
		t.Fatal("s opened a snapshot far from any")
	}
	a.hv.at = a.hv.snaps[0].T
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if a.pager == nil || !strings.Contains(strings.Join(a.pager.lines, "\n"), "Processes by memory") {
		t.Fatal("s did not open the snapshot at the cursor")
	}
	checkFrame(t, a, "snapshot pager over the health view")
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.pager != nil || a.hv == nil {
		t.Fatal("esc should close only the pager")
	}
	if !strings.Contains(strings.Join(a.healthText(), "\n"), "---- snapshot") {
		t.Error("plain text lacks the snapshots")
	}
}
