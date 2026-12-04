package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/firewall"
	"tsa/internal/logs"
	"tsa/internal/sys"
)

func TestFirewallFixtureSource(t *testing.T) {
	s := newSource(Opts{Root: "../../testdata"}).Firewall()
	if s.Err != "" || s.JailErr != "" || len(s.Jails) != 1 || len(s.Findings) != 4 {
		t.Fatalf("%+v", s)
	}
}

func fwApp(t *testing.T) *App {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secFirewall, focusContent
	cmd := a.ensureFirewall()
	if cmd == nil || a.fw != nil || !strings.Contains(ansi.Strip(a.render()), "Reading firewall state") {
		t.Fatal("entering Firewall should show the loading line at once and start a load")
	}
	drain(a, cmd)
	if a.fw == nil || a.fwLoading {
		t.Fatal("firewall data did not arrive")
	}
	a.render()
	a.cfocus = stopBans // most tests are about the Bans list; the first-stop rule has its own test
	return a
}

func TestBanDialog(t *testing.T) {
	a := fwApp(t)
	press(a, "b")
	if a.bd == nil {
		t.Fatal("b should open the block dialog")
	}
	toButtons := func() { a.bd.at = a.bd.stops() - 1; a.bd.focus() }
	for _, bad := range []string{"10.0.0.1", "127.0.0.1", "nonsense", "0.0.0.0/4"} {
		a.bd.target.SetValue(bad)
		toButtons()
		press(a, "enter")
		if a.bd == nil || a.job != nil || a.bd.msg == "" {
			t.Fatalf("%q should be refused in the dialog (msg %q)", bad, a.bd.msg)
		}
	}
	a.bd.target.SetValue("8.8.0.0/16") // wide: needs a second Block
	press(a, "enter")
	if a.bd == nil || a.job != nil || !strings.Contains(a.bd.msg, "wide") {
		t.Fatalf("a /16 should ask for confirmation first (msg %q)", a.bd.msg)
	}
	a.bd.note.SetValue("test bot")
	press(a, "enter")
	if a.bd != nil || a.job == nil || !strings.Contains(a.job.lines[0], "8.8.0.0/16") {
		t.Fatalf("second Block should start the job: bd=%v job=%v", a.bd, a.job)
	}
}

func TestBanFromLogNeedsClient(t *testing.T) {
	a := fwApp(t)
	if cmd := a.banFromLog(logs.Entry{Client: ""}); cmd != nil || a.bd != nil {
		t.Error("an entry without a client must not open the dialog")
	}
	a.banFromLog(logs.Entry{Client: "198.51.100.5", Method: "GET", Path: "/wp-login.php"})
	if a.bd == nil || a.bd.target.Value() != "198.51.100.5" || a.bd.note.Value() != "" || a.bd.from != "logs" {
		t.Errorf("prefill: %+v", a.bd)
	}
}

func TestLogLinks(t *testing.T) {
	got := logLinks(`Mozilla/5.0 (compatible; ScanBot/1.0; +https://example.com/scanner-info)`, "https://ref.example/x?a=1", "/p?u=https://example.com/scanner-info")
	if len(got) != 2 || got[0] != "https://example.com/scanner-info" || got[1] != "https://ref.example/x?a=1" {
		t.Errorf("%v", got)
	}
}

func TestBanDialogMouse(t *testing.T) {
	a := fwApp(t)
	drain(a, a.openBan("198.51.100.77", "", "logs"))
	a.render()
	at := func(s string) (x, y int) {
		for y, ln := range a.dlg.lines {
			if i := strings.Index(ln, s); i >= 0 {
				return len([]rune(ln[:i])), y
			}
		}
		t.Fatalf("%q not in dialog", s)
		return
	}
	x, y := at("Registered block")
	a.bdMouse(0, x, y, true)
	if got := a.bd.target.Value(); got != "198.51.96.0/20" {
		t.Fatalf("click on a range should copy it, got %q", got)
	}
	a.render()
	x, y = at("Note")
	a.bdMouse(0, x, y, true)
	if a.bd.at != banNote {
		t.Error("click on the Note row should focus it")
	}
	a.bd.target.SetValue("10.1.1.1")
	a.render()
	x, y = at("Block      Cancel")
	a.bdMouse(0, x+1, y, true) // the Block button: refused for a private address, dialog stays
	if a.bd == nil || a.bd.msg == "" {
		t.Error("Block button should act (and refuse a private address)")
	}
	a.render()
	x, y = at("Cancel")
	a.bdMouse(0, x, y, true)
	if a.bd != nil {
		t.Error("Cancel button should close the dialog")
	}
}

func TestFirewallClickSelectsBan(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 80}) // tall enough for the Bans box
	a.render()
	var row int
	for y, id := range a.zones {
		if id == 1 {
			row = y
		}
	}
	a.mainMouse(tea.Mouse{X: sidebarW + 10, Y: row + 4, Button: tea.MouseLeft}, 0, nil)
	if a.fwCur != 1 {
		t.Errorf("click on the second ban should select it, fwCur=%d", a.fwCur)
	}
}

