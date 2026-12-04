package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/logs"
	"tsa/internal/nginx"
)

type fakeFeed struct {
	load, poll []logs.Entry
}

func (f *fakeFeed) Load(int) ([]logs.Entry, error) { return f.load, nil }
func (f *fakeFeed) Poll() ([]logs.Entry, error)    { p := f.poll; f.poll = nil; return p, nil }

func acc(t time.Time, site, path string, status int) logs.Entry {
	return logs.Entry{Time: t, Src: "access", Site: site, Client: "198.51.100.7", Method: "GET", Path: path, Proto: "HTTP/2.0", Status: status,
		Agent: "curl/8", Raw: `198.51.100.7 - - "GET ` + path + `"`}
}

// drain runs a command and whatever it asks for next, as the program's event loop would.
func drain(a *App, cmd tea.Cmd) {
	for i := 0; cmd != nil && i < 20; i++ {
		switch m := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range m {
				drain(a, c)
			}
			return
		default:
			_, cmd = a.Update(m)
		}
	}
}

func openLogs(t *testing.T, feed logs.Loader) *App {
	t.Helper()
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if feed != nil {
		a.src.Logs = logs.Mem(feed)
	}
	a.section, a.focus = secLogs, focusContent
	cmd := a.ensureLogs()
	if cmd == nil {
		t.Fatal("entering Logs should start a load")
	}
	drain(a, cmd)
	if a.lg == nil || !a.lg.ready {
		t.Fatalf("logs not loaded: %+v", a.lg)
	}
	return a
}

func TestLogsScreenLayout(t *testing.T) {
	a := openLogs(t, nil)
	if len(a.lg.view) < 50 {
		t.Fatalf("demo should provide plenty of entries, got %d", len(a.lg.view))
	}
	for _, sz := range [][2]int{{72, 20}, {100, 30}, {140, 40}, {200, 55}} {
		a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkFrame(t, a, "logs")
	}
	v := ansi.Strip(a.render())
	for _, want := range []string{"access", "error", "live", "search"} {
		if !strings.Contains(v, want) {
			t.Errorf("filter bar should mention %q", want)
		}
	}
}

