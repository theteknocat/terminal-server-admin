package ui

import (
	"errors"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"tsa/internal/nginx"
	"tsa/internal/sys"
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
	if a.status["site:lechiencollars.ca"].kind != statNone || a.rows[a.siteCur].Enabled || a.modal == nil {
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

func TestBuiltinEditor(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.onKey("v") // v views the config
	if a.pager == nil || a.pager.edit == nil {
		t.Fatal("v should open the config viewer")
	}
	a.onKey("e") // e in the viewer opens the built-in editor
	if a.editor == nil || a.pager != nil {
		t.Fatal("e should open the editor and close the viewer")
	}
	if a.editor.dirty() {
		t.Fatal("untouched editor must round-trip the file text exactly")
	}
	checkFrame(t, a, "editor")

	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("# note")})
	if !a.editor.dirty() {
		t.Fatal("typing should mark the editor modified")
	}
	checkFrame(t, a, "editor dirty")

	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS}) // review
	if a.pager == nil || !a.pager.diff {
		t.Fatal("ctrl+s should open the diff review")
	}
	a.onKey("esc") // back out of the review: editor still there
	if a.editor == nil {
		t.Fatal("backing out of review must keep the editor")
	}

	a.Update(tea.KeyMsg{Type: tea.KeyEsc}) // dirty -> confirm
	if a.modal == nil {
		t.Fatal("esc on a modified editor must ask before discarding")
	}
	checkFrame(t, a, "discard modal")
	a.modal.pick(1)
	a.modal = nil
	if a.editor != nil {
		t.Fatal("discard should close the editor")
	}
}

func openFormFor(t *testing.T, a *App, domain string) {
	t.Helper()
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	a.section, a.focus = secSites, focusContent
	a.siteCur = siteIdx(a, domain)
	a.onKey("enter")
	if a.form == nil {
		t.Fatalf("form did not open for %s (note: %s)", domain, a.toast)
	}
}

func TestSettingsFormSave(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	checkFrame(t, a, "form")
	key := func(k tea.KeyType) { a.Update(tea.KeyMsg{Type: k}) }
	a.form.canon = 2                                                        // bare -> www (the server's peter-epp.dev starts as www -> bare)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2"), Alt: true}) // the PHP tab
	key(tea.KeyDown)                                                        // from the tab bar to the upload size
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("64")})
	if a.form.pPost.Value() != "72" {
		t.Fatalf("the input size should follow the upload size, got %q", a.form.pPost.Value())
	}
	checkFrame(t, a, "form edited")
	key(tea.KeyCtrlS)
	if a.pager == nil || !a.pager.diff {
		t.Fatalf("expected diff review (note: %s)", a.toast)
	}
	diff := strings.Join(a.pager.lines, "\n")
	for _, want := range []string{"tsa:begin canonical", "client_max_body_size 72M", "upload_max_filesize=64M", "post_max_size=72M", "Terminal Server Admin"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}
	checkFrame(t, a, "form review")
	a.onKey("esc") // back out of review: form stays
	if a.form == nil {
		t.Fatal("backing out of the review must keep the form")
	}
	key(tea.KeyCtrlS)
	drive(a, a.onKey("enter")) // Apply
	if a.form != nil || a.status["site:peter-epp.dev"].kind != statOK {
		t.Fatalf("apply failed: form=%v status=%+v", a.form != nil, a.status["site:peter-epp.dev"])
	}
	// the saved config now parses back with the settings, and reopening shows them
	openFormFor(t, a, "peter-epp.dev")
	if a.form.canon != 2 || a.form.pUpload.Value() != "64" || a.form.pPost.Value() != "72" || a.form.postManual {
		t.Fatalf("reopened form lost its settings: canon=%d upload=%q post=%q", a.form.canon, a.form.pUpload.Value(), a.form.pPost.Value())
	}
}