func TestBanDialogLinks(t *testing.T) {
	a := fwApp(t)
	long := "https://scanner.example.com/about/our-internet-scanning-project/how-to-opt-out-of-scans/index.html"
	drain(a, a.openBan("198.51.100.77", "", "logs"))
	a.bd.links = []string{long}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	v := a.render()
	if !strings.Contains(ansi.Strip(v), long) {
		t.Error("a link that fits the screen must be shown whole")
	}
	a.Update(tea.WindowSizeMsg{Width: 90, Height: 40})
	v = a.render()
	if !strings.Contains(v, "\x1b]8;;"+long+"\x1b\\") {
		t.Error("a shortened link must still be a hyperlink to the full URL")
	}
	a.bd.looking = true
	if !strings.Contains(ansi.Strip(a.render()), "Looking up the owner") {
		t.Error("looking up line missing")
	}
}

func TestBanDialogSmallTerminal(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 72, Height: 20})
	long := "https://scanner.example.com/about/our-internet-scanning-project/how-to-opt-out-of-scans/index.html"
	drain(a, a.openBan("198.51.100.77", "GET /", "logs"))
	a.bd.links = []string{long}
	v := ansi.Strip(a.render())
	for _, want := range []string{"Block", "Cancel", "Link in log line", "198.51.100.77"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing from the 72x20 dialog:\n%s", want, v)
		}
	}
	if raw := a.render(); strings.Count(raw, "\x1b]8;;"+long+"\x1b\\") < 2 {
		t.Error("a wrapped link: every line must carry the full URL")
	}
}

func TestBanFromLogDetail(t *testing.T) {
	a := fwApp(t)
	e := lrow{Entry: logs.Entry{Src: "access", Client: "198.51.100.5", Method: "GET", Path: "/x"}}
	a.openLogDetail(e)
	if a.pager == nil || a.pager.extra["B"] == nil {
		t.Fatal("the detail view should offer B")
	}
	press(a, "B")
	if a.pager != nil || a.bd == nil || a.bd.target.Value() != "198.51.100.5" {
		t.Errorf("B in the detail view should open the block dialog: pager=%v bd=%v", a.pager, a.bd)
	}
}

func TestBlockAndUnblockUpdateTheScreen(t *testing.T) {
	a := fwApp(t)
	n := len(a.fw.Bans)
	p, _ := firewall.ParseTarget("198.51.100.0/24")
	lift := len(firewall.BlockOverlap(p, a.fw).Replace) // the fixture's fail2ban ban inside the range is replaced by the permanent block
	if lift == 0 {
		t.Fatal("the fixture should have a fail2ban ban inside 198.51.100.0/24")
	}
	a.openBan("198.51.100.0/24", "bot", "logs")
	a.bd.at = a.bd.stops() - 1
	press(a, "enter")
	if a.job == nil {
		t.Fatal("block should start a job")
	}
	a.onJob(sys.Event{Done: true})
	if len(a.fw.Bans) != n+1-lift {
		t.Fatalf("after a successful block the Bans list must update (the block added, its fail2ban bans lifted): %d -> %d", n, len(a.fw.Bans))
	}
	a.fwCur = len(a.fw.Bans) - 1
	a.askUnban()
	a.modalKey("enter")
	if a.job == nil {
		t.Fatal("unblock should start a job")
	}
	a.onJob(sys.Event{Done: true})
	if len(a.fw.Bans) != n-lift {
		t.Fatalf("after unblock the list must shrink by the block: %d", len(a.fw.Bans))
	}
}

func TestPills(t *testing.T) {
	a := loadedApp(t)
	names := []string{"curl", "gd", "mbstring", "openssl", "Zend OPcache"}
	for _, nerd := range []bool{false, true} {
		a.nerd = nerd
		l := a.pills(names, 24)
		if len(l) < 2 {
			t.Errorf("nerd=%v: should wrap, got %d line(s)", nerd, len(l))
		}
		for _, ln := range l {
			if w := lipgloss.Width(ln); w > 24 {
				t.Errorf("nerd=%v: line %q is %d wide, limit 24", nerd, ansi.Strip(ln), w)
			}
		}
		if got := strings.Contains(strings.Join(l, ""), ""); got != nerd {
			t.Errorf("nerd=%v: rounded ends present=%v", nerd, got)
		}
	}
}

func TestDimmedBackgroundHasNoPillEnds(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 150, Height: 40})
	a.nerd = true
	a.section = secPHP
	if !strings.Contains(a.render(), "") {
		t.Fatal("setup: the PHP screen should show rounded pill ends")
	}
	a.modal = &modal{title: "x", buttons: []string{"OK"}, pick: func(int) tea.Cmd { return nil }}
	if strings.Contains(a.render(), "") || strings.Contains(a.render(), "") {
		t.Error("pill ends must not survive in the dimmed background")
	}
}