func TestLogsFilters(t *testing.T) {
	a := openLogs(t, nil)
	lg := a.lg
	total := len(lg.view)
	a.onKey("e") // errors off
	for _, i := range lg.view {
		if lg.all[i].Src != "access" {
			t.Fatal("error rows should be hidden")
		}
	}
	a.onKey("e")
	a.onKey("a") // access off -> only errors
	for _, i := range lg.view {
		if lg.all[i].Src != "error" {
			t.Fatal("access rows should be hidden")
		}
	}
	a.onKey("c")
	if len(lg.view) != total {
		t.Fatalf("c should clear every filter: %d != %d", len(lg.view), total)
	}
	for i := 1; i < len(lg.view); i++ {
		if lg.all[lg.view[i]].Time.After(lg.all[lg.view[i-1]].Time) {
			t.Fatal("newest entries come first")
		}
	}
	a.onKey("5")
	for _, i := range lg.view {
		if r := lg.all[i]; r.Src == "access" && r.Status >= 500 {
			t.Fatal("5xx should be hidden")
		}
	}
	a.onKey("c")
	if lg.site == "" || lg.site == siteIdle || lg.site == siteNone {
		t.Fatalf("a real site is always selected, got %q", lg.site)
	}
	var first string
	for _, s := range lg.active() {
		if !isIdle(s) {
			first = s
			break
		}
	}
	if lg.site != first {
		t.Errorf("default is the first site in the logs alphabetically: %q vs %q", lg.site, first)
	}
	a.onKey("l") // the site list opens as a dialog
	if a.picker == nil || len(a.picker.items) < 2 {
		t.Fatal("s should open the site picker")
	}
	checkFrame(t, a, "site picker")
	act := lg.active() // pick another site that has entries
	for i, it := range a.picker.items {
		if it == siteLabel(act[1]) {
			a.picker.sel = i
		}
	}
	drain(a, a.onKey("enter"))
	if a.picker != nil || lg.site == "" {
		t.Fatal("enter picks the highlighted site")
	}
	for _, i := range lg.view {
		if lg.group(lg.all[i].Entry) != lg.site {
			t.Fatal("only the chosen site's rows should show")
		}
	}
	chosen := lg.site
	a.onKey("l")
	a.onKey("esc")
	a.onKey("c")
	if lg.site != chosen {
		t.Error("c clears filters but keeps the site")
	}
	total = len(lg.view)
	a.onKey("c")
	a.onKey("/") // search box: typing goes to the input, not the shortcuts
	for _, r := range "wp-login" {
		a.Update(typed(string(r)))
	}
	if !lg.searching || len(lg.view) == 0 || len(lg.view) >= total {
		t.Fatalf("search should narrow the list: searching=%v %d of %d", lg.searching, len(lg.view), total)
	}
	for _, i := range lg.view {
		if !strings.Contains(lg.all[i].Raw, "wp-login") {
			t.Fatal("every shown row should match the search")
		}
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if lg.searching || lg.search != "wp-login" {
		t.Error("enter keeps the filter and leaves the box")
	}
	a.onKey("/")
	a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if lg.search != "" || len(lg.view) != total {
		t.Error("esc clears the search")
	}
}

func TestLogsCursorSticksToEntry(t *testing.T) {
	a := openLogs(t, nil)
	lg := a.lg
	lg.move(10)
	for lg.all[lg.view[lg.cur]].Status/100 != 2 { // an entry the 4xx filter won't hide
		lg.move(lg.cur + 1)
	}
	id := lg.curID
	a.onKey("4") // hide 4xx, then show again: the selected entry must survive both rebuilds
	a.onKey("4")
	if lg.all[lg.view[lg.cur]].id != id {
		t.Error("cursor should stay on the same entry across filter changes")
	}
}

func TestLogsLiveFollowsOnlyAtNewest(t *testing.T) {
	now := time.Now()
	f := &fakeFeed{load: []logs.Entry{acc(now.Add(-3*time.Second), "a.dev", "/1", 200), acc(now.Add(-2*time.Second), "a.dev", "/2", 200), acc(now.Add(-time.Second), "a.dev", "/3", 200)}}
	a := openLogs(t, f)
	lg := a.lg
	path := func() string { return lg.all[lg.view[lg.cur]].Path }
	if lg.cur != 0 || path() != "/3" {
		t.Fatalf("starts on the newest entry at the top, cursor %d on %s", lg.cur, path())
	}
	cmd := a.onKey("L")
	if !lg.live || cmd == nil {
		t.Fatal("L turns live on and polls straight away")
	}
	a.Update(cmd()) // nothing new yet
	f.poll = []logs.Entry{acc(now, "a.dev", "/4", 404)}
	a.Update(a.pollLogs()())
	if len(lg.view) != 4 || lg.cur != 0 || path() != "/4" {
		t.Fatalf("on the newest, live should follow: %d rows, cursor %d on %s", len(lg.view), lg.cur, path())
	}
	a.onKey("down")
	a.onKey("down") // back in time: on /2
	f.poll = []logs.Entry{acc(now.Add(time.Second), "a.dev", "/5", 200)}
	a.Update(a.pollLogs()())
	if path() != "/2" || len(lg.view) != 5 {
		t.Fatalf("a reader who scrolled back must stay on their entry, on %s", path())
	}
	// an older entry arriving late (the other log was read later) slots in by time
	f.poll = []logs.Entry{acc(now.Add(-2500*time.Millisecond), "a.dev", "/late", 200)}
	a.Update(a.pollLogs()())
	if path() != "/2" {
		t.Error("a late entry must not move the selection")
	}
	for p, i := range lg.view {
		if lg.all[i].Path == "/late" && !(lg.all[lg.view[p-1]].Path == "/2" && lg.all[lg.view[p+1]].Path == "/1") {
			t.Error("late entry should sit between /2 and /1 by time")
		}
	}
}

func TestLogsDetail(t *testing.T) {
	a := openLogs(t, nil)
	a.onKey("enter")
	if a.pager == nil || !a.pager.raw {
		t.Fatal("enter should open the detail view")
	}
	body := ansi.Strip(strings.Join(a.pager.lines, "\n"))
	for _, want := range []string{"Time", "Client", "Raw line"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail should have a %q label:\n%s", want, body)
		}
	}
	checkFrame(t, a, "log detail")
	a.onKey("esc")
	if a.pager != nil {
		t.Error("esc closes the detail view")
	}
	// error entries carry their own fields
	for p, i := range a.lg.view {
		if a.lg.all[i].Src == "error" {
			a.lg.move(p)
			break
		}
	}
	a.onKey("enter")
	if body = ansi.Strip(strings.Join(a.pager.lines, "\n")); !strings.Contains(body, "Level") || !strings.Contains(body, "Message") {
		t.Errorf("error detail needs Level and Message:\n%s", body)
	}
}