func TestSettingsFormValidationAndRenew(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2"), Alt: true})
	a.Update(tea.KeyMsg{Type: tea.KeyDown})
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("lots")}) // numbers only: ignored
	if a.form.pUpload.Value() != "" {
		t.Fatalf("letters must not be accepted, got %q", a.form.pUpload.Value())
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("100")})
	a.form.pPost.SetValue("50") // an input size below the upload size
	a.form.postManual = true
	checkFrame(t, a, "form bad php")
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.pager != nil || a.form == nil || !strings.Contains(a.form.msg, "max input size") {
		t.Fatalf("a too-small input size must be rejected with a note; msg=%q", a.form.msg)
	}

	// a due cert that already covers both names: renew is pre-checked; no config change -> renew confirm
	a = loadedApp(t)
	openFormFor(t, a, "old-site.example")
	if !a.form.due || !a.form.renew {
		t.Fatalf("9d cert should be due and pre-checked: %+v", a.form)
	}
	checkFrame(t, a, "form due")
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.modal == nil || a.modal.title != "Renew certificate" {
		t.Fatalf("expected renew confirm, got %+v", a.modal)
	}
	m := a.modal
	a.modal = nil
	drive(a, m.pick(0))
	if a.status["old-site.example"].kind != statOK {
		t.Fatalf("renew should succeed in the demo: %+v", a.status["old-site.example"])
	}
}

func saveForm(t *testing.T, a *App) {
	t.Helper()
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
}

func TestFormRenameDomain(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	a.form.domain.SetValue("new-name.dev")
	checkFrame(t, a, "form rename")
	saveForm(t, a)
	if a.pager == nil {
		t.Fatalf("expected review (modal=%+v note=%q)", a.modal, a.toast)
	}
	plan := strings.Join(a.pager.lines, "\n")
	for _, want := range []string{"issue a new certificate", "Rename peter-epp.dev.conf to new-name.dev.conf", "old certificate", "server_name new-name.dev www.new-name.dev"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("review missing %q:\n%s", want, plan)
		}
	}
	drive(a, a.onKey("enter"))
	i := siteIdx(a, "new-name.dev")
	if i < 0 || siteIdx(a, "peter-epp.dev") >= 0 || a.rows[i].File != "/etc/nginx/vhosts.d/new-name.dev.conf" {
		t.Fatalf("row not renamed: %+v", a.rows)
	}
	if a.status["site:new-name.dev"].kind != statOK || a.certLookup("new-name.dev") == nil {
		t.Fatalf("status/cert after rename: %+v %v", a.status["site:new-name.dev"], a.certLookup("new-name.dev"))
	}
	if c, _ := a.src.ReadConfig("/etc/nginx/vhosts.d/new-name.dev.conf"); !strings.Contains(c, "live/new-name.dev/") {
		t.Fatalf("config not rewritten for the new name:\n%s", c)
	}
	if a.rows[a.siteCur].Domain != "new-name.dev" {
		t.Fatal("selection should follow the renamed site")
	}
}

func TestFormRenameFailsSafely(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	a.form.domain.SetValue("bad-name.dev") // demo: DNS warning, then certbot fails
	saveForm(t, a)
	if a.modal == nil || a.modal.title != "Warnings" || !strings.Contains(strings.Join(a.modal.body, " "), "doesn't resolve") {
		t.Fatalf("expected a DNS warning dialog, got %+v", a.modal)
	}
	checkFrame(t, a, "warnings")
	m := a.modal
	a.modal = nil
	m.pick(0) // continue anyway -> review
	drive(a, a.onKey("enter"))
	if a.status["site:peter-epp.dev"].kind != statNone || siteIdx(a, "peter-epp.dev") < 0 || siteIdx(a, "bad-name.dev") >= 0 {
		t.Fatalf("a failed issuance must leave the site untouched: %+v", a.status["site:peter-epp.dev"])
	}
}

func TestFormDocroot(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	a.form.docroot.SetValue("/var/www/vhosts/missing-dir")
	saveForm(t, a)
	if !strings.Contains(a.form.msg, "doesn't exist") {
		t.Fatalf("missing directory must be refused: %q", a.form.msg)
	}
	a.form.docroot.SetValue("/var/www/vhosts/other")
	saveForm(t, a)
	if a.modal == nil || !strings.Contains(strings.Join(a.modal.body, " "), "still mention the old docroot") {
		t.Fatalf("expected the leftovers warning, got %+v", a.modal)
	}
}

func TestProblemModalAndHelp(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	r := a.rows[siteIdx(a, "peter-epp.dev")]
	c, _ := a.src.ReadConfig(r.File)
	good, _ := nginx.Apply(c, nginx.Settings{PHP: &nginx.PHPValues{Upload: "8"}})
	a.src.WriteConfig(r.File, r.File, strings.Replace(good, "client_max_body_size 16M;", "client_max_body_size 16M;\n    proxy_read_timeout 5m;", 1))
	openFormForNoFatal(a, "peter-epp.dev")
	if a.form != nil || a.modal == nil || !strings.Contains(strings.Join(a.modal.body, " "), "proxy_read_timeout") {
		t.Fatalf("custom line inside a block must open the problem dialog citing it: %+v", a.modal)
	}
	checkFrame(t, a, "problem")
	m := a.modal
	a.modal = nil
	m.pick(1) // Help
	if a.pager == nil || !a.pager.help {
		t.Fatal("Help button should open the help page")
	}
	checkFrame(t, a, "help")
	if !strings.Contains(strings.Join(a.pager.lines, "\n"), "location ^~ /api/") {
		t.Fatal("help should include the /api/ example")
	}
	a.onKey("esc")
	a.onKey("?")
	if a.pager == nil || !a.pager.help {
		t.Fatal("? should open help from the lists")
	}
}