func TestJailNamesDoNotRunIntoColumns(t *testing.T) {
	a := fwApp(t)
	a.fw.Jails = []firewall.Jail{{Name: "nginx-bad-request", TotalFailed: 3}, {Name: "sshd"}}
	v := ansi.Strip(a.render())
	for _, ln := range strings.Split(v, "\n") {
		if strings.Contains(ln, "nginx-bad-request") && !strings.Contains(ln, "nginx-bad-request  ") {
			t.Errorf("the jail name must be followed by a gap: %q", ln)
		}
	}
	if !strings.Contains(v, "BANNED now / total") {
		t.Error("jail table header missing")
	}
}

func TestFirewallBoxesShareLeftSpacing(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 80}) // narrow: boxes stack
	col := map[string]int{}
	for _, ln := range strings.Split(ansi.Strip(a.render()), "\n") {
		for _, h := range []string{"PORT   ", "JAIL", "ADDRESS", "203.0.113.9", "198.51.100.23"} { // headers and rows, selected or not
			if i := strings.Index(ln, h); i >= 0 {
				col[h] = len([]rune(ln[:i]))
			}
		}
	}
	for h, c := range col {
		if c != col["PORT   "] {
			t.Errorf("%q starts at column %d, the Ports box at %d", h, c, col["PORT   "])
		}
	}
	if len(col) != 5 {
		t.Errorf("expected to find all headers and rows, found %v", col)
	}
}

func TestLastBanShowsItsBoxBottom(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 24}) // too short for everything
	for i := 0; i < 6; i++ {
		a.fw.Bans = append(a.fw.Bans, firewall.Ban{IP: fmt.Sprintf("198.51.%d.1", i+10), Rule: "tsa"}) // different /24s: no cluster hint under the table
	}
	for i := 0; i < len(a.fw.Bans)+2; i++ {
		press(a, "down")
	}
	lines := strings.Split(ansi.Strip(a.render()), "\n")
	last := "198.51.15.1"
	at := -1
	for i, ln := range lines {
		if strings.Contains(ln, last) {
			at = i
		}
	}
	if at < 0 || at+1 >= len(lines) || !strings.Contains(lines[at+1], "│ ╰─") { // the box's own border, not the pane's
		t.Fatalf("the last ban's box bottom border must be visible right below it (row %d)", at)
	}
	press(a, "up")
	for i := 0; i < len(a.fw.Bans); i++ {
		press(a, "up")
	}
	if !strings.Contains(ansi.Strip(a.render()), "ADDRESS") {
		t.Error("with the first ban selected the box's header row must be visible")
	}
}

func TestArrowsScrollThePageAtTheEndsOfTheList(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 24})
	for i := 0; i < 6; i++ {
		a.fw.Bans = append(a.fw.Bans, firewall.Ban{IP: fmt.Sprintf("192.0.2.%d", i+10), Rule: "tsa"})
	}
	if strings.Contains(ansi.Strip(a.render()), "Bans (") {
		t.Fatal("setup: the Bans box should start below the fold")
	}
	for i := 0; i < 40; i++ { // down through the list and on to the bottom of the page (the app redraws after every key)
		press(a, "down")
		a.render()
	}
	if !strings.Contains(ansi.Strip(a.render()), "│ ╰─") || a.fwCur != len(a.fw.Bans)-1 {
		t.Error("down at the last ban should scroll the page until the box's bottom border shows")
	}
	for i := 0; i < 60; i++ { // and all the way back up
		press(a, "up")
		a.render()
	}
	if v := ansi.Strip(a.render()); !strings.Contains(v, "Ports · zone") || a.fwCur != 0 {
		t.Errorf("up at the first ban should scroll the page back to the top (cur %d, scroll %d)", a.fwCur, a.fwScroll)
	}
}

func TestOverviewSiteTypeIconsFollowNerdSetting(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.nerd = true
	if v := a.render(); !strings.Contains(v, nerdTypeIcons["php"]+" ") || strings.Contains(strings.Join(a.sitesCard(60), "\n"), "λ") {
		t.Error("the Overview's site counts should use the Nerd Font type icons when enabled")
	}
	a.nerd = false
	if !strings.Contains(strings.Join(a.sitesCard(60), "\n"), "λ") {
		t.Error("without Nerd Fonts the plain icons stay")
	}
}

func TestBansColumnsFitTheirLongestValue(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 70})
	a.fw.Bans = append(a.fw.Bans, firewall.Ban{IP: "118.194.228.239", Jail: "nginx-bad-request"},
		firewall.Ban{IP: "216.25.88.0/21", Rule: "tsa", Note: firewall.Note{Added: "2026-11-05", From: "logs", Note: "scanner"}})
	for _, ln := range strings.Split(ansi.Strip(a.render()), "\n") {
		if i := strings.Index(ln, "fail2ban nginx-bad-request"); i >= 0 && !strings.Contains(ln[i:], "fail2ban nginx-bad-request  ") {
			t.Errorf("the source column must leave a gap after its longest value: %q", ln)
		}
	}
	hdr, row := "", ""
	for _, ln := range strings.Split(ansi.Strip(a.render()), "\n") {
		if strings.Contains(ln, "ADDRESS") {
			hdr = ln
		}
		if strings.Contains(ln, "2026-11-05") {
			row = ln
		}
	}
	if i, j := strings.Index(hdr, "STARTED"), strings.Index(row, "2026-11-05"); i < 0 || i != j {
		t.Errorf("STARTED header (col %d) and the dates (col %d) must line up", i, j)
	}
}

