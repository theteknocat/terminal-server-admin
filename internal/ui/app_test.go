package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func loadedApp(t *testing.T) *App {
	lipgloss.SetColorProfile(termenv.TrueColor)
	a := NewApp(Opts{Demo: true})
	a.Update(vhostsMsg{rows: a.rowsOrFail(t)})
	a.Update(a.loadCerts()())
	a.Update(a.loadServices()())
	return a
}

func (a *App) rowsOrFail(t *testing.T) []row {
	r, err := a.src.Vhosts()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func checkFrame(t *testing.T, a *App, what string) {
	t.Helper()
	lines := strings.Split(a.View(), "\n")
	if len(lines) != a.h {
		t.Errorf("%s %dx%d: %d lines", what, a.w, a.h, len(lines))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w != a.w {
			t.Errorf("%s %dx%d line %d width %d", what, a.w, a.h, i, w)
			break
		}
	}
}

func TestLayoutFillsScreen(t *testing.T) {
	a := loadedApp(t)
	for _, sz := range [][2]int{{72, 20}, {100, 30}, {140, 40}, {200, 55}} {
		a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		for s := range sections {
			a.section = s
			checkFrame(t, a, sections[s].name)
		}
		a.section, a.focus = secCerts, focusContent
		a.askRenew()
		checkFrame(t, a, "modal")
		a.modal = nil
		a.job = &job{title: "x", lines: []string{"$ x", "line"}}
		a.showLog = true
		checkFrame(t, a, "log")
		a.showLog = false
	}
}

// drive runs the demo job to completion by feeding pump messages back in.
func drive(a *App, cmd tea.Cmd) {
	for cmd != nil {
		m, ok := cmd().(jobMsg)
		if !ok {
			return
		}
		_, cmd = a.Update(m)
	}
}

func TestRenewFlow(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	a.section, a.focus = secCerts, focusContent
	for i, c := range a.certs { // failing demo cert first
		if c.Name == "misc.peter-epp.dev" {
			a.certCur = i
		}
	}
	drive(a, a.startRenew("misc.peter-epp.dev", false))
	if a.status["misc.peter-epp.dev"].kind != statFail || a.modal == nil {
		t.Fatalf("expected failure + error modal, got %+v modal=%v", a.status["misc.peter-epp.dev"], a.modal)
	}
	checkFrame(t, a, "error modal")
	a.modal = nil
	drive(a, a.startRenew("peter-epp.dev", false))
	if a.status["peter-epp.dev"].kind != statOK {
		t.Fatalf("expected success, got %+v", a.status["peter-epp.dev"])
	}
}

func siteIdx(a *App, domain string) int {
	for i, r := range a.rows {
		if r.Domain == domain {
			return i
		}
	}
	return -1
}

func TestToggleFlow(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	a.section, a.focus = secSites, focusContent

	// disabling a healthy site succeeds and flips the row
	a.siteCur = siteIdx(a, "peter-epp.dev")
	a.askToggle()
	checkFrame(t, a, "toggle modal")
	m := a.modal
	a.modal = nil
	drive(a, m.pick(0))
	if a.status["site:peter-epp.dev"].kind != statOK || a.rows[a.siteCur].Enabled {
		t.Fatalf("disable failed: %+v enabled=%v", a.status["site:peter-epp.dev"], a.rows[a.siteCur].Enabled)
	}

	// enabling the cert-less site fails validation and leaves it disabled
	a.siteCur = siteIdx(a, "lechiencollars.ca")
	a.askToggle()
	m = a.modal
	a.modal = nil
	drive(a, m.pick(0))
	if a.status["site:lechiencollars.ca"].kind != statFail || a.rows[a.siteCur].Enabled || a.modal == nil {
		t.Fatalf("expected failed enable + error modal; %+v", a.status["site:lechiencollars.ca"])
	}
	checkFrame(t, a, "failed toggle")
}

func TestViewAndReview(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.viewConfig()
	if a.pager == nil || len(a.pager.lines) < 5 {
		t.Fatal("config view missing")
	}
	checkFrame(t, a, "config pager")
	a.onKey("esc")

	// simulate the editor having changed the temp copy
	r := a.rows[a.siteCur]
	orig, _ := a.src.ReadConfig(r.File)
	tmp := t.TempDir() + "/x.conf"
	os.WriteFile(tmp, []byte(strings.Replace(orig, "return 301", "return 302", 1)), 0o600)
	a.onEdited(editDone{row: r, orig: orig, tmp: tmp})
	if a.pager == nil || !a.pager.diff || !strings.Contains(strings.Join(a.pager.lines, "\n"), "+    ") {
		t.Fatalf("expected a diff pager: %+v", a.pager)
	}
	checkFrame(t, a, "review pager")
	a.onKey("esc") // discard cleans up the temp file
	if _, err := os.Stat(tmp); err == nil {
		t.Error("temp file should be removed on discard")
	}
}