func TestTwoLines(t *testing.T) {
	a, b := twoLines("GET /short HTTP/2.0", 40)
	if a != "GET /short HTTP/2.0" || b != "" {
		t.Errorf("fits on one line: %q %q", a, b)
	}
	long := strings.Repeat("word ", 40)
	a, b = twoLines(long, 30)
	if len([]rune(a)) > 30 || len([]rune(b)) > 30 || !strings.HasSuffix(b, "…") {
		t.Errorf("two lines, the second truncated: %q / %q", a, b)
	}
	a, b = twoLines(strings.Repeat("x", 100), 30) // no spaces to break on
	if len([]rune(a)) != 30 || len([]rune(b)) > 30 {
		t.Errorf("hard cut: %d %d", len([]rune(a)), len([]rune(b)))
	}
}

func TestLogsHostBanner(t *testing.T) {
	now := time.Now()
	a := openLogs(t, &fakeFeed{load: []logs.Entry{acc(now, "", "/", 200)}})
	if !strings.Contains(ansi.Strip(a.render()), "no site yet") {
		t.Error("access lines without a site should offer the log_format fix")
	}
	a.onKey("S")
	if a.sd == nil || !strings.Contains(ansi.Strip(a.render()), "Record more in the nginx access log") {
		t.Fatalf("S should open the setup dialog listing the log format change: %+v", a.sd)
	}
	a.onKey("esc")
	a.askLogFormat()
	if a.pager == nil || !a.pager.diff || !strings.Contains(strings.Join(a.pager.lines, "\n"), `+                      '"$http_user_agent" "$http_x_forwarded_for" "$host" $request_time $upstream_response_time';`) {
		t.Fatalf("the log_format diff should add the site and the timings: %+v", a.pager)
	}
	a.onKey("esc") // discard (remembered as declined)
	if a.job != nil {
		t.Error("discarding must not run anything")
	}
}

func TestLogsReloadKeepsPlace(t *testing.T) {
	now := time.Now()
	es := []logs.Entry{acc(now.Add(-4*time.Second), "a.dev", "/1", 200), acc(now.Add(-3*time.Second), "a.dev", "/2", 200), acc(now.Add(-2*time.Second), "a.dev", "/3", 200), acc(now.Add(-time.Second), "a.dev", "/4", 200)}
	a := openLogs(t, &fakeFeed{load: es})
	a.onKey("down")
	a.onKey("down") // two back in time: on /2
	a.Update(a.onKey("r")())
	if got := a.lg.all[a.lg.view[a.lg.cur]].Path; got != "/2" {
		t.Errorf("reload should keep the selected entry, on %q", got)
	}
}

func TestLogsDetailMultiLine(t *testing.T) {
	e := logs.Entry{Time: time.Now(), Src: "error", Level: "error", Site: "a.dev", Client: "1.2.3.4",
		Msg: "FastCGI sent in stderr: \"PHP message: boom\nType: X\nCode: 404", Raw: "2026/11/02 22:00:00 [error] x\nType: X\nCode: 404"}
	a := openLogs(t, &fakeFeed{load: []logs.Entry{e}})
	a.onKey("enter")
	body := ansi.Strip(strings.Join(a.pager.lines, "\n"))
	if !strings.Contains(body, "Type: X") || !strings.Contains(body, "Code: 404") {
		t.Errorf("every line of a multi-line message should show:\n%s", body)
	}
	for _, l := range a.pager.lines {
		if strings.Contains(l, "\n") {
			t.Fatal("pager lines must be single lines")
		}
	}
	checkFrame(t, a, "multi-line detail")
}