func TestBanDetail(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	a.fw.Bans[0].Since = time.Now().Add(-time.Hour)
	a.fw.Bans[0].Until = time.Now().Add(23 * time.Hour)
	cmd := a.openBanDetail()
	if a.pager == nil || !strings.HasPrefix(a.pager.title, "Ban · ") {
		t.Fatal("enter on a ban should open its detail")
	}
	if v := ansi.Strip(a.render()); !strings.Contains(v, "looking up") || !strings.Contains(v, "reading fail2ban") {
		t.Errorf("the pieces still on their way should say so:\n%s", v)
	}
	drain(a, cmd)
	v := ansi.Strip(a.render())
	for _, want := range []string{"Example Hosting", "What triggered the latest ban", "wp-json", "Bans of this address", "in 22h", "Expires"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing from the ban detail:\n%s", want, v)
		}
	}
	press(a, "B")
	if a.pager != nil || a.bd == nil || a.bd.target.Value() != a.fw.Bans[0].IP {
		t.Error("B in the detail should open the block dialog for that address")
	}
	a.bd = nil
	a.openBanDetail()
	press(a, "u")
	if a.pager != nil || a.modal == nil || !strings.Contains(a.modal.title, "Unblock") {
		t.Error("u in the detail should ask to unblock")
	}
}

func TestUntilWording(t *testing.T) {
	n := time.Now()
	for d, want := range map[time.Duration]string{-time.Minute: "due", 20 * time.Minute: "in 19m", 5*time.Hour + 30*time.Minute: "in 5h 2", 50 * time.Hour: "in 2d 1"} {
		if got := until(n.Add(d)); !strings.HasPrefix(got, want) && got != want {
			t.Errorf("%v -> %q, want prefix %q", d, got, want)
		}
	}
}

func TestWatchingListIsNotCutOff(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 50})
	a.fw.Jails = []firewall.Jail{{Name: "tsa-probes", HasCfg: true, MaxRetry: 2, FindTime: 600, BanTime: 86400, Paths: []string{
		"/var/log/nginx/access.log", "/var/log/nginx/marina.example.com.access.log", "/var/log/nginx/peter-epp.dev.access.log",
		"/var/log/nginx/ai-for-dummies.info.access.log", "/var/log/nginx/misc.peter-epp.dev.access.log", "/var/log/nginx/stats.peter-epp.dev.access.log"}}}
	if strings.Contains(ansi.Strip(a.render()), "marina.example.com") {
		t.Fatal("the watching box starts collapsed")
	}
	a.toggleFold(-1)
	v := ansi.Strip(a.render())
	for _, want := range []string{"main log", "marina.example.com", "peter-epp.dev", "ai-for-dummies.info", "misc.peter-epp.dev", "stats.peter-epp.dev"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q is cut off the watching list:\n%s", want, v)
		}
	}
}

