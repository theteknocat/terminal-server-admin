package ui

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tsa/internal/certs"
	"tsa/internal/nginx"

	"tsa/internal/shq"
)

type stop int

const (
	stopDomain stop = iota
	stopDocroot
	stopType0 // first of len(nginx.Types) consecutive type stops
	stopType1
	stopType2
	stopType3
	stopType4
	stopCanon0 // serve both
	stopCanon1 // canonical = bare name
	stopCanon2 // canonical = www
	stopRenew
	stopButtons
	stopTabs
	stopPHPUpload
	stopPHPPost
	stopPHPMem
	stopPHPExec
	stopPHPVars
	stopPHPFiles
)

// The settings form is a tabbed dialog.
const (
	tabSite = iota
	tabPHP
	tabCert
)

var tabNames = []string{"Site", "PHP", "Certificate"}

var formButtons = []string{"Review & save", "Edit manually", "Cancel"}

type formState struct {
	domain, docroot string
	php             nginx.PHPValues // Post is "" while the input size follows the upload size
	canon, typ      int             // typ: index into nginx.Types, -1 = none
	renew           bool
}

// form is the per-site settings dialog. www.<domain> is always served; the rest is edited here and written
// through nginx.BuildPlan (managed blocks + a few well-known directives, never the rest of the file).
type form struct {
	msg                  string // shown inside the form (the footer toast is hidden behind it)
	row                  row
	orig                 string
	info                 nginx.Info
	domain, docroot      textinput.Model
	docFixed             bool            // the docroot is under /var/www/vhosts: only the part after it is typed
	pUpload, pPost, pMem textinput.Model // PHP tab: MB, MB, MB
	pExec, pVars, pFiles textinput.Model // seconds, count
	postManual           bool            // the input size was typed over; otherwise it follows the upload size
	plan                 nginx.Plan      // cache for formPlan
	planErr              error
	planKey              formState
	planOK               bool
	tab                  int
	canon                int
	typ                  int  // index into nginx.Types, -1 = none
	typeEditable         bool // false for proxy sites and for hand-written routing ("Custom")
	renew                bool
	cert                 *certs.Cert
	due                  bool
	order                []stop
	focus, btn           int
	init0                formState
	waiting              bool // a save is waiting for the certificate list
}

func (f *form) initType() int { return f.init0.typ }

func canonMode(i int) string { return []string{"both", "apex", "www"}[i] }

func normDomain(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "www."), ".")
	return s
}

// boxW is the inner width of the domain and docroot fields: they end at the same column whatever fixed prefix shows.
const boxW = 52

// fieldBox draws an input; a fixed prefix (www., /var/www/vhosts/) shows faint in front and the input takes the rest.
func fieldBox(m *textinput.Model, prefix string) string {
	m.SetWidth(boxW - len(prefix))
	return "[" + fg(cFaint).Render(prefix) + pad(m.View(), m.Width()) + "]"
}

func normRoot(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 {
		s = strings.TrimRight(s, "/")
	}
	return s
}

// underVhosts joins what was typed after the fixed /var/www/vhosts/ prefix into a full path ("" if nothing was typed).
// A pasted full path is accepted too.
func underVhosts(rel string) string {
	rel = strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rel), vhostsRoot)), "/")
	if rel == "" {
		return ""
	}
	return vhostsRoot + "/" + rel
}

func (f *form) docPrefix() string {
	if f.docFixed {
		return vhostsRoot + "/"
	}
	return ""
}

// fullRoot is the docroot as currently typed, as a full path.
func (f *form) fullRoot() string {
	if f.docFixed {
		return underVhosts(f.docroot.Value())
	}
	return normRoot(f.docroot.Value())
}

// www reports whether the domain as currently typed also serves www.<domain>.
func (f *form) www() bool { return nginx.WantWWW(f.info, normDomain(f.domain.Value())) }

// step moves focus by d, skipping the canonical radios for a domain with no www.
// btw is the first usable button: Review & save is skipped while it is disabled.
func btw(a *App) int {
	if a.nothingToSave() {
		return 1
	}
	return 0
}

func (f *form) step(a *App, d int) {
	for n := f.focus + d; n >= 0 && n < len(f.order); n += d {
		if c := f.order[n]; !f.www() && (c == stopCanon0 || c == stopCanon1 || c == stopCanon2) {
			continue
		}
		f.focus = n
		break
	}
	f.syncFocus()
	if f.cur() == stopButtons && f.btn == 0 && a.nothingToSave() {
		f.btn = 1 // skip the disabled Review & save
	}
}

func (f *form) cur() stop { return f.order[f.focus] }

// phpSite reports whether the site runs PHP with the type as currently chosen.
func (f *form) phpSite() bool {
	if f.typ >= 0 && f.typeEditable {
		return nginx.PHPType(nginx.Types[f.typ])
	}
	return nginx.PHPType(f.info.Type) || nginx.PHPType(f.info.HandType) || f.info.HasFastcgi
}