func TestSiteLabel(t *testing.T) {
	if siteLabel("0.0.0.0:443") != "(no vhost) 0.0.0.0:443" || siteLabel("a.dev") != "a.dev" || siteLabel("_") != "(malformed requests)" || siteLabel("1.2.3.4") != "(by IP) 1.2.3.4" {
		t.Error("siteLabel")
	}
}

func TestIsIdle(t *testing.T) {
	for s, want := range map[string]bool{"0.0.0.0": true, "0.0.0.0:443": true, "[::]:443": true, "_": true, "1.2.3.4": true, "peter-epp.dev": false, "": false} {
		if isIdle(s) != want {
			t.Errorf("isIdle(%q) != %v", s, want)
		}
	}
}

func TestLogsAltArrowNavigation(t *testing.T) {
	a := openLogs(t, nil)
	lg := a.lg
	key := func(t rune) { a.Update(tea.KeyPressMsg{Code: t, Mod: tea.ModAlt}) }
	key(tea.KeyRight)
	if lg.cur != len(lg.view)-1 {
		t.Fatalf("alt+right should reach the oldest entry, cur=%d", lg.cur)
	}
	key(tea.KeyUp)
	if lg.cur >= len(lg.view)-1 {
		t.Error("alt+up should page toward the newest")
	}
	key(tea.KeyDown)
	key(tea.KeyLeft)
	if lg.cur != 0 {
		t.Errorf("alt+left should reach the newest entry, cur=%d", lg.cur)
	}
}

func TestLogsGroupByVhost(t *testing.T) {
	lg := newLogState()
	lg.setVhosts([]row{
		{Vhost: nginx.Vhost{Domain: "a.ca", Names: []string{"a.ca", "www.a.ca", "api.a.ca"}}},
		{Vhost: nginx.Vhost{Domain: "m.a.ca", Names: []string{"m.a.ca"}}},
	})
	for host, want := range map[string]string{
		"www.a.ca": "a.ca", "a.ca": "a.ca", "remote.a.ca": "a.ca", // a vhost name, or any subdomain of its domain
		"x.m.a.ca": "m.a.ca", "m.a.ca": "m.a.ca", // the longest domain wins
		"mail.gone.com": siteOther, "www.gone.com": siteOther, "gone.com": siteOther,
		"1.2.3.4": "1.2.3.4", "_": "_", "0.0.0.0:443": "0.0.0.0:443",
	} {
		if got := lg.key(host); got != want {
			t.Errorf("key(%q) = %q, want %q", host, got, want)
		}
	}
	for host, want := range map[string]string{"a.ca": "-", "www.a.ca": "www", "remote.a.ca": "remote", "mail.gone.com": "mail.gone.com"} {
		if got := prefix(host, lg.key(host)); got != want {
			t.Errorf("prefix(%q) = %q, want %q", host, got, want)
		}
	}
	lg.seen = map[[2]string]bool{{"", "a.ca"}: true, {"", "www.a.ca"}: true, {"", "remote.a.ca"}: true, {"", "mail.gone.com"}: true}
	lg.site = "a.ca"
	if lg.prefixW() != 6 {
		t.Errorf("prefixW = %d", lg.prefixW())
	}
	lg.site = siteOther
	if lg.prefixW() != len("mail.gone.com") {
		t.Errorf("other hosts show full names, got %d", lg.prefixW())
	}
}

func TestLogs444Toggle(t *testing.T) {
	a := openLogs(t, nil)
	lg := a.lg
	lg.rebuild()
	all := len(lg.view)
	a.onKey("d")
	if lg.show444 || len(lg.view) > all {
		t.Error("d should hide 444s")
	}
	a.onKey("c")
	if !lg.show444 {
		t.Error("c should restore 444s")
	}
}