func TestCollapsibleBoxes(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 60})
	a.focus = focusMenu
	press(a, "enter") // entering the content pane lands on its first focus stop: in display order that is the collapsible box
	v := ansi.Strip(a.render())
	if a.cfocus != -1 || !strings.Contains(v, "─▌ ▸ fail2ban · what each jail watches") {
		t.Fatalf("first stop should be the collapsed box (focus %d):\n%s", a.cfocus, v)
	}
	col := func(s string) int { // screen column of the ▸/▾ mark
		for _, ln := range strings.Split(s, "\n") {
			if i := strings.Index(ln, "fail2ban · what each"); i >= 0 {
				return len([]rune(ln[:i]))
			}
		}
		return -1
	}
	closedCol := col(v)
	for _, ln := range strings.Split(a.render(), "\n") {
		if strings.Contains(ln, "what each jail watches") && (!strings.Contains(ln, "48;2;") || !strings.Contains(ln, "▌")) {
			t.Error("a collapsed box's title should look like a selected row: background and a bar at its left end")
		}
	}
	accent := func() bool { // is the title text (not the always-bright bar) drawn in the accent colour?
		for _, ln := range strings.Split(a.render(), "\n") {
			if at := strings.Index(ln, "fail2ban · what each"); at >= 0 {
				seg := ln[max(0, at-60):at]
				return strings.Contains(seg[strings.LastIndex(seg, "\x1b["):], "122;162;247")
			}
		}
		return false
	}
	if !accent() {
		t.Error("the focused box should be drawn in the accent colour")
	}
	press(a, " ")
	for _, ln := range strings.Split(a.render(), "\n") {
		if strings.Contains(ln, "what each jail watches") && (!strings.Contains(ln, "48;2;") || !strings.Contains(ln, "▌")) {
			t.Error("an open box's title is styled like a selected row too")
		}
	}
	v = ansi.Strip(a.render())
	if !strings.Contains(v, "╭▌ ▾ fail2ban · what each jail watches") {
		t.Errorf("space should open it:\n%s", v)
	}
	if col(v) != closedCol {
		t.Errorf("the title must stay in the same column when collapsed (%d) and open (%d)", closedCol, col(v))
	}
	press(a, "up") // on a box, the arrows scroll the page, they don't move the ban selection
	if a.fwCur != 0 {
		t.Error("arrows on a collapsible box must not move the Bans selection")
	}
	press(a, "tab")
	if a.cfocus != stopAllow {
		t.Fatalf("tab should move to the Allow list, got %d", a.cfocus)
	}
	press(a, "tab")
	if a.cfocus != stopBans {
		t.Fatalf("tab should move on to the Bans list, got %d", a.cfocus)
	}
	press(a, "down")
	if a.fwCur != 1 {
		t.Error("the arrows select bans while the list has the keyboard")
	}
	if accent() {
		t.Error("a box without the keyboard is drawn in the plain colours")
	}
	plain := func(want string) {
		t.Helper()
		for _, ln := range strings.Split(a.render(), "\n") {
			if strings.Contains(ln, "what each jail watches") {
				if strings.Contains(ln, "48;2;") || strings.Contains(ln, "▌") {
					t.Errorf("an unfocused box has no row styling on its title")
				}
				if !strings.Contains(ansi.Strip(ln), want) {
					t.Errorf("unfocused header should read %q: %q", want, ansi.Strip(ln))
				}
				if col(ansi.Strip(a.render())) != closedCol {
					t.Errorf("title column moved (%d, was %d)", col(ansi.Strip(a.render())), closedCol)
				}
			}
		}
	}
	plain("╭─ ▾ fail2ban · what each jail watches")
	a.toggleFold(-1) // close it while unfocused
	plain("── ▸ fail2ban · what each jail watches")
	a.toggleFold(-1)
	press(a, "shift+tab", "shift+tab")
	if a.cfocus != -1 {
		t.Error("shift+tab goes back to the box")
	}
	press(a, " ")
	if !strings.Contains(ansi.Strip(a.render()), "─▌ ▸ fail2ban") {
		t.Error("space should close it again")
	}
	// a click on the header toggles it and puts the keyboard there
	a.cfocus = stopBans
	a.render()
	row := -1
	for y, id := range a.zones {
		if id == -1 {
			row = y
		}
	}
	if row < 0 {
		t.Fatal("the header line should be a click target")
	}
	a.mainMouse(tea.Mouse{X: sidebarW + 6, Y: row + 4, Button: tea.MouseLeft}, 0, nil)
	if !strings.Contains(ansi.Strip(a.render()), "▾ fail2ban") || a.cfocus != -1 {
		t.Error("clicking the header should open the box and focus it")
	}
}

func TestTabDoesNothingWithOneStop(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 60})
	a.section, a.focus = secPHP, focusContent
	a.render()
	before := a.cfocus
	press(a, "tab")
	if a.focus != focusContent || a.cfocus != before {
		t.Error("with a single focus stop, tab must do nothing (and no longer switches to the menu)")
	}
	a.section = secSites
	a.render()
	press(a, "tab")
	if a.focus != focusContent {
		t.Error("tab on a screen without stops does nothing")
	}
}

func TestPHPExtensionsCollapse(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 60})
	a.section, a.focus = secPHP, focusContent
	if v := ansi.Strip(a.render()); !strings.Contains(v, "▾ Extensions") || !strings.Contains(v, "mbstring") {
		t.Fatal("the extensions box starts open")
	}
	press(a, " ")
	if v := ansi.Strip(a.render()); !strings.Contains(v, "▸ Extensions") || strings.Contains(v, "mbstring") {
		t.Errorf("space should collapse the extensions:\n%s", v)
	}
}

func TestBansGroupedByNetwork(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 80})
	a.fw.Bans = nil
	for _, ip := range []string{"45.148.10.5", "195.178.110.4", "195.178.110.9", "195.178.110.31", "45.148.10.18", "8.8.4.4", "45.148.10.77", "45.148.10.200"} {
		a.fw.Bans = append(a.fw.Bans, firewall.Ban{IP: ip, Jail: "tsa-probes"})
	}
	firewall.SortBans(a.fw.Bans) // as Gather does
	v := ansi.Strip(a.render())
	lines := strings.Split(v, "\n")
	find := func(ip string) string {
		for _, ln := range lines {
			if strings.Contains(ln, ip+" ") {
				return ln
			}
		}
		t.Fatalf("%s not shown:\n%s", ip, v)
		return ""
	}
	// two groups follow each other (45.148.10.x ×4 then 195.178.110.x ×3): the closing and the opening bracket separate them
	for ip, want := range map[string]string{"45.148.10.5": "╭", "45.148.10.18": "│", "45.148.10.200": "╰", "195.178.110.4": "╭", "195.178.110.31": "╰"} {
		ln := find(ip)
		i := strings.Index(ln, ip)
		if !strings.Contains(ln[i-3:i], want) {
			t.Errorf("%s should carry %q in the marker columns: %q", ip, want, ln)
		}
	}
	if ln := find("8.8.4.4"); strings.ContainsAny(ln, "╭│╰") && strings.Contains(ln[strings.Index(ln, "8.8.4.4")-3:], "╭") {
		t.Errorf("a lone ban gets no bracket: %q", ln)
	}
	// nothing shifts: the address starts in the same column as the header and as the other boxes' text
	col := func(s, sub string) int { return len([]rune(s[:strings.Index(s, sub)])) }
	if col(find("8.8.4.4"), "8.8.4.4") != col(find("195.178.110.4"), "195.178.110.4") {
		t.Error("grouped and ungrouped rows must start in the same column")
	}
	if !strings.Contains(v, "bracketed together share a network") {
		t.Error("the hint above the list is missing")
	}
	a.fw.Bans = a.fw.Bans[:1]
	if strings.Contains(ansi.Strip(a.render()), "bracketed together") {
		t.Error("no groups, no hint")
	}
}