func openFormForNoFatal(a *App, domain string) {
	a.section, a.focus = secSites, focusContent
	a.siteCur = siteIdx(a, domain)
	a.onKey("enter")
}

func TestSiteTypeSwitch(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "ai-for-dummies.info") // static, via a hand-written include of static.conf
	if !a.form.typeEditable || nginx.Types[a.form.typ] != "static" {
		t.Fatalf("a hand-included snippet should be recognised as the type: typ=%d editable=%v", a.form.typ, a.form.typeEditable)
	}
	checkFrame(t, a, "form static")
	key := func(k tea.KeyType) { a.Update(tea.KeyMsg{Type: k}) }
	for i := 0; i < 4; i++ { // domain -> docroot -> Static -> Drupal -> Laravel
		key(tea.KeyDown)
	}
	key(tea.KeySpace)
	if v := ansiStrip(a.View()); !strings.Contains(v, "Will create /etc/nginx/snippets/laravel.conf") && !strings.Contains(v, "public/ directory") {
		t.Fatalf("selecting Laravel should show the docroot warning or the snippet note:\n%s", v)
	}
	checkFrame(t, a, "form laravel")
	key(tea.KeyCtrlS)
	if a.pager == nil {
		t.Fatalf("expected a review (note %q, modal %+v)", a.toast, a.modal)
	}
	review := strings.Join(a.pager.lines, "\n")
	for _, want := range []string{"tsa:begin type", "include /etc/nginx/snippets/laravel.conf;", "-    include /etc/nginx/snippets/static.conf;", "Create the snippet /etc/nginx/snippets/laravel.conf", "# New file: /etc/nginx/snippets/laravel.conf", "$realpath_root"} {
		if !strings.Contains(review, want) {
			t.Fatalf("review missing %q:\n%s", want, review)
		}
	}
	drive(a, a.onKey("enter"))
	if a.status["site:ai-for-dummies.info"].kind != statOK {
		t.Fatalf("save failed: %+v", a.status["site:ai-for-dummies.info"])
	}
	if !a.src.FileExists(nginx.SnippetPath("laravel")) {
		t.Fatal("the created snippet should now exist (demo)")
	}
	openFormFor(t, a, "ai-for-dummies.info")
	if nginx.Types[a.form.typ] != "laravel" || a.form.info.Type != "laravel" {
		t.Fatalf("reopened form should show the managed Laravel type: typ=%d info=%+v", a.form.typ, a.form.info)
	}
	// choosing back a type whose snippet already exists needs no snippet creation
	for i := 0; i < 2; i++ {
		key(tea.KeyDown)
	}
	key(tea.KeyDown) // Static
	key(tea.KeySpace)
	key(tea.KeyCtrlS)
	if a.pager == nil || strings.Contains(strings.Join(a.pager.lines, "\n"), "Create the snippet") {
		t.Fatal("static.conf exists; no snippet creation expected")
	}
}

func TestDrupalIncludeIsRecognised(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "mementopoodles.ca")
	if nginx.Types[a.form.typ] != "drupal" || a.form.info.HandType != "drupal" {
		t.Fatalf("hand-written drupal include not recognised: %+v", a.form.info)
	}
	// saving with the type untouched must not rewrite the include into a fence
	a.form.pUpload.SetValue("8")
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.pager == nil || strings.Contains(strings.Join(a.pager.lines, "\n"), "tsa:begin type") {
		t.Fatalf("an untouched hand-written include must stay as it is (note %q)", a.toast)
	}
}