func TestLogsPerSiteFileGroupsRenamedHosts(t *testing.T) {
	lg := newLogState()
	lg.setVhosts([]row{{Vhost: nginx.Vhost{Domain: "www.new.ca", Names: []string{"www.new.ca"}}}})
	old := logs.Entry{Log: "new.ca", Site: "old.ca"} // written before a rename, still in the site's own file
	if lg.group(old) != "new.ca" {
		t.Error("an entry belongs to the site of the file it is in, whatever hostname it recorded")
	}
	if lg.group(logs.Entry{Site: "old.ca"}) != siteOther {
		t.Error("the same host in the main log has no vhost")
	}
	if prefix("old.ca", "new.ca") != "old.ca" || prefix("www.new.ca", "new.ca") != "www" || prefix("new.ca", "new.ca") != "-" {
		t.Error("prefixes")
	}
	if lg.key("www.new.ca") != "new.ca" {
		t.Error("a vhost whose main name is www groups under the bare domain")
	}
}

func TestLogsPageInAsYouScroll(t *testing.T) {
	now := time.Now()
	var es []logs.Entry
	for i := 0; i < 700; i++ { // oldest first
		es = append(es, acc(now.Add(time.Duration(i-700)*time.Second), "a.dev", "/"+strconv.Itoa(i), 200))
	}
	a := openLogs(t, &fakeFeed{load: es})
	lg := a.lg
	if len(lg.all) != logPage || !lg.more {
		t.Fatalf("only the first page loads: %d entries, more %v", len(lg.all), lg.more)
	}
	if lg.all[len(lg.all)-1].Path != "/699" {
		t.Error("the first page is the newest entries")
	}
	if cmd := a.ensureLogs(); cmd != nil {
		t.Fatal("no fetch while the reader is far from the end")
	}
	lg.move(len(lg.view) - 1)
	cmd := a.ensureLogs()
	if cmd == nil || !lg.paging {
		t.Fatal("reaching the end of what is loaded should fetch the next page")
	}
	if !strings.Contains(ansi.Strip(a.render()), "loading older") {
		t.Error("a loading note should show while the page is fetched")
	}
	drain(a, cmd)
	if len(lg.all) != 2*logPage || lg.paging {
		t.Fatalf("second page should be in: %d entries", len(lg.all))
	}
	if got := lg.all[lg.view[lg.cur]].Path; got != "/500" {
		t.Errorf("the cursor stays on the same entry while older ones are added, on %s", got)
	}
	for i := 0; i < 5 && lg.more; i++ {
		lg.move(len(lg.view) - 1)
		drain(a, a.ensureLogs())
	}
	if len(lg.all) != 700 || lg.more {
		t.Errorf("all 700 should end up loaded, got %d more %v", len(lg.all), lg.more)
	}
	if !strings.Contains(ansi.Strip(a.render()), "start of the logs") {
		t.Error("the end of the logs should be marked")
	}
}

func TestLogsSwitchSiteDropsStaleAnswers(t *testing.T) {
	now := time.Now()
	var es []logs.Entry
	for i := 0; i < 300; i++ {
		es = append(es, acc(now.Add(time.Duration(i-300)*time.Second), "a.dev", "/a"+strconv.Itoa(i), 200))
		es = append(es, acc(now.Add(time.Duration(i-300)*time.Second), "b.dev", "/b"+strconv.Itoa(i), 200))
	}
	a := openLogs(t, &fakeFeed{load: es})
	lg := a.lg
	first := lg.site
	lg.move(len(lg.view) - 1)
	stale := a.ensureLogs() // a page of the first site is on its way ...
	if stale == nil {
		t.Fatal("expected a page fetch")
	}
	lg.site = "something-else"
	lg.gen++ // ... when another site is opened
	before := len(lg.all)
	a.Update(stale())
	if len(lg.all) != before {
		t.Error("an answer for the previous site must be dropped")
	}
	_ = first
}