func TestBlockWholeNetworkFromTheList(t *testing.T) {
	a := fwApp(t)
	a.fw.Bans = []firewall.Ban{{IP: "195.178.110.4", Jail: "tsa-probes"}, {IP: "195.178.110.9", Jail: "tsa-probes"}}
	a.fwCur = 1
	cmd := a.banNetwork()
	if a.bd == nil || a.bd.target.Value() != "195.178.110.0/24" {
		t.Fatalf("B should open the dialog with the /24: %+v", a.bd)
	}
	drain(a, cmd)
	got := []string{}
	for _, c := range a.bd.choices {
		got = append(got, c.label+" "+c.val)
	}
	joined := strings.Join(got, "|")
	if !strings.Contains(joined, "This address only 195.178.110.9") || !strings.Contains(joined, "This /24 network 195.178.110.0/24") {
		t.Errorf("the lookup should describe the selected address and offer the /24: %v", got)
	}
}

func TestNeverBannedAddAndRemove(t *testing.T) {
	a := fwApp(t)
	a.cfocus = stopAllow
	if !strings.Contains(ansi.Strip(a.render()), "Allow list (1)") {
		t.Fatal("the Allow list box should list the demo entry")
	}
	press(a, "a")
	if a.modal == nil || len(a.modal.inputs) != 2 {
		t.Fatal("a should open the allow dialog")
	}
	a.modal.inputs[0].SetValue("nonsense")
	press(a, "enter")
	if a.modal == nil || a.job != nil {
		t.Fatal("an incomplete address must keep the dialog open and start nothing")
	}
	a.modal.inputs[0].SetValue("203.0.113.7")
	press(a, "enter")
	if a.modal == nil || a.job != nil || !strings.Contains(strings.Join(a.modal.live().lines, " "), "already") {
		t.Fatal("a duplicate must be refused")
	}
	a.modal.inputs[0].SetValue("198.51.100.4")
	press(a, "enter")
	if a.job == nil {
		t.Fatal("a valid address should start a job")
	}
	a.onJob(sys.Event{Done: true})
	if len(a.fw.Allow) != 2 {
		t.Fatalf("the list should have grown: %d", len(a.fw.Allow))
	}
	a.allowCur = 1
	press(a, "u")
	a.modalKey("left") // Cancel is preselected; choose Remove
	a.modal.sel = 0
	a.modalKey("enter")
	a.onJob(sys.Event{Done: true})
	if len(a.fw.Allow) != 1 || a.fw.Allow[0].Addr != "203.0.113.7" {
		t.Fatalf("remove should drop the selected row: %+v", a.fw.Allow)
	}
}

func TestAllowListShowsPendingEntryAndFocusesFirst(t *testing.T) {
	a := fwApp(t)
	a.fw.Allow = nil
	a.cfocus = stopBans
	press(a, "a")
	a.modal.inputs[0].SetValue("198.51.100.4")
	press(a, "enter")
	if v := ansi.Strip(a.render()); !strings.Contains(v, "198.51.100.4") || !strings.Contains(v, "saving…") {
		t.Fatalf("the entry should show as saving while the job runs:\n%s", v)
	}
	a.onJob(sys.Event{Done: true})
	if a.cfocus != stopAllow || a.allowCur != 0 || a.allowPend != nil {
		t.Fatalf("the first entry should take the focus: stop %d row %d pend %v", a.cfocus, a.allowCur, a.allowPend)
	}
	a.cfocus, a.allowCur = stopBans, 0 // a second addition leaves the focus where it is
	press(a, "a")
	a.modal.inputs[0].SetValue("198.51.100.5")
	press(a, "enter")
	a.onJob(sys.Event{Done: true})
	if a.cfocus != stopBans {
		t.Fatal("adding to a non-empty list must not move the focus")
	}
}

func TestArrowsCrossBetweenAllowListAndBans(t *testing.T) {
	a := fwApp(t)
	a.cfocus, a.allowCur = stopAllow, 0
	press(a, "down")
	if a.cfocus != stopBans || a.fwCur != 0 {
		t.Fatalf("down from the last allowed address should land on the first ban: stop %d row %d", a.cfocus, a.fwCur)
	}
	press(a, "up")
	if a.cfocus != stopAllow || a.allowCur != len(a.fw.Allow)-1 {
		t.Fatalf("up from the first ban should land on the last allowed address: stop %d row %d", a.cfocus, a.allowCur)
	}
	a.fw.Allow = nil
	a.cfocus, a.fwCur = stopBans, 0
	press(a, "up")
	if a.cfocus != stopAllow { // an empty list is still a focus stop (Tab visits it too), so the arrows go through it
		t.Fatal("with an empty allow list, up from the first ban still lands on the Allow list box")
	}
	press(a, "up")
	if a.cfocus != a.stops[0] {
		t.Fatalf("and one more up reaches the collapsible above it, got stop %d", a.cfocus)
	}
}