// buildOrder lists the focus stops of the current tab: the tab bar first, the buttons last.
func (f *form) buildOrder() {
	f.order = []stop{stopTabs}
	switch f.tab {
	case tabSite:
		f.order = append(f.order, stopDomain)
		if f.info.Docroot != "" {
			f.order = append(f.order, stopDocroot)
		}
		if f.typeEditable {
			for i := range nginx.Types {
				f.order = append(f.order, stop(int(stopType0)+i))
			}
		}
		f.order = append(f.order, stopCanon0, stopCanon1, stopCanon2)
	case tabPHP:
		if f.phpSite() {
			f.order = append(f.order, stopPHPUpload, stopPHPPost, stopPHPMem, stopPHPExec, stopPHPVars, stopPHPFiles)
		}
	case tabCert:
		if f.due {
			f.order = append(f.order, stopRenew)
		}
	}
	f.order = append(f.order, stopButtons)
}

// setTab switches tab, leaving focus on the tab bar.
func (f *form) setTab(t int) {
	f.tab = (t + len(tabNames)) % len(tabNames)
	f.buildOrder()
	f.focus = 0
	f.syncFocus()
}

// syncPost makes the input size follow the upload size unless it was typed over.
func (f *form) syncPost() {
	if !f.postManual {
		f.pPost.SetValue(nginx.AutoPost(strings.TrimSpace(f.pUpload.Value())))
	}
}

func (f *form) phpInputs() map[stop]*textinput.Model {
	return map[stop]*textinput.Model{stopPHPUpload: &f.pUpload, stopPHPPost: &f.pPost, stopPHPMem: &f.pMem, stopPHPExec: &f.pExec, stopPHPVars: &f.pVars, stopPHPFiles: &f.pFiles}
}

func (f *form) state() formState {
	v := nginx.PHPValues{Upload: strings.TrimSpace(f.pUpload.Value()), Memory: strings.TrimSpace(f.pMem.Value()), Exec: strings.TrimSpace(f.pExec.Value()), Vars: strings.TrimSpace(f.pVars.Value()), Files: strings.TrimSpace(f.pFiles.Value())}
	if f.postManual {
		v.Post = strings.TrimSpace(f.pPost.Value())
	}
	return formState{normDomain(f.domain.Value()), f.fullRoot(), v, f.canon, f.typ, f.renew}
}

func (f *form) dirty() bool { return f.state() != f.init0 }

// settings converts the form into nginx.Settings; unchanged domain/docroot are left empty.
func (f *form) settings() nginx.Settings {
	st := f.state()
	s := nginx.Settings{Domain: st.domain, Docroot: st.docroot, Logs: true}
	if f.phpSite() {
		v := st.php
		s.PHP = &v
	} else {
		s.MaxUpload = f.info.MaxUpload // not a PHP site: nginx's own limit stays as it is
	}
	if f.www() && st.canon != f.init0.canon {
		s.Canonical = canonMode(st.canon)
	}
	if s.Domain == f.info.Apex {
		s.Domain = ""
	}
	if s.Docroot == f.info.Docroot {
		s.Docroot = ""
	}
	if f.typeEditable && st.typ >= 0 && st.typ != f.init0.typ {
		s.Type = nginx.Types[st.typ]
	}
	return s
}

// styleInput gives a text input the theme's colours and a cursor that doesn't blink.
func styleInput(ti *textinput.Model) {
	s := ti.Styles()
	st := textinput.StyleState{Text: fg(cText), Placeholder: fg(cMute), Prompt: fg(cText), Suggestion: fg(cMute)}
	s.Focused, s.Blurred = st, st
	s.Cursor.Blink = false
	ti.SetStyles(s)
}

func newInput(val string, width, limit int) textinput.Model {
	ti := textinput.New()
	ti.Prompt, ti.CharLimit = "", limit
	ti.SetWidth(width)
	styleInput(&ti)
	ti.SetValue(val)
	return ti
}

// problem explains why a file can't be handled by the form, with a way forward.
func (a *App) problem(r row, title, detail string) {
	body := []string{r.Domain, ""}
	body = append(body, wrap(detail, 62)...)
	body = append(body, "", "Custom config belongs outside the tsa fences.")
	a.modal = &modal{title: title, danger: true, buttons: []string{"Open editor", "Help", "Close"}, sel: 0, body: body,
		pick: func(i int) tea.Cmd {
			switch i {
			case 0:
				a.siteCur = siteIndex(a.rows, r.Domain, a.siteCur)
				return a.startEditor()
			case 1:
				a.openHelp()
			}
			return nil
		}}
}

func siteIndex(rows []row, domain string, def int) int {
	for i, r := range rows {
		if r.Domain == domain {
			return i
		}
	}
	return def
}