func TestLogsHeaderShowsRangeOfTotal(t *testing.T) {
	now := time.Now()
	var es []logs.Entry
	for i := 0; i < 700; i++ {
		st := 200
		if i%10 == 0 {
			st = 404
		}
		es = append(es, acc(now.Add(time.Duration(i-700)*time.Second), "a.dev", "/"+strconv.Itoa(i), st))
	}
	a := openLogs(t, &fakeFeed{load: es})
	lg := a.lg
	if lg.tally == nil {
		t.Fatal("the total should be counted once the first page is in")
	}
	v := ansi.Strip(a.render())
	for _, line := range strings.Split(v, "\n") {
		if strings.Contains(line, "of 700") {
			body := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(line), "│"), " ")
			if !strings.HasSuffix(body, "of 700") || strings.Index(body, "1-") < len(body)-14 {
				t.Errorf("the range should sit at the right edge: %q", line)
			}
		}
	}
	if !strings.Contains(v, "of 700") || !strings.Contains(v, "1-") {
		t.Errorf("header should read N-M of 700 while only %d are loaded:\n%s", len(lg.all), v)
	}
	a.onKey("4") // hide 4xx: 70 of the 700 are 404s
	if got := lg.total(); got != 630 {
		t.Errorf("the total should follow the status filters: %d", got)
	}
	a.onKey("4")
	lg.move(5)
	lg.top = 3
	if !strings.Contains(lg.rangeText(10), "4-13 of 700") {
		t.Errorf("range should follow the scroll position: %s", lg.rangeText(10))
	}
}

func TestLogsServerWideLogsInThePicker(t *testing.T) {
	d := t.TempDir()
	for _, sub := range []string{"nginx", "fpm", "cb"} {
		os.MkdirAll(filepath.Join(d, sub), 0o755)
	}
	os.WriteFile(filepath.Join(d, "nginx", "access.log"), []byte(`1.1.1.1 - - [03/Nov/2026:10:00:00 -0600] "GET / HTTP/1.1" 200 5 "-" "ua" "-" "a.dev"`+"\n"), 0o644)
	os.WriteFile(filepath.Join(d, "fpm", "error.log"), []byte("[03-Nov-2026 06:55:52] WARNING: [pool www] server reached pm.max_children setting (6)\n[03-Nov-2026 06:55:53] NOTICE: ready to handle connections\n"), 0o644)
	os.WriteFile(filepath.Join(d, "cb", "letsencrypt.log"), []byte("2026-11-01 04:16:52,541:DEBUG:certbot._internal.main:certbot version: 3.1.0\n2026-11-01 04:16:53,000:ERROR:certbot._internal.renewal:Failed to renew certificate x\n"), 0o644)

	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 36})
	a.src.Logs = &logs.Files{Dir: filepath.Join(d, "nginx"), FPMDir: filepath.Join(d, "fpm"), CertbotDir: filepath.Join(d, "cb")}
	a.section, a.focus = secLogs, focusContent
	drain(a, a.ensureLogs())
	pick := func(label string) {
		a.onKey("l")
		for i, it := range a.picker.items {
			if it == label {
				a.picker.sel = i
			}
		}
		drain(a, a.onKey("enter"))
	}
	a.onKey("l")
	items := a.picker.items
	a.onKey("esc")
	last := items[len(items)-2:]
	if last[0] != "(certbot)" && last[1] != "(certbot)" || last[0] != "(php-fpm)" && last[1] != "(php-fpm)" {
		t.Errorf("both server-wide logs should come last in the picker: %v", items)
	}

	pick("(php-fpm)")
	v := ansi.Strip(a.render())
	if !strings.Contains(v, "pm.max_children") || !strings.Contains(v, "ready to handle") || !strings.Contains(v, "notices") {
		t.Errorf("php-fpm view should list its entries and offer the notices toggle:\n%s", v)
	}
	a.onKey("d") // hide notices
	if v = ansi.Strip(a.render()); strings.Contains(v, "ready to handle") || !strings.Contains(v, "1-1 of 1") {
		t.Errorf("d should hide the notices and the range follow:\n%s", v)
	}

	pick("(certbot)")
	v = ansi.Strip(a.render())
	if !strings.Contains(v, "Failed to renew") || strings.Contains(v, "certbot version") {
		t.Errorf("certbot starts without its debug lines:\n%s", v)
	}
	a.onKey("d")
	if v = ansi.Strip(a.render()); !strings.Contains(v, "certbot version") {
		t.Error("d should bring the debug lines back")
	}
	pick(siteOther) // the demo vhosts don't include a.dev
	if v = ansi.Strip(a.render()); !strings.Contains(v, "GET /") || !strings.Contains(v, "444") {
		t.Errorf("switching back restores the nginx filters:\n%s", v)
	}
}

