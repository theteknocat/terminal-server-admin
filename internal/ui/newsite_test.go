package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func typeInto(a *App, s string) {
	for _, r := range s {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func openNew(t *testing.T) *App {
	a := loadedApp(t)
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 44})
	a.section, a.focus = secSites, focusContent
	a.onKey("n")
	if a.ns == nil {
		t.Fatal("n should open the new-site dialog")
	}
	checkFrame(t, a, "new site")
	return a
}

func TestNewSiteFlow(t *testing.T) {
	a := openNew(t)
	typeInto(a, "fresh-site.dev")
	if a.ns.root() != "/var/www/vhosts/fresh-site.dev" || !a.ns.www() {
		t.Fatalf("default docroot / www wrong: %q www=%v", a.ns.root(), a.ns.www())
	}
	checkFrame(t, a, "new site typed")
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.pager == nil || !a.pager.diff {
		t.Fatalf("expected the review (msg %q, modal %+v)", a.ns.msg, a.modal)
	}
	text := strings.Join(a.pager.lines, "\n")
	for _, want := range []string{"New file: /etc/nginx/vhosts.d/fresh-site.dev.conf", "server_name fresh-site.dev www.fresh-site.dev;", "tsa:begin type", "Create the webroot"} {
		if !strings.Contains(text, want) {
			t.Fatalf("review missing %q:\n%s", want, text)
		}
	}
	checkFrame(t, a, "new site review")
	drive(a, a.onKey("enter")) // Create
	if a.ns != nil || a.status["site:fresh-site.dev"].kind != statOK {
		t.Fatalf("create failed: ns=%v status=%+v", a.ns != nil, a.status["site:fresh-site.dev"])
	}
	if siteIdx(a, "fresh-site.dev") < 0 {
		t.Fatal("the new site should appear in the list")
	}
	// the new site opens in the settings form like any other, with nothing to save
	openFormFor(t, a, "fresh-site.dev")
	if !a.nothingToSave() || a.form.info.Type != "static" || a.form.info.Canonical != "apex" {
		t.Fatalf("a freshly created site should have nothing to save: %+v", a.form.info)
	}
}

func TestNewSiteChecks(t *testing.T) {
	a := openNew(t)
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.pager != nil || a.ns.msg == "" {
		t.Fatal("an empty domain must be refused with a message")
	}
	typeInto(a, "peter-epp.dev") // already exists
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.pager != nil || !strings.Contains(a.ns.msg, "already") {
		t.Fatalf("an existing site must be refused: %q", a.ns.msg)
	}
	a2 := openNew(t)
	typeInto(a2, "app.example.org") // subdomain: no www, canonical hidden
	if a2.ns.www() {
		t.Fatal("a subdomain has no www")
	}
	for i := 0; i < 40 && a2.ns.cur() != stopButtons; i++ {
		a2.Update(tea.KeyMsg{Type: tea.KeyDown})
		if c := a2.ns.cur(); c == stopCanon0 || c == stopCanon1 || c == stopCanon2 {
			t.Fatal("focus must skip the canonical radios for a subdomain")
		}
	}
	a3 := openNew(t)
	typeInto(a3, "bad-dns.dev") // demo: names containing "bad" fail DNS -> warning first
	a3.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a3.modal == nil || a3.pager != nil {
		t.Fatalf("a DNS warning should come before the review (msg %q)", a3.ns.msg)
	}
	// relative docroots are anchored under /var/www/vhosts; esc asks before discarding typed input
	a4 := openNew(t)
	typeInto(a4, "x-y.dev")
	a4.ns.docroot.SetValue("mysite")
	if a4.ns.root() != "/var/www/vhosts/mysite" {
		t.Fatalf("relative docroot not anchored: %q", a4.ns.root())
	}
	a4.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a4.ns == nil || a4.modal == nil {
		t.Fatal("esc with input must ask first")
	}
}

// Renaming a subdomain (a single name) used to panic in the review; it must work end to end.
func TestRenameSubdomain(t *testing.T) {
	a := loadedApp(t)
	openFormFor(t, a, "misc.peter-epp.dev")
	a.form.domain.SetValue("renamed.peter-epp.dev")
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if a.modal != nil { // DNS/leftover warnings: continue
		a.modalKey("enter")
		a.modal.pick(0)
	}
	if a.pager == nil {
		t.Fatalf("expected the review (msg %q, modal %+v)", a.form.msg, a.modal)
	}
	text := strings.Join(a.pager.lines, "\n")
	if !strings.Contains(text, "renamed.peter-epp.dev") || strings.Contains(text, "www.renamed") {
		t.Fatalf("review should name only the subdomain:\n%s", text)
	}
	drive(a, a.onKey("enter")) // Apply
	if siteIdx(a, "renamed.peter-epp.dev") < 0 {
		t.Fatal("renamed subdomain missing from the list")
	}
}