func TestCustomRoutingIsNotSwitchable(t *testing.T) {
	for _, d := range []string{"peter-epp.dev", "misc.peter-epp.dev"} {
		a := loadedApp(t)
		openFormFor(t, a, d)
		if a.form.typeEditable || !a.form.info.Custom {
			t.Fatalf("%s: hand-written routing must not be switchable: %+v", d, a.form.info)
		}
		for _, s := range a.form.order {
			if s >= stopType0 && s <= stopType4 {
				t.Fatalf("%s: no type stops expected", d)
			}
		}
		v := ansiStrip(a.View())
		if !strings.Contains(v, "hand-written routing") || !strings.Contains(v, "Remove it in the editor") {
			t.Fatalf("%s: the form should explain what Custom means and how to convert:\n%s", d, v)
		}
	}
}

func ansiStrip(s string) string { return ansi.Strip(s) }

func TestEditorKeepsTextOnFailedSave(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.onKey("v")
	a.onKey("e")
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("# note")})
	want := a.editor.ta.Value()

	// what the failed job reports: nginx -t cites the real file and line
	a.editor.fail([]string{"Wrote x", "nginx: [emerg] unknown directive \"foo\" in /etc/nginx/vhosts.d/x.conf:7", "nginx -t failed"})
	e := a.editor
	if e.errLine != 7 || !strings.Contains(e.errMsg, "unknown directive") {
		t.Fatalf("error not parsed: %d %q", e.errLine, e.errMsg)
	}
	if e.ta.Line() != 6 || e.ta.Value() != want {
		t.Fatalf("cursor line %d / text changed", e.ta.Line())
	}
	checkFrame(t, a, "editor error")
	if v := a.View(); !strings.Contains(v, "unknown directive") || !strings.Contains(v, "ctrl+s review") {
		t.Error("error should be shown in the editor")
	}
	flagged := a.editor.errRow // a wrapped header line above can push line 7 down a screen row
	if flagged < 6 || flagged != a.editor.screenRow(6) || strings.Contains(a.View(), errMark) {
		t.Errorf("line 7 should be flagged and the tag stripped (errRow %d)", a.editor.errRow)
	}
	a.onKey("down") // the flag stays on its row when the cursor moves off
	if a.editor.errRow != flagged || a.editor.errLine != 7 {
		t.Error("flag must not follow the cursor")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if a.editor.errRow != -1 {
		t.Error("flag should clear once edited")
	}
	if a.editor.errMsg != "" {
		t.Error("editing should clear the error flag")
	}
}

func TestEditorApplyLifecycle(t *testing.T) {
	for _, fail := range []bool{true, false} {
		a := loadedApp(t)
		a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
		a.section, a.focus = secSites, focusContent
		a.onKey("v")
		a.onKey("e")
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("# note")})
		a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
		a.onKey("enter") // Apply (first button)
		if a.job == nil {
			t.Skip("jobs can't run in this harness")
		}
		if a.editor == nil {
			t.Fatal("editor must stay open while the save runs")
		}
		a.job.lines = append(a.job.lines, "nginx: [emerg] bad in /etc/nginx/vhosts.d/x.conf:3")
		if fail {
			a.onJob(sys.Event{Done: true, Err: errors.New("exit 1")})
			if a.editor == nil || a.editor.errLine != 3 {
				t.Fatal("failed save must keep the editor and flag the line")
			}
		} else {
			a.onJob(sys.Event{Done: true})
			if a.editor != nil {
				t.Fatal("successful save should close the editor")
			}
		}
	}
}

func TestEditorFlagsDirectiveStart(t *testing.T) {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	a.section, a.focus = secSites, focusContent
	a.onKey("v")
	a.onKey("e")
	a.editor.ta.SetValue("server {\n    foobar\n    add_header x y;\n}\n")
	// nginx cites the line where the directive ends (3), but the typo is on line 2
	a.editor.fail([]string{`nginx: [emerg] unknown directive "foobar" in /etc/nginx/vhosts.d/x.conf:3`})
	if a.editor.errLine != 2 || a.editor.ta.Line() != 1 {
		t.Fatalf("want line 2 flagged, got %d (cursor %d)", a.editor.errLine, a.editor.ta.Line())
	}
}

func TestSuccessMarkerFades(t *testing.T) {
	a := loadedApp(t)
	a.status["site:peter-epp.dev"] = rowStat{statOK, "Saved", a.tick}
	for i := 0; i < okFade-1; i++ {
		a.Update(tickMsg{})
	}
	if a.status["site:peter-epp.dev"].kind != statOK {
		t.Fatal("marker should still be showing just before it fades")
	}
	a.Update(tickMsg{})
	if _, ok := a.status["site:peter-epp.dev"]; ok {
		t.Fatal("success marker should fade after a few seconds")
	}
}