func (a *App) openForm() tea.Cmd {
	if len(a.rows) == 0 {
		return nil
	}
	r := a.rows[a.siteCur]
	orig, err := a.src.ReadConfig(r.File)
	if err != nil {
		a.alert("Can't open "+nginx.Base(r.File), err.Error())
		return nil
	}
	info := nginx.ParseSettings(orig)
	switch {
	case !info.HasTLS:
		a.problem(r, "No HTTPS server block", "This file has no server block listening on 443, so the form can't manage it.")
		return nil
	case info.MarkerErr != "":
		a.problem(r, "Managed blocks need attention", info.MarkerErr)
		return nil
	}
	if err := nginx.Guard(info); err != nil {
		a.problem(r, "Hand-managed file", err.Error())
		return nil
	}
	f := &form{row: r, orig: orig, info: info}
	switch info.Canonical {
	case "apex":
		f.canon = 1
	case "www":
		f.canon = 2
	}
	f.typ = -1
	cur := info.Type
	if cur == "" {
		cur = info.HandType
	}
	for i, t := range nginx.Types {
		if t == cur {
			f.typ = i
		}
	}
	f.typeEditable = info.Docroot != "" && !info.Custom
	f.domain = newInput(info.Apex, 40, 100)
	f.docFixed = strings.HasPrefix(info.Docroot, vhostsRoot+"/")
	f.docroot = newInput(strings.TrimPrefix(info.Docroot, vhostsRoot+"/"), 52, 200)
	if f.docFixed {
		f.docroot.SetWidth(36)
	}
	php := info.PHP
	if !info.PHPFence { // an earlier limit (fenced or by hand) was nginx's only: that is the input size now
		if lim := info.MaxUpload + info.HandUpload; lim != "" {
			php.Post = nginx.SizeToMB(lim)
		}
	}
	f.postManual = php.Post != "" && php.Post != nginx.AutoPost(php.Upload)
	for _, in := range []struct {
		m   *textinput.Model
		val string
	}{{&f.pUpload, php.Upload}, {&f.pPost, php.Post}, {&f.pMem, php.Memory}, {&f.pExec, php.Exec}, {&f.pVars, php.Vars}, {&f.pFiles, php.Files}} {
		*in.m = newInput(in.val, 8, 7)
	}
	ini := a.phpIni()
	for m, raw := range map[*textinput.Model]string{&f.pUpload: ini.Upload, &f.pPost: ini.Post, &f.pMem: ini.Memory, &f.pExec: ini.Exec, &f.pVars: ini.Vars, &f.pFiles: ini.Files} {
		m.Placeholder = raw
		if mb := nginx.SizeToMB(raw); mb != "" && m != &f.pExec && m != &f.pVars && m != &f.pFiles {
			m.Placeholder = mb
		}
	}
	if !f.postManual {
		f.syncPost()
	}
	cn := info.CertName
	if cn == "" {
		cn = r.CertName
	}
	for i := range a.certs {
		if a.certs[i].Name == cn {
			f.cert = &a.certs[i]
		}
	}
	f.due = f.cert != nil && f.cert.Days < 30 && r.Enabled
	f.renew = f.due
	f.buildOrder()
	f.focus = 1 // the domain; the tab bar is stop 0
	f.init0 = f.state()
	a.form = f
	f.syncFocus()
	return nil
}

func (f *form) syncFocus() {
	f.domain.Blur()
	f.docroot.Blur()
	for _, in := range f.phpInputs() {
		in.Blur()
	}
	switch c := f.cur(); c {
	case stopDomain:
		f.domain.Focus()
	case stopDocroot:
		f.docroot.Focus()
	default:
		if in, ok := f.phpInputs()[c]; ok {
			in.Focus()
		}
	}
}

func (a *App) closeForm(confirm bool) {
	if confirm && a.form.dirty() {
		a.askDiscardForm(func() tea.Cmd { return nil })
		return
	}
	a.form = nil
}

// editManually swaps the form for the editor, asking first if that would lose changes.
func (a *App) editManually() tea.Cmd {
	open := func() tea.Cmd {
		a.form = nil
		return a.startEditor()
	}
	if a.form.dirty() {
		a.askDiscardForm(open)
		return nil
	}
	return open()
}

// askDiscardForm drops the form's unsaved changes only on "Discard", then runs next.
func (a *App) askDiscardForm(next func() tea.Cmd) {
	a.modal = &modal{title: "Discard changes?", danger: true, buttons: []string{"Keep editing", "Discard"},
		body: []string{a.form.row.Domain, "", "You have unsaved changes."},
		pick: func(i int) tea.Cmd {
			if i != 1 {
				return nil
			}
			a.form = nil
			return next()
		}}
}