func TestAllowAndBlockCheckAgainstTheOtherList(t *testing.T) {
	a := fwApp(t)
	// allow an address that is banned: its ban goes with it
	press(a, "a")
	a.modal.inputs[0].SetValue("203.0.113.9")
	if r := a.modal.live(); !r.ready || !strings.Contains(strings.Join(r.lines, " "), "lifts the ban on 203.0.113.9") {
		t.Fatalf("allowing a banned address should lift the ban: %+v", r)
	}
	nb := len(a.fw.Bans)
	press(a, "enter")
	a.onJob(sys.Event{Done: true})
	if len(a.fw.Bans) != nb-1 || len(a.fw.Allow) != 2 {
		t.Fatalf("ban lifted and address allowed: bans %d, allow %d", len(a.fw.Bans), len(a.fw.Allow))
	}
	// inside a hand-made range: refused outright
	press(a, "a")
	a.modal.inputs[0].SetValue("192.0.2.5")
	if r := a.modal.live(); r.ready || !r.bad {
		t.Fatalf("an address inside a blocked range can't be allowed: %+v", r)
	}
	press(a, "enter")
	if a.modal == nil || a.busy() {
		t.Fatal("the button must do nothing while the check fails")
	}
	a.modal = nil
	// block an allowed address: it leaves the Allow list
	a.openBan("203.0.113.7", "", "manual")
	if ck, _, _ := a.blockCheck("203.0.113.7"); !ck.ready || len(ck.lines) != 1 {
		t.Fatalf("blocking an allowed address should say it removes it: %+v", ck)
	}
	a.bd.at = a.bd.stops() - 1
	press(a, "enter")
	a.onJob(sys.Event{Done: true})
	for _, x := range a.fw.Allow {
		if x.Addr == "203.0.113.7" {
			t.Fatal("the blocked address must leave the Allow list")
		}
	}
	// block inside a wider allowed range: refused
	a.fw.Allow = append(a.fw.Allow, firewall.Allowed{Addr: "198.51.100.0/24"})
	if ck, _, _ := a.blockCheck("198.51.100.50"); ck.ready || !ck.bad {
		t.Fatalf("blocking inside an allowed range must be refused: %+v", ck)
	}
}

func TestDialogWaitsForFirewallData(t *testing.T) {
	a := fwApp(t)
	a.fw = nil
	a.fwLoading = false
	cmd := a.openBan("203.0.113.50", "", "logs")
	if cmd == nil || !a.fwLoading {
		t.Fatal("opening the dialog without data should start a load")
	}
	a.bd.at = a.bd.stops() - 1
	press(a, "enter")
	if a.bd == nil || a.job != nil {
		t.Fatal("Block must wait for the data")
	}
	drain(a, cmd)
	if a.fw == nil {
		t.Fatal("data should have arrived")
	}
	a.bd.at = a.bd.stops() - 1
	press(a, "enter")
	if a.job == nil {
		t.Fatal("with the data in and no collision, Block works")
	}
}

func TestFirewallRefreshesWhenStaleAndKeepsSelection(t *testing.T) {
	a := fwApp(t)
	a.opts.Demo = false
	a.fwAt = time.Now()
	if a.fwStale() {
		t.Fatal("fresh data is not stale")
	}
	a.fwAt = time.Now().Add(-time.Minute)
	if !a.fwStale() {
		t.Fatal("old data on the Firewall screen should refresh")
	}
	a.section = secSites
	if a.fwStale() {
		t.Fatal("no refresh while another screen is showing")
	}
	a.bd = &banDlg{}
	if !a.fwStale() {
		t.Fatal("a dialog that checks against the data keeps it fresh too")
	}
	a.bd = nil
	a.section = secFirewall
	a.fwCur = 1
	sel := a.fw.Bans[1].IP
	s := *a.fw
	s.Bans = append([]firewall.Ban{{IP: "9.9.9.9", Rule: "tsa"}}, s.Bans...)
	a.fwStore(fwMsg{s: s, quiet: true})
	if a.fw.Bans[a.fwCur].IP != sel {
		t.Fatalf("the selected ban must stay selected when the list shifts: %s", a.fw.Bans[a.fwCur].IP)
	}
	bad := firewall.Snapshot{Err: "boom"}
	a.fwStore(fwMsg{s: bad, quiet: true})
	if a.fw.Err != "" {
		t.Fatal("a failed automatic refresh keeps the data on screen")
	}
}