func TestFormTabs(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "peter-epp.dev")
	alt := func(n string) { a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(n), Alt: true}) }
	view := func() string { return ansiStrip(a.formView()) }
	site := view()
	for _, want := range []string{"Site", "PHP", "Certificate", "Domain", "Docroot", "Canonical host"} {
		if !strings.Contains(site, want) {
			t.Errorf("site tab missing %q:\n%s", want, site)
		}
	}
	if strings.Contains(site, "Max upload size") {
		t.Error("the upload size lives on the PHP tab now")
	}
	alt("2")
	php := view()
	for _, want := range []string{"Max upload size", "Max input size", "Memory limit", "Max execution time", "Max input vars", "PHP_VALUE $site_php_value"} {
		if !strings.Contains(php, want) {
			t.Errorf("php tab missing %q:\n%s", want, php)
		}
	}
	if os.Getenv("TSA_SHOW") != "" {
		t.Log("\n" + site + "\n" + php)
	}
	alt("3")
	if cert := view(); !strings.Contains(cert, "expires") && !strings.Contains(cert, "No certificate") {
		t.Errorf("certificate tab shows no certificate info:\n%s", cert)
	}
	// the dialog keeps its height whichever tab is showing
	h := func(tab string) int { alt(tab); return strings.Count(a.formView(), "\n") }
	if h1, h2, h3 := h("1"), h("2"), h("3"); h1 != h2 || h2 != h3 {
		t.Errorf("tab heights differ: %d %d %d", h1, h2, h3)
	}
	// the tab bar takes left/right, and down enters the tab
	a.form.setTab(0)
	a.Update(tea.KeyMsg{Type: tea.KeyRight})
	if a.form.tab != 1 {
		t.Errorf("right on the tab bar should switch tab, tab=%d", a.form.tab)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyDown})
	if a.form.cur() != stopPHPUpload {
		t.Errorf("down from the tab bar should enter the tab, at %v", a.form.cur())
	}
	// a static site has no PHP settings
	a.form = nil
	openFormFor(t, a, "misc.peter-epp.dev")
	alt("2")
	if v := view(); !strings.Contains(v, "doesn't run PHP") || strings.Contains(v, "Max upload size") {
		t.Errorf("static site's PHP tab:\n%s", v)
	}
	checkFrame(t, a, "php tab static")
}

func TestPHPFormPlaceholdersAndSnippetEdit(t *testing.T) {
	a := loadedApp(t)
	// the shared drupal snippet doesn't pass the settings on yet
	bare := "location ~ \\.php$ {\n    include fastcgi_params;\n    fastcgi_pass unix:/run/php-fpm/www.sock;\n}\n"
	read := a.src.ReadFile
	a.src.ReadFile = func(p string) (string, error) {
		if p == nginx.SnippetPath("drupal") {
			return bare, nil
		}
		return read(p)
	}
	openFormFor(t, a, "mementopoodles.ca")
	f := a.form
	if f.pUpload.Placeholder != "64" || f.pPost.Placeholder != "72" || f.pMem.Placeholder != "256" || f.pExec.Placeholder != "30" {
		t.Errorf("placeholders should be the php.ini values: %q %q %q %q", f.pUpload.Placeholder, f.pPost.Placeholder, f.pMem.Placeholder, f.pExec.Placeholder)
	}
	if strings.Contains(ansiStrip(a.formView()), "1 MB") {
		t.Error("no note about nginx's body limit on the form")
	}
	plan, err := a.formPlan()
	if err != nil || plan.EditPath != nginx.SnippetPath("drupal") || !strings.Contains(plan.EditBody, "PHP_VALUE $site_php_value;") || !plan.Changed {
		t.Fatalf("the snippet should get the line when every including vhost has the fence: %+v %v", plan, err)
	}
	// lechiencollars.ca includes the same snippet: without its fence the snippet must wait
	r := a.rows[siteIdx(a, "lechiencollars.ca")]
	c, _ := a.src.ReadConfig(r.File)
	i, j := strings.Index(c, "    # tsa:begin php"), strings.Index(c, "    # tsa:end php\n")
	if i < 0 || j < 0 {
		t.Fatal("demo config should have a php fence")
	}
	a.src.WriteConfig(r.File, r.File, c[:i]+c[j+len("    # tsa:end php\n"):])
	f.planOK = false
	plan, _ = a.formPlan()
	if plan.EditPath != "" || !strings.Contains(plan.EditDeferred, "lechiencollars.ca") {
		t.Fatalf("the snippet edit must wait for lechiencollars.ca: %+v", plan)
	}
}