func (a *App) formKey(msg tea.KeyPressMsg) tea.Cmd {
	f := a.form
	k := keyName(msg)
	f.msg, f.waiting = "", false                                                                                                 // any key calls off a save that is waiting for the certificate list
	if i := accessKey(k, formButtons, f.cur() == stopButtons, func(i int) bool { return i == 0 && a.nothingToSave() }); i >= 0 { // a button's letter
		switch i {
		case 0:
			return a.formSave()
		case 1:
			return a.editManually()
		}
		a.closeForm(true)
		return nil
	}
	switch k {
	case "esc":
		a.closeForm(true)
		return nil
	case "ctrl+s":
		return a.formSave()
	case "down", "tab":
		f.step(a, 1)
		return nil
	case "up", "shift+tab":
		f.step(a, -1)
		return nil
	case "alt+1", "alt+2", "alt+3":
		f.setTab(int(k[len(k)-1] - '1'))
		return nil
	}
	c := f.cur()
	switch c {
	case stopTabs:
		switch k {
		case "left", "h":
			f.setTab(f.tab - 1)
		case "right", "l":
			f.setTab(f.tab + 1)
		case "enter":
			f.step(a, 1)
		}
		return nil
	case stopDomain, stopDocroot, stopPHPUpload, stopPHPPost, stopPHPMem, stopPHPExec, stopPHPVars, stopPHPFiles:
		if k == "enter" {
			f.step(a, 1)
			return nil
		}
		in := f.phpInputs()[c]
		if in == nil {
			in = map[stop]*textinput.Model{stopDomain: &f.domain, stopDocroot: &f.docroot}[c]
		} else if msg.Text != "" && strings.Trim(msg.Text, "0123456789") != "" {
			return nil // numbers only
		}
		var cmd tea.Cmd
		*in, cmd = in.Update(forInput(msg))
		switch c {
		case stopPHPUpload:
			f.syncPost()
		case stopPHPPost:
			v := strings.TrimSpace(f.pPost.Value())
			f.postManual = v != "" && v != nginx.AutoPost(strings.TrimSpace(f.pUpload.Value()))
			if v == "" {
				f.syncPost() // clearing it goes back to automatic
			}
		}
		return cmd
	case stopCanon0, stopCanon1, stopCanon2:
		if k == "space" || k == "enter" {
			f.canon = int(c - stopCanon0)
		}
	case stopType0, stopType1, stopType2, stopType3, stopType4:
		if k == "space" || k == "enter" {
			f.typ = int(c - stopType0)
		}
	case stopRenew:
		if k == "space" || k == "enter" {
			f.renew = !f.renew
		}
	case stopButtons:
		switch k {
		case "left", "h":
			f.btn = max(btw(a), f.btn-1)
		case "right", "l":
			f.btn = min(len(formButtons)-1, f.btn+1)
		case "enter", "space":
			switch f.btn {
			case 0:
				return a.formSave()
			case 1:
				return a.editManually()
			default:
				a.closeForm(true)
			}
		}
	}
	return nil
}

func (a *App) certLookup(name string) []string {
	for i := range a.certs {
		if a.certs[i].Name == name {
			return a.certs[i].Domains
		}
	}
	return nil
}

// nothingToSave: the form is valid but would change nothing (no config change, no pending renewal).
func (a *App) nothingToSave() bool {
	f := a.form
	plan, err := a.formPlan()
	return err == nil && !plan.Changed && !(f.renew && f.due)
}

// formPlan is cached per form state: building it reads other files (snippets, the other vhosts).
func (a *App) formPlan() (nginx.Plan, error) {
	f := a.form
	if st := f.state(); !f.planOK || f.planKey != st {
		p, err := nginx.BuildPlan(f.orig, f.row.File, f.settings(), a.certLookup, a.src.FileExists)
		if err == nil {
			a.phpExtras(f, &p)
		}
		f.plan, f.planErr, f.planKey, f.planOK = p, err, st, true
	}
	return f.plan, f.planErr
}

// formSave saves the form, first waiting for the certificate list if it is still loading (or retrying a failed load):
// without it every certificate looks missing.
func (a *App) formSave() tea.Cmd {
	f := a.form
	f.msg = ""
	if !a.canWrite() {
		f.msg = "Writes are disabled in --dry-run / fixture mode"
		return nil
	}
	if a.certsReady && a.certsErr == nil {
		return a.saveForm()
	}
	f.waiting, f.msg = true, "Waiting for the certificate list… (any key cancels)"
	if !a.certsReady {
		return nil // already loading
	}
	a.certsReady = false
	return a.loadCerts()
}

// onFormCerts picks up a new certificate list in the open form, and carries on with a save that was waiting for it.
func (a *App) onFormCerts() tea.Cmd {
	f := a.form
	if f == nil {
		return nil
	}
	f.planOK = false
	if !f.waiting || a.modal != nil || a.pager != nil {
		return nil
	}
	f.waiting, f.msg = false, ""
	if a.nothingToSave() {
		f.msg = "Nothing to save" // it only looked like a change while the certificates were unknown
		return nil
	}
	return a.saveForm()
}