func TestLogsRowsTakeTwoLinesOnlyWhenNeeded(t *testing.T) {
	now := time.Now()
	var es []logs.Entry
	for i := 0; i < 120; i++ {
		msg := "short " + strconv.Itoa(i)
		if i%10 == 0 {
			msg = "a long message that needs the second line " + strings.Repeat("word ", 40) + strconv.Itoa(i)
		}
		es = append(es, logs.Entry{Time: now.Add(time.Duration(i-120) * time.Second), Src: "error", Level: "error", Site: "a.dev", Msg: msg, Raw: msg})
	}
	a := openLogs(t, &fakeFeed{load: es})
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 40})
	lg := a.lg
	v := ansi.Strip(a.render())
	if lg.vis <= (40-4-4-3)/2 || !strings.Contains(v, "short 119") || !strings.Contains(v, "short 118") {
		t.Errorf("one-line entries should pack closer: %d entries on screen\n%s", lg.vis, v)
	}
	lg.move(len(lg.view) - 1)
	v = ansi.Strip(a.render())
	if !strings.Contains(v, "short 1\n") && !strings.Contains(v, "short 1 ") {
		t.Errorf("the last entry must be on screen after End:\n%s", v)
	}
	if !strings.Contains(v, " of 120") {
		t.Error("range should follow")
	}
	for i := 0; i < 40; i++ { // walking down and up never loses the cursor
		lg.move(lg.cur + 1)
		a.render()
		if lg.cur < lg.top || lg.cur >= lg.top+lg.vis {
			t.Fatalf("cursor %d outside the drawn entries %d..%d", lg.cur, lg.top, lg.top+lg.vis)
		}
	}
}

func TestLogsServerWideViewsHaveNoClientColumn(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "fpm"), 0o755)
	os.MkdirAll(filepath.Join(d, "nginx"), 0o755)
	os.WriteFile(filepath.Join(d, "fpm", "error.log"), []byte("[03-Nov-2026 06:55:52] WARNING:     [pool www]   indented message\n"), 0o644)
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 36})
	a.src.Logs = &logs.Files{Dir: filepath.Join(d, "nginx"), FPMDir: filepath.Join(d, "fpm")}
	a.section, a.focus = secLogs, focusContent
	drain(a, a.ensureLogs())
	a.lg.site = "(php-fpm)"
	drain(a, a.openSite())
	v := ansi.Strip(a.render())
	if strings.Contains(v, "CLIENT") || !strings.Contains(v, "WARNING"[:0]+"[pool www] indented message") {
		t.Errorf("no client column, and message whitespace trimmed:\n%s", v)
	}
	if !strings.Contains(v, "log: (php-fpm)") {
		t.Error("the filter reads 'log:' now that not everything is a site")
	}
}

func TestLogsLevelNamesFitTheStatusColumn(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "fpm"), 0o755)
	os.MkdirAll(filepath.Join(d, "nginx"), 0o755)
	os.WriteFile(filepath.Join(d, "fpm", "error.log"), []byte("[03-Nov-2026 06:55:52] WARNING: first message\n[03-Nov-2026 06:55:53] NOTICE: second message\n[03-Nov-2026 06:55:54] ERROR: third message\n"), 0o644)
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 130, Height: 36})
	a.src.Logs = &logs.Files{Dir: filepath.Join(d, "nginx"), FPMDir: filepath.Join(d, "fpm")}
	a.section, a.focus = secLogs, focusContent
	drain(a, a.ensureLogs())
	a.lg.site = "(php-fpm)"
	drain(a, a.openSite())
	col := -1
	for _, line := range strings.Split(ansi.Strip(a.render()), "\n") {
		for _, m := range []string{"first message", "second message", "third message"} {
			if i := strings.Index(line, m); i >= 0 {
				i = len([]rune(line[:i])) // columns, not bytes: the selected row's marker is a wide character
				if col >= 0 && i != col {
					t.Errorf("messages must start in the same column whatever the level: %d vs %d in %q", i, col, line)
				}
				col = i
			}
		}
	}
	if col < 0 {
		t.Fatal("no messages on screen")
	}
	if v := ansi.Strip(a.render()); !regexp.MustCompile(`warn +first`).MatchString(v) || strings.Contains(v, "warning") {
		t.Error("the level shows as warn so it fits the six-column status field")
	}
}
