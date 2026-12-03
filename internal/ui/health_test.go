package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"tsa/internal/nginx"
	"tsa/internal/sample"
)

func TestHealthCardDemo(t *testing.T) {
	a := NewApp(Opts{Demo: true})
	a.hist, a.histMax = a.src.Samples(time.Now().Add(-24*time.Hour)), a.src.FPMMax()
	a.services = map[string]string{"nginx": "active", "mariadb": "failed"}
	a.rows = a.rowsOrFail(t)
	lines := a.healthCard(42)
	txt := ansi.Strip(strings.Join(lines, "\n"))
	t.Log("\n" + txt)
	txt = strings.Join(strings.Fields(txt), " ") // events wrap differently depending on the time of day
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
			if s == "enter" && a.hv == nil {
				enterHealth(a)
				return
			}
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
		for _, w := range []string{"+", "+", "-", "-", "-", "-"} { // 24 h -> 6 h, then out to 30 d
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
	for _, want := range []string{"SITE", "CERT", "✖ old-site.example", "certificate about to expire", "webroot missing", "⚠ misc.peter-epp.dev", "certificate renewal is due", "✔ peter-epp.dev", "○ kennel.example.com"} {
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
	enterHealth(a)
	if len(a.hv.snaps) != 2 {
		t.Fatalf("demo snapshots in the 24 h window: %d", len(a.hv.snaps))
	}
	view := ansi.Strip(a.View())
	if !strings.Contains(view, "◆") || !strings.Contains(view, "s snapshot") {
		t.Error("no snapshot marker or hint")
	}
	a.hv.at = a.hv.to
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
	if !strings.Contains(strings.Join(a.healthText(), "\n"), "◆ Snapshot") {
		t.Error("plain text lacks the snapshots")
	}
}

func TestSetupItems(t *testing.T) {
	a := loadedApp(t)
	all := SetupState{Journal: true, Timer: "missing", Installed: true, Format: nginx.LogFormat{Found: true, Known: true}}
	items := a.setupItems(all, false)
	ids := func(l []setupItem) (s string) {
		for _, it := range l {
			s += it.id + " "
		}
		return
	}
	if got := ids(items); got != "journal timer logformat " {
		t.Fatalf("items: %q", got)
	}
	a.setupSkip["journal"] = true
	if got := ids(a.setupItems(all, false)); got != "timer logformat " {
		t.Fatalf("declined item still offered: %q", got)
	}
	if got := a.setupItems(all, true); len(got) != 3 || !got[0].declined {
		t.Fatalf("review should list the declined one, marked: %+v", got)
	}
	a.setupSkip = map[string]bool{}
	// not the installed copy: information only; custom format: information only; host-after-timings: information only
	cases := []struct {
		st   SetupState
		want string
	}{
		{SetupState{Timer: "missing"}, "timer-info "},
		{SetupState{Timer: "ok", Format: nginx.LogFormat{Found: true}}, "logformat-info "},
		{SetupState{Timer: "stale", Installed: true}, "timer "},
		{SetupState{Timer: "off", Format: nginx.LogFormat{Found: true, Known: true, Host: true, Times: true}}, ""},
		{SetupState{Timer: "ok", Format: nginx.LogFormat{Found: true, Known: true, Times: true}}, "logformat-info "},
	}
	for i, c := range cases {
		if got := ids(a.setupItems(c.st, false)); got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestSetupDialogDemo(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	a.Update(setupCheckMsg{})
	if a.sd == nil {
		t.Fatal("the demo server needs setup: the dialog should open")
	}
	checkFrame(t, a, "setup dialog")
	view := ansi.Strip(a.View())
	for _, want := range []string{"Set up tsa", "Keep the system log across reboots", "Record server health every minute", "Record more in the nginx access log", "[x]"} {
		if !strings.Contains(view, want) {
			t.Errorf("dialog lacks %q", want)
		}
	}
	// untick the journal (first item), apply: it is remembered as declined; the others run, then the diff appears
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")})
	if a.sd.on["journal"] {
		t.Fatal("space should untick")
	}
	enterHealth(a)
	if a.sd != nil || !a.setupSkip["journal"] || a.setupSkip["timer"] {
		t.Fatalf("apply: dialog=%v skip=%v", a.sd != nil, a.setupSkip)
	}
	for i := 0; i < 80 && a.pager == nil; i++ { // the demo runner takes a few seconds
		if a.job != nil && a.job.running {
			ev := <-a.job.ch
			a.Update(jobMsg{ev})
		} else if a.pager == nil {
			break
		}
	}
	if a.pager == nil || !strings.Contains(strings.Join(a.pager.lines, "\n"), `+`) || !strings.Contains(strings.Join(a.pager.lines, "\n"), "$request_time") {
		t.Fatalf("no log format diff after the job: %+v", a.pager)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	// menu key S lists everything, the declined one marked
	a.pager, a.modal = nil, nil
	a.focus = focusMenu
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
	if a.sd == nil || !a.sd.items[0].declined || a.sd.on["journal"] {
		t.Fatal("S should list the declined item, unticked")
	}
	checkFrame(t, a, "setup review")
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.sd != nil {
		t.Fatal("esc should close")
	}
}

func TestHealthCardNotSetUp(t *testing.T) {
	a := loadedApp(t)
	a.setup = SetupState{Timer: "missing", Installed: true}
	txt := ansi.Strip(strings.Join(a.healthCard(40), "\n"))
	if !strings.Contains(txt, "isn't set up") || !strings.Contains(txt, "Press S") {
		t.Errorf("card without recording: %q", txt)
	}
}

func TestSetupDialogButtonsFocus(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	a.Update(setupCheckMsg{})
	key := func(k tea.KeyType) { a.Update(tea.KeyMsg{Type: k}) }
	key(tea.KeyTab)
	if !a.sd.onBtn || a.sd.btn != 0 {
		t.Fatal("tab should move to the buttons")
	}
	key(tea.KeyRight)
	if a.sd.btn != 1 {
		t.Fatal("right should move to the next button")
	}
	key(tea.KeyUp)
	if a.sd.onBtn {
		t.Fatal("up should return to the list")
	}
	key(tea.KeyDown)
	key(tea.KeyDown)
	key(tea.KeyDown) // past the last item: onto the buttons
	if !a.sd.onBtn {
		t.Fatal("down from the last item should reach the buttons")
	}
	key(tea.KeyRight) // Later
	key(tea.KeyEnter)
	if a.sd != nil {
		t.Fatal("enter on Later should close the dialog")
	}
	if len(a.setupSkip) != 0 {
		t.Fatalf("Later must not decline anything: %v", a.setupSkip)
	}
}

func TestHealthViewSar(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 150, Height: 50})
	a.section, a.focus = secOverview, focusContent
	enterHealth(a)
	view := ansi.Strip(a.View())
	for _, want := range []string{"I/O wait", "CPU steal", "Swap I/O"} {
		if !strings.Contains(view, want) {
			t.Errorf("health view lacks %q", want)
		}
	}
	evs := ""
	for _, e := range a.hv.ev { // the list on screen shows only the newest few
		evs += e.Text + "\n"
	}
	for _, want := range []string{"disk I/O wait up to", "CPU steal up to", "heavy swapping"} {
		if !strings.Contains(evs, want) {
			t.Errorf("events lack %q:\n%s", want, evs)
		}
	}
	if strings.Contains(view, "sysstat isn't installed") {
		t.Error("the note shows although sysstat has data")
	}
	if txt := strings.Join(a.healthText(), "\n"); !strings.Contains(txt, "I/O wait") || !strings.Contains(txt, "disk I/O wait up to") {
		t.Error("plain text lacks the sysstat part")
	}
	// without sysstat: the note, and the graphs of our own samples stay
	a.src.SarOK = func() bool { return false }
	a.src.Sar = func(time.Time, time.Time) []sample.SarPoint { return nil }
	a.hv.sarOK, a.hv.sarAll = false, nil
	a.hv.load(a, false)
	view = ansi.Strip(a.View())
	if !strings.Contains(view, "sysstat isn't installed") || strings.Contains(view, "I/O wait  ") || !strings.Contains(view, "Workers") {
		t.Errorf("view without sysstat:\n%s", view)
	}
	checkFrame(t, a, "health view without sysstat")
	for _, sz := range [][2]int{{72, 20}, {100, 30}, {200, 55}} {
		a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkFrame(t, a, "health view with sar")
	}
}

func TestHealthCardGraphs(t *testing.T) {
	a := NewApp(Opts{Demo: true})
	now := time.Now()
	a.hist, a.histMax = a.src.Samples(now.Add(-24*time.Hour)), a.src.FPMMax()
	a.histSar = a.src.Sar(now.Add(-24*time.Hour), now)
	txt := ansi.Strip(strings.Join(a.healthCard(44), "\n"))
	for _, want := range []string{"5xx", "Workers", "Mem free", "I/O wait"} {
		if !strings.Contains(txt, want) {
			t.Errorf("card lacks the %s graph", want)
		}
	}
	if strings.Contains(txt, "Slow ") {
		t.Error("a Slow graph without any timings recorded")
	}
	a.histSar = nil
	if txt := ansi.Strip(strings.Join(a.healthCard(44), "\n")); strings.Contains(txt, "I/O wait") {
		t.Error("an I/O wait graph without sysstat data")
	}
	for i := range a.hist[len(a.hist)-30:] { // timings recorded in the last half hour
		a.hist[len(a.hist)-30+i].Slow = 3
	}
	txt = ansi.Strip(strings.Join(a.healthCard(44), "\n"))
	if !strings.Contains(txt, "Slow") || !strings.Contains(txt, "90 total") {
		t.Errorf("card lacks the Slow graph:\n%s", txt)
	}
	rows := 0
	for _, l := range strings.Split(txt, "\n") {
		if strings.ContainsAny(l, "⣀⣤⣶⣿⡀⣄⣠⣦⣴⣷⣾⣼⣸⣇⡇⢸⢀⡄⠀") && strings.Contains(l, "  ") && (strings.Contains(l, "total") || strings.Contains(l, "peak") || strings.Contains(l, "low")) {
			rows++
		}
	}
	if rows > 5 {
		t.Errorf("more than five graphs on the card: %d", rows)
	}
}

func TestHealthOpensOnNewestEvent(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.section, a.focus = secOverview, focusContent
	enterHealth(a)
	if len(a.hv.ev) == 0 {
		t.Fatal("demo has events")
	}
	if !a.hv.at.Equal(a.hv.ev[0].At) {
		t.Errorf("cursor at %v, newest event at %v", a.hv.at, a.hv.ev[0].At)
	}
}

// Scrolling back past the left edge pauses the window, end goes live again, Enter shows the logs at the cursor,
// and a narrow screen still shows the key hints.
func TestHealthViewScroll(t *testing.T) {
	a := loadedApp(t)
	a.Update(a.loadSamples()())
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	a.section, a.focus = secOverview, focusContent
	enterHealth(a)
	hv := a.hv
	hv.at = hv.since
	since := hv.since
	a.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if hv.live() || !hv.since.Before(since) {
		t.Fatalf("left at the edge did not scroll back: live=%v since %v -> %v", hv.live(), since, hv.since)
	}
	if !strings.Contains(ansi.Strip(a.View()), "end live") {
		t.Error("a scrolled-back window does not offer end")
	}
	axisLine := func() string { // the date row: the one under the cursor marker
		ls := strings.Split(ansi.Strip(a.View()), "\n")
		for i, ln := range ls {
			if strings.Contains(ln, "▲") {
				return ls[i+1]
			}
		}
		return ""
	}
	if l := axisLine(); !strings.Contains(l, "◀") || !strings.Contains(l, "▶") {
		t.Errorf("scrolled back with history either side: want both arrows: %q", l)
	}
	for i := 0; i < 5000 && hv.since.After(hv.oldest.Add(time.Minute)); i++ {
		a.Update(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	}
	if hv.since.Before(hv.oldest.Add(-time.Second)) {
		t.Errorf("scrolled past the first sample: %v < %v", hv.since, hv.oldest)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if !hv.live() {
		t.Error("end did not go live")
	}
	if l := axisLine(); strings.Contains(l, "▶") {
		t.Errorf("live window shows a forward arrow: %q", l)
	}
	cmd := a.healthKey("enter")
	if cmd == nil {
		t.Fatal("enter gave no log read")
	}
	a.Update(cmd())
	if a.pager == nil || !strings.Contains(strings.Join(a.pager.lines, "\n"), "all sites") {
		t.Fatal("enter did not show the logs for the cursor")
	}
	a.pager = nil
	a.Update(tea.WindowSizeMsg{Width: 74, Height: 30})
	if v := ansi.Strip(a.View()); !strings.Contains(v, "zoom") || !strings.Contains(v, "logs here") {
		t.Errorf("narrow screen lost the key hints:\n%s", v)
	}
	checkFrame(t, a, "narrow health view")
}

// A modified wheel or a horizontal one pans the health view; the plain wheel still zooms.
func TestHealthViewWheelPan(t *testing.T) {
	a := loadedApp(t)
	a.Update(a.loadSamples()())
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	a.section, a.focus = secOverview, focusContent
	enterHealth(a)
	hv := a.hv
	for _, m := range []tea.MouseMsg{
		{X: 60, Y: 15, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress, Alt: true},
		{X: 60, Y: 15, Button: tea.MouseButtonWheelLeft, Action: tea.MouseActionPress},
	} {
		hv.at = hv.since
		since := hv.since
		a.Update(m)
		if !hv.since.Before(since) || hv.win != 2 {
			t.Errorf("%+v did not pan back (win %d)", m, hv.win)
		}
	}
	// over the cursor marker row the plain wheel pans (Konsole passes no modifier with the wheel)
	y := -1
	for i, ln := range strings.Split(ansi.Strip(a.View()), "\n") {
		if strings.Contains(ln, "▲") {
			y = i
		}
	}
	hv.at = hv.since
	since := hv.since
	a.Update(tea.MouseMsg{X: 60, Y: y, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if y < 0 || !hv.since.Before(since) || hv.win != 2 {
		t.Errorf("the wheel on the time axis (row %d) did not pan", y)
	}
	a.Update(tea.MouseMsg{X: 60, Y: 6, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress}) // on a graph
	if hv.win != 1 {
		t.Error("the plain wheel on the graphs no longer zooms")
	}
}

// The text views lay their sections out as panes that fit the pager at any width.
func TestHealthTextPanes(t *testing.T) {
	a := loadedApp(t)
	a.Update(a.loadSamples()())
	for _, w := range []int{72, 120, 170, 200, 260} {
		a.Update(tea.WindowSizeMsg{Width: w, Height: 45})
		a.section, a.focus = secOverview, focusContent
		enterHealth(a)
		a.healthKey("t")
		text := a.pager.lines
		a.pager = nil
		a.Update(a.healthKey("enter")())
		for _, ln := range append(text, a.pager.lines...) {
			if lw := ansi.StringWidth(ln); lw > w-12 {
				t.Errorf("width %d: line %d wide: %q", w, lw, ansi.Strip(ln))
			}
		}
		if !strings.Contains(ansi.Strip(strings.Join(text, "\n")), "╭─ Summary ───") { // the rule runs on after the title
			t.Errorf("width %d: no Summary pane", w)
		}
		a.pager, a.hv = nil, nil
	}
}

// A graph's scale comes from the whole history, so a quiet window still shows a spike elsewhere's height as the top.
func TestHealthScaleWholeHistory(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	var all []sample.Row
	for i := 0; i < 3*24*60; i++ {
		r := sample.Row{T: now.Add(-time.Duration(i) * time.Minute).Unix(), Mem: 500}
		if i == 2*24*60 { // one 5xx burst two days ago
			r.E5xx = 50
		}
		all = append([]sample.Row{r}, all...)
	}
	hv := &healthView{win: 0, all: all, to: now, since: now.Add(-hWins[0].d)}
	s := hSeries{label: "5xx", pick: func(r sample.Row) (float64, bool) { return float64(r.E5xx), true }, agg: func(a, b float64) float64 { return a + b }}
	if got := hv.scaleTop(s, 100); got != 50 {
		t.Fatalf("scale %v, want 50 (from outside the window)", got)
	}
}

// enterHealth presses enter on the Overview and delivers the background read.
func enterHealth(a *App) {
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drain(a, cmd)
}

func TestHealthAndPHPLoadInTheBackground(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	a.section, a.focus = secOverview, focusContent
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.hv == nil || !a.hv.loading || !strings.Contains(ansi.Strip(a.View()), "Loading the health history") {
		t.Fatal("the view opens at once with a loading indicator")
	}
	checkFrame(t, a, "health loading")
	a.healthKey("+") // keys wait for the data
	drain(a, cmd)
	if a.hv.loading || a.hv.win != 2 || len(a.hv.rows) == 0 || len(a.hv.sar) == 0 {
		t.Fatalf("loaded: %v win=%d rows=%d sar=%d", a.hv.loading, a.hv.win, len(a.hv.rows), len(a.hv.sar))
	}
	a.hv = nil
	enter := a.openHealth()
	a.healthKey("esc")
	drain(a, enter) // a read that arrives after closing is ignored
	if a.hv != nil {
		t.Fatal("closed stays closed")
	}

	a.section, a.php = secPHP, nil
	load := a.ensurePHP()
	if load == nil || a.ensurePHP() != nil || !strings.Contains(ansi.Strip(a.View()), "Reading PHP settings") {
		t.Fatal("the PHP screen loads once, in the background")
	}
	checkFrame(t, a, "php loading")
	drain(a, load)
	if a.php == nil || !strings.Contains(ansi.Strip(a.View()), "memory_limit") {
		t.Fatal("PHP settings should show once read")
	}
}