func (a *App) saveForm() tea.Cmd {
	f := a.form
	plan, err := a.formPlan()
	if err != nil {
		f.msg = err.Error()
		return nil
	}
	if d := f.settings().Docroot; d != "" && !a.src.DirExists(d) {
		f.msg = "Docroot " + d + " doesn't exist; create it first (files aren't moved by this app)"
		return nil
	}
	if a.nothingToSave() {
		return nil // the Review & save button is shown disabled
	}
	renew := ""
	if f.renew && f.due && !plan.NeedCert {
		renew = f.cert.Name
	}
	if !plan.Changed {
		a.modal = &modal{title: "Renew certificate", buttons: []string{"Renew", "Cancel"},
			body: []string{renew, "", "No config changes. Renews the certificate, then tests the", "nginx config and reloads nginx only if the test passes."},
			pick: func(i int) tea.Cmd {
				if i != 0 {
					return nil
				}
				a.form = nil
				return a.startRenew(renew, false)
			}}
		return nil
	}
	// pre-flight warnings that deserve an explicit "continue anyway"
	var warn []string
	if plan.NeedCert {
		if a.certsErr != nil {
			warn = append(warn, "Couldn't read the certificate list, so this save runs certbot even if the current certificate would do.")
		}
		warn = append(warn, a.src.DNS(plan.Names)...)
	}
	if len(plan.Leftovers) > 0 {
		warn = append(warn, fmt.Sprintf("%d other line(s) still mention the old docroot and are left unchanged:", len(plan.Leftovers)))
		for _, l := range plan.Leftovers {
			warn = append(warn, "   "+trunc(l, 60))
		}
	}
	if len(warn) == 0 {
		return a.openReview(plan, renew)
	}
	body := []string{"Check before continuing", ""}
	for _, w := range warn {
		body = append(body, wrap(w, 64)...)
	}
	a.modal = &modal{title: "Warnings", danger: true, sel: 1, buttons: []string{"Continue anyway", "Back"}, body: body,
		pick: func(i int) tea.Cmd {
			if i == 0 {
				return a.openReview(plan, renew)
			}
			return nil
		}}
	return nil
}