func TestBansSearch(t *testing.T) {
	a := fwApp(t)
	press(a, "/")
	if !a.fwSearching {
		t.Fatal("/ on the Bans list opens the search")
	}
	press(a, "2", "0", "3")
	if n := len(a.visBans()); n != 1 || a.visBans()[0].IP != "203.0.113.9" {
		t.Fatalf("typing filters as you go: %+v", a.visBans())
	}
	if v := ansi.Strip(a.render()); !strings.Contains(v, "Bans (1 of 3)") {
		t.Fatalf("the title should show the filter:\n%s", v)
	}
	press(a, "enter")
	if a.fwSearching || a.fwQuery != "203" {
		t.Fatal("enter keeps the filter and leaves the search line")
	}
	a.askUnban() // acts on the filtered selection, not the first of all
	if a.modal == nil || !strings.Contains(strings.Join(a.modal.body, " "), "203.0.113.9") {
		t.Fatalf("unblock must act on the selected filtered row: %+v", a.modal)
	}
	a.modal = nil
	press(a, "esc")
	if a.fwQuery != "" || a.focus != focusContent {
		t.Fatal("esc clears the filter first and stays on the screen")
	}
	press(a, "/")
	for _, r := range "192.0.2.77" {
		press(a, string(r))
	}
	if n := len(a.visBans()); n != 1 || a.visBans()[0].IP != "192.0.2.0/24" {
		t.Fatalf("an address finds the range that contains it: %+v", a.visBans())
	}
	press(a, "esc")
	if len(a.visBans()) != len(a.fw.Bans) {
		t.Fatal("esc while typing clears the filter")
	}
}

func TestAllowRemovalShowsFadedRow(t *testing.T) {
	a := fwApp(t)
	a.cfocus, a.allowCur = stopAllow, 0
	press(a, "u")
	a.modal.sel = 0
	a.modalKey("enter")
	if v := ansi.Strip(a.render()); !strings.Contains(v, "removing…") {
		t.Fatalf("the row should show as removing while the job runs:\n%s", v)
	}
	a.onJob(sys.Event{Done: true})
	if a.allowDel != "" || len(a.fw.Allow) != 0 {
		t.Fatalf("after the job the row is gone: %q %d", a.allowDel, len(a.fw.Allow))
	}
}

func TestUnblockShowsFadedRow(t *testing.T) {
	a := fwApp(t)
	a.fwCur = 0
	a.askUnban()
	a.modalKey("enter")
	if v := ansi.Strip(a.render()); !strings.Contains(v, "unblocking…") {
		t.Fatalf("the ban row should show as unblocking while the job runs:\n%s", v)
	}
	a.onJob(sys.Event{Done: true})
	if a.banDel != "" {
		t.Fatal("the faded state ends with the job")
	}
}

func TestSearchLineIsVisibleAndScrollsIntoView(t *testing.T) {
	a := fwApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	if v := ansi.Strip(a.render()); !strings.Contains(v, "/ search: none") {
		t.Fatalf("the Bans box should show that it can be searched:\n%s", v)
	}
	for _, h := range []int{22, 26, 30} { // short windows: the Bans box starts below the fold
		a = fwApp(t)
		a.Update(tea.WindowSizeMsg{Width: 110, Height: h})
		a.fwScroll = 0
		press(a, "/")
		v := ansi.Strip(a.render())
		if !strings.Contains(v, "╭─ Bans") || !strings.Contains(v, "/ search: [") {
			t.Fatalf("height %d: opening the search must bring the top of the Bans box into view:\n%s", h, v)
		}
		press(a, "z", "z", "z") // nothing matches: the box must stay in view
		if v = ansi.Strip(a.render()); !strings.Contains(v, "╭─ Bans") || !strings.Contains(v, "no ban matches") {
			t.Fatalf("height %d: an empty result must keep the box in view:\n%s", h, v)
		}
	}
}

func TestArrowsMoveBetweenFocusStops(t *testing.T) {
	a := fwApp(t)
	if len(a.fw.Allow) == 0 || len(a.visBans()) < 2 {
		t.Fatal("the fixture needs allowed addresses and at least two bans")
	}
	a.cfocus = a.stops[0] // the collapsible fail2ban box
	if a.cfocus >= 0 {
		t.Fatalf("the first stop should be a collapsible, got %d", a.cfocus)
	}
	step := func(k string, wantStop, wantRow int) {
		t.Helper()
		press(a, k)
		a.render()
		row := a.allowCur
		if a.cfocus == stopBans {
			row = a.fwCur
		}
		if a.cfocus != wantStop || (wantStop > 0 && row != wantRow) {
			t.Fatalf("after %q: stop %d row %d, want stop %d row %d", k, a.cfocus, row, wantStop, wantRow)
		}
	}
	step("down", stopAllow, 0) // collapsible -> first allowed address
	for i := 1; i < len(a.fw.Allow); i++ {
		step("down", stopAllow, i) // inside the list the arrows move the selection
	}
	step("down", stopBans, 0)                // past the last allowed address -> first ban
	step("up", stopAllow, len(a.fw.Allow)-1) // above the first ban -> last allowed address
	for i := len(a.fw.Allow) - 2; i >= 0; i-- {
		step("up", stopAllow, i)
	}
	step("up", a.stops[0], 0) // above the first allowed address -> the collapsible
}