// writeTemp writes content to a new temp file. These files get copied over real config, so a short write is an error
// and leaves no file behind.
func writeTemp(content string) (string, error) {
	f, err := os.CreateTemp("", "tsa-*.conf")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// openReview shows what will happen and the config diff; Apply runs the staged save as a job.
func (a *App) openReview(p nginx.Plan, renew string) tea.Cmd {
	f := a.form
	r := f.row
	finTmp, err := writeTemp(p.Final)
	if err != nil {
		a.alert("Error", err.Error())
		return nil
	}
	stgTmp := ""
	if p.NeedCert {
		if stgTmp, err = writeTemp(p.Stage); err != nil {
			os.Remove(finTmp)
			a.alert("Error", err.Error())
			return nil
		}
	}
	snpTmp := ""
	if p.Snippet != "" {
		if snpTmp, err = writeTemp(p.SnippetBody); err != nil {
			os.Remove(finTmp)
			if stgTmp != "" {
				os.Remove(stgTmp)
			}
			a.alert("Error", err.Error())
			return nil
		}
	}
	cleanup := func() {
		for _, f := range []string{finTmp, stgTmp, snpTmp} {
			if f != "" {
				os.Remove(f)
			}
		}
	}
	name := nginx.Base(r.File)
	steps := []string{"Back up " + name + " to " + nginx.BackupDir}
	if p.NeedCert {
		verb := "issue a new certificate"
		if p.Expand {
			verb = "extend certificate " + p.CertName + " to cover"
		}
		steps = append(steps, fmt.Sprintf("Serve the new names over HTTP and reload nginx, then run certbot (dry run first) to %s %s", verb, strings.Join(p.Names, " and ")))
	}
	if p.Snippet != "" {
		steps = append(steps, "Create the snippet "+p.Snippet+" from a template (only because it doesn't exist yet)")
	}
	if p.Renamed {
		steps = append(steps, "Rename "+name+" to "+nginx.Base(p.NewFile))
	}
	if p.DefaultsBody != "" {
		steps = append(steps, "Write "+nginx.DefaultsPath+" so nginx's default request body limit follows php.ini")
	}
	if p.EditPath != "" {
		steps = append(steps, "Add the PHP_VALUE line to the PHP location(s) in "+p.EditPath+" (backup kept)")
	}
	if p.LogsAdded {
		a, e := nginx.LogFiles(newLogDomain(p, f))
		steps = append(steps, "Give the site its own log files, "+a+" and "+e+" (old entries stay in the main logs)")
	}
	for _, m := range p.LogMoves {
		steps = append(steps, "Move "+m.From+" (and its rotated copies) to "+m.To)
	}
	steps = append(steps, "Write the new config, run nginx -t, reload nginx (any failure restores the backup)")
	var lines []string
	lines = append(lines, "# Plan")
	for i, s := range steps {
		lines = append(lines, fmt.Sprintf("#  %d. %s", i+1, s))
	}
	if p.Renamed {
		lines = append(lines, "# The old certificate \""+f.info.CertName+"\" is left in place (remove it later with: certbot delete --cert-name "+f.info.CertName+").")
		if r.Type == "php" {
			lines = append(lines, "# Apps that key settings by domain (e.g. Drupal multisite sites/<domain>) need their own update.")
		}
	}
	lines = append(lines, "")
	if p.Final == f.orig {
		lines = append(lines, "# No changes to the config text.")
	} else {
		lines = append(lines, unifiedDiff(f.orig, p.Final, name)...)
	}
	if p.Snippet != "" {
		lines = append(lines, "", "# New file: "+p.Snippet)
		for _, l := range strings.Split(strings.TrimRight(p.SnippetBody, "\n"), "\n") {
			lines = append(lines, "+"+l)
		}
	}
	if p.DefaultsBody != "" {
		lines = append(lines, "", "# Managed file: "+nginx.DefaultsPath)
		for _, l := range strings.Split(strings.TrimRight(p.DefaultsBody, "\n"), "\n") {
			lines = append(lines, "+"+l)
		}
	}
	if p.EditPath != "" {
		cur, _ := a.src.ReadFile(p.EditPath)
		lines = append(lines, "")
		lines = append(lines, unifiedDiff(cur, p.EditBody, nginx.Base(p.EditPath))...)
	}
	if p.EditDeferred != "" {
		lines = append(lines, "", "# The PHP_VALUE line is NOT added to the shared snippet yet: these sites include it without the php fence,",
			"# so nginx -t would fail for them. Save them from the form first ("+p.EditDeferred+").")
	}

	script := nginx.SaveScript(p, finTmp, stgTmp, snpTmp, nginx.BackupDir)
	if renew != "" {
		script += "certbot renew --no-random-sleep-on-renew --cert-name " + shq.Quote(renew) + " && nginx -t && systemctl reload nginx\n"
	}
	oldKey, newDomain := "site:"+r.Domain, f.settings().Domain
	if newDomain == "" {
		newDomain = r.Domain
	}
	vals := f.settings()
	a.pager = &pager{title: "Review changes · " + name, lines: lines, diff: true, buttons: []string{"Apply", "Discard"}, cancel: cleanup,
		pick: func(i int) tea.Cmd {
			if i != 0 {
				cleanup()
				return nil
			}
			a.form, a.editor = nil, nil
			return a.run(jobSpec{title: "Save " + name, target: oldKey, progress: true, okMsg: "Saved", cleanup: cleanup, script: script,
				show: "staged save of " + r.File + " (backup, " + strings.Join(stageNames(p), ", ") + ", nginx -t, reload; restores on failure)",
				onOK: func() tea.Cmd {
					if st, ok := a.status[oldKey]; ok && newDomain != r.Domain {
						a.status["site:"+newDomain] = st
						delete(a.status, oldKey)
					}
					a.selectDomain = newDomain
					if a.opts.Demo {
						a.demoApplySave(p, vals, r)
						return nil
					}
					cmds := []tea.Cmd{a.loadVhosts(), a.loadCerts()}
					return tea.Batch(cmds...)
				}})
		}}
	return nil
}

func newLogDomain(p nginx.Plan, f *form) string {
	if d := f.settings().Domain; d != "" {
		return d
	}
	return f.info.Apex
}

func stageNames(p nginx.Plan) []string {
	var s []string
	if p.NeedCert {
		s = append(s, "HTTP stage", "certbot dry run + issue")
	}
	if p.Snippet != "" {
		s = append(s, "create snippet")
	}
	if p.Renamed {
		s = append(s, "rename")
	}
	if len(p.LogMoves) > 0 {
		s = append(s, "move logs")
	}
	return append(s, "write")
}

// demoApplySave mirrors a successful save in the fake data (the real app re-reads the server instead).
func (a *App) demoApplySave(p nginx.Plan, v nginx.Settings, old row) {
	i := siteIndex(a.rows, old.Domain, -1)
	if i < 0 {
		return
	}
	r := &a.rows[i]
	apex := p.Names[0]
	r.Domain, r.Names, r.File, r.CertName = apex, p.Names, p.NewFile, p.CertName
	if v.Docroot != "" {
		r.Webroot, r.rootOK = v.Docroot, true
	}
	if p.NeedCert {
		r.days = 89
		c := certs.Cert{Name: p.CertName, Domains: p.Names, KeyType: "ECDSA", Valid: true, Days: 89, Expiry: time.Now().AddDate(0, 0, 89).Format("2006-01-02")}
		replaced := false
		for j := range a.certs {
			if a.certs[j].Name == p.CertName {
				a.certs[j], replaced = c, true
			}
		}
		if !replaced {
			a.certs = append(a.certs, c)
			sort.Slice(a.certs, func(x, y int) bool { return a.certs[x].Name < a.certs[y].Name })
		}
	}
	if a.src.WriteConfig != nil {
		a.src.WriteConfig(old.File, p.NewFile, p.Final)
		if p.Snippet != "" {
			a.src.WriteConfig("", p.Snippet, p.SnippetBody)
		}
		if p.DefaultsBody != "" {
			a.src.WriteConfig("", nginx.DefaultsPath, p.DefaultsBody)
		}
		if p.EditPath != "" {
			a.src.WriteConfig("", p.EditPath, p.EditBody)
		}
	}
	sort.Slice(a.rows, func(x, y int) bool { return a.rows[x].Domain < a.rows[y].Domain })
	a.siteCur = siteIndex(a.rows, apex, 0)
}

func (a *App) formView() string {
	f := a.form
	w := min(a.w-8, 88)
	iw := w - 4
	st := f.state()
	plan, perr := a.formPlan()
	focused := func(s stop) bool { return f.cur() == s }
	row := func(s stop, text string) string {
		if focused(s) {
			return tag(int(s)) + onBg(fg(cAccent).Render("▌ ")+text, iw, cSelBg)
		}
		return tag(int(s)) + "  " + text
	}
	lbl := func(k, v string) string { return "  " + fg(cFaint).Render(pad(k, 15)) + v }
	head := func(s string) string { return fg(cAccent).Bold(true).Render("  " + s) }
	dom := st.domain
	if dom == "" {
		dom = f.info.Apex
	}

	pre := ""
	if f.www() { // the faint www. shows the site also answers to www.<domain>; subdomains have none
		pre = "www."
	}
	l := []string{"", row(stopDomain, fg(cFaint).Render(pad("Domain", 15))+fieldBox(&f.domain, pre))}
	if st.domain == "" || !validDomain(st.domain) {
		l = append(l, lbl("", fg(cRed).Render("Not a valid domain name.")))
	}
	if f.info.Docroot != "" {
		l = append(l, row(stopDocroot, fg(cFaint).Render(pad("Docroot", 15))+fieldBox(&f.docroot, f.docPrefix())))
		if d := st.docroot; d != f.info.Docroot {
			if !a.src.DirExists(d) {
				l = append(l, lbl("", fg(cRed).Render("⚠ That directory doesn't exist. Files aren't moved by this app.")))
			} else {
				l = append(l, lbl("", fg(cMute).Render("Files aren't moved.")))
			}
		}
	} else {
		l = append(l, lbl("Docroot", fg(cMute).Render("none (this site doesn't serve files from a root)")))
	}
	l = append(l, "", head("Site type"))
	hints := map[string]string{"static": "files from the docroot", "drupal": "snippets/drupal.conf; docroot ends in /web or /docroot", "laravel": "front controller; docroot must end in /public",
		"php": "front controller + php-fpm", "spa-api": "built SPA + a PHP API in ../api/public"}
	switch {
	case f.typeEditable:
		for i, t := range nginx.Types {
			dot := "( )"
			if f.typ == i {
				dot = fg(cAccent).Render("(•)")
			}
			note := hints[t]
			if i == f.initType() && f.info.HandType != "" && f.info.Type == "" {
				note += " (included by hand)"
			}
			l = append(l, row(stop(int(stopType0)+i), dot+" "+pad(nginx.TypeLabels[i], 15)+fg(cMute).Render(note)))
		}
		if st.typ >= 0 && st.typ != f.init0.typ {
			switch {
			case nginx.DocrootWarning(nginx.Types[st.typ], st.docroot) != "":
				l = append(l, "  "+fg(cAmber).Render("⚠ "+nginx.DocrootWarning(nginx.Types[st.typ], st.docroot)))
			case plan.Snippet != "":
				l = append(l, "  "+fg(cAccent).Render("Will create "+plan.Snippet+" from a template (never overwritten later)."))
			}
		}
	case f.info.Custom:
		l = append(l, "  "+fg(cAmber).Render("Custom")+"  "+fg(cMute).Render("hand-written routing (location /, fastcgi or proxy rules)."))
		l = append(l, "  "+fg(cMute).Render("Remove it in the editor (v, then e) to let the form manage the type."))
	default:
		l = append(l, "  "+typeCell(f.row.Type, a.nerd))
	}
	if f.www() {
		l = append(l, "", head("Canonical host"))
	}
	opts := []string{
		"Serve both names (no redirect)",
		fmt.Sprintf("Redirect www.%s → %s (301)", dom, dom),
		fmt.Sprintf("Redirect %s → www.%s (301)", dom, dom),
	}
	for i, o := range opts {
		if !f.www() {
			break
		}
		dot := "( )"
		if f.canon == i {
			dot = fg(cAccent).Render("(•)")
		}
		l = append(l, row(stop(int(stopCanon0)+i), dot+" "+o))
	}
	site := l

	// --- PHP tab ---
	in := func(m textinput.Model, wd int) string { return "[" + pad(m.View(), wd) + "]" }
	l = []string{""}
	switch {
	case !f.phpSite():
		l = append(l, "  "+fg(cMute).Render("This site doesn't run PHP, so there are no PHP settings."))
	default:
		l = append(l, head("Limits"))
		auto := ""
		if !f.postManual && st.php.Upload != "" {
			auto = "  " + fg(cMute).Render("follows upload size")
		}
		l = append(l,
			row(stopPHPUpload, fg(cFaint).Render(pad("Max upload size", 19))+in(f.pUpload, 8)+" MB"),
			row(stopPHPPost, fg(cFaint).Render(pad("Max input size", 19))+in(f.pPost, 8)+" MB"+auto))
		l = append(l, "", head("Resources"),
			row(stopPHPMem, fg(cFaint).Render(pad("Memory limit", 19))+in(f.pMem, 8)+" MB"),
			row(stopPHPExec, fg(cFaint).Render(pad("Max execution time", 19))+in(f.pExec, 8)+" seconds  "+fg(cMute).Render("0 = no limit")),
			row(stopPHPVars, fg(cFaint).Render(pad("Max input vars", 19))+in(f.pVars, 8)),
			row(stopPHPFiles, fg(cFaint).Render(pad("Max file uploads", 19))+in(f.pFiles, 8)))
	}
	php := l

	// --- Certificate tab ---
	l = []string{""}
	switch {
	case f.cert != nil:
		l = append(l, "  "+daysBar(f.cert.Days)+"  "+fg(cMute).Render("expires "+f.cert.Expiry+"  "+strings.Join(f.cert.Domains, " ")))
	default:
		l = append(l, "  "+fg(cAmber).Render("No certificate found for this site."))
	}
	switch {
	case plan.NeedCert && plan.Expand:
		l = append(l, "  "+fg(cAccent).Render(fmt.Sprintf("Will extend %s to cover %s (DNS must point here).", plan.CertName, strings.Join(plan.Names, ", "))))
	case plan.NeedCert:
		l = append(l, "  "+fg(cAccent).Render(fmt.Sprintf("Will issue a certificate for %s (DNS must point here).", strings.Join(plan.Names, " + "))))
	case f.due:
		box := "[ ]"
		if f.renew {
			box = fg(cAccent).Render("[x]")
		}
		l = append(l, row(stopRenew, fmt.Sprintf("%s Renew on save (expires in %dd)", box, f.cert.Days)))
	case f.cert != nil:
		l = append(l, "  "+fg(cMute).Render("Renewal not due."))
	}

	// all tabs are padded to the tallest so the dialog keeps its size when you switch
	body := [][]string{site, php, l}[f.tab]
	for n := max(len(site), len(php), len(l)); len(body) < n; {
		body = append(body, "")
	}
	var tabs []string
	for i, n := range tabNames {
		if a.nerd {
			n = tabIcons[i] + " " + n
		}
		stl := lipgloss.NewStyle().Foreground(cMute).Padding(0, 1)
		switch {
		case i == f.tab && focused(stopTabs):
			stl = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 1)
		case i == f.tab:
			stl = lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Bold(true).Padding(0, 1)
		}
		tabs = append(tabs, stl.Render(n))
	}
	l = append([]string{"  " + strings.Join(tabs, " ")}, body...)
	labels := append([]string{}, formButtons...)
	if perr == nil && !plan.Changed && f.renew && f.due {
		labels[0] = "Renew certificate" // the only action is the renewal
	}
	sel := -1
	if focused(stopButtons) {
		sel = f.btn
	}
	brow := buttonRow(labels, []string{"^S"}, sel, func(i int) bool { return i == 0 && a.nothingToSave() }, nil)
	file := f.row.File
	suffix := ""
	if perr == nil {
		file = plan.NewFile
		switch {
		case plan.Renamed:
			suffix = "  " + fg(cAmber).Render("← renamed on save")
		case plan.LogsAdded:
			suffix = "  " + fg(cAmber).Render("← adds its own log files")
		}
	}
	msgRow := "" // the blank row under the buttons: messages go here so the dialog never changes height
	if f.msg != "" {
		m := trunc(f.msg, iw-4)
		msgRow = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cAmber).Bold(true).Render(m)
	} else if perr != nil { // whatever tab you are on, a setting the save would refuse is shown
		m := trunc("⚠ "+perr.Error(), iw-4)
		msgRow = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cRed).Render(m)
	}
	l = append(l, "", msgRow,
		"  "+fg(cMute).Render("File  "+trunc(file, iw-30))+suffix,
		footerRow(iw, hs("1:↑/↓ move", "1:←/→ tabs", "1:space select", "0:F1 help"), brow),
	)
	l, a.dz = harvest(l)
	return frame("Site settings · "+f.row.Domain, l, w, len(l)+2, cAccent, cAccent)
}

func validDomain(d string) bool { return nginx.ValidDomain(d) }
