package nginx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildNewSite(t *testing.T) {
	missing := func(string) bool { return false }
	p, err := BuildNewSite(NewSpec{Domain: "example.com", Docroot: "/var/www/vhosts/example.com", Type: "static", Canonical: "apex", MaxUpload: "8M"}, "/etc/nginx/vhosts.d", missing)
	if err != nil {
		t.Fatal(err)
	}
	in := ParseSettings(p.Final)
	if p.File != "/etc/nginx/vhosts.d/example.com.conf" || !strings.Contains(p.Stage, "server_name example.com www.example.com;") || strings.Contains(p.Stage, "443") {
		t.Fatalf("stage/file wrong: %+v", p)
	}
	if in.Canonical != "apex" || in.Redirects != 1 || in.Type != "static" || in.MaxUpload != "8M" || in.MarkerErr != "" || names(in) != "example.com" || in.CertName != "example.com" || in.Docroot != "/var/www/vhosts/example.com" || in.Acme != "/var/www/vhosts/example.com/acme-challenge" {
		t.Fatalf("new site doesn't parse back as the form expects: %+v\n%s", in, p.Final)
	}
	if !strings.Contains(p.Final, "return 301 https://example.com$request_uri;") || strings.Contains(p.Final, "$host") || !strings.HasPrefix(p.Final, headerLines[0]) {
		t.Fatalf("port-80 target / header wrong:\n%s", p.Final)
	}
	if p.Snippet != "/etc/nginx/snippets/static.conf" || !strings.Contains(p.SnippetBody, "deny all") {
		t.Fatalf("missing snippet must be planned: %+v", p)
	}
	// the form can edit it again without surprises
	if again := mustApply(t, p.Final, Settings{MaxUpload: "8M"}); again != p.Final {
		t.Fatalf("a form no-op on a new site must be byte-identical:\n%s\n-----\n%s", p.Final, again)
	}
	if q, _ := BuildNewSite(NewSpec{Domain: "example.com", Docroot: "/x/y", Type: "static"}, "/v", func(string) bool { return true }); q.Snippet != "" {
		t.Fatal("an existing snippet must not be recreated")
	}

	// www canonical, and serve-both
	if w, _ := BuildNewSite(NewSpec{Domain: "example.com", Docroot: "/x/y", Type: "php", Canonical: "www"}, "/v", nil); ParseSettings(w.Final).Canonical != "www" || !strings.Contains(w.Final, "return 301 https://www.example.com$request_uri;") {
		t.Fatalf("www canonical:\n%s", w.Final)
	}
	if b, _ := BuildNewSite(NewSpec{Domain: "example.com", Docroot: "/x/y", Type: "php", Canonical: "both"}, "/v", nil); ParseSettings(b.Final).Canonical != "both" || !strings.Contains(b.Final, "return 301 https://$host$request_uri;") {
		t.Fatalf("both:\n%s", b.Final)
	}
	// a subdomain: no www anywhere, one name for certbot
	s, err := BuildNewSite(NewSpec{Domain: "app.example.com", Docroot: "/x/y", Type: "spa-api"}, "/v", nil)
	if err != nil || strings.Contains(s.Final, "www.") || len(s.Names) != 1 || ParseSettings(s.Final).Redirects != 0 {
		t.Fatalf("subdomain: %v\n%s", err, s.Final)
	}
	if _, err := BuildNewSite(NewSpec{Domain: "app.example.com", Docroot: "/x/y", Type: "static", Canonical: "apex"}, "/v", nil); err == nil {
		t.Fatal("a www redirect on a subdomain must be refused")
	}
	// validation and drupal (no template)
	for _, bad := range []NewSpec{{Domain: "Bad_Domain", Docroot: "/x/y", Type: "static"}, {Domain: "a.com", Docroot: "rel/path", Type: "static"}, {Domain: "a.com", Docroot: "/x/../y", Type: "static"},
		{Domain: "a.com", Docroot: "/x/y", Type: "nope"}, {Domain: "a.com", Docroot: "/x/y", Type: "static", MaxUpload: "lots"}} {
		if _, err := BuildNewSite(bad, "/v", nil); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
	if _, err := BuildNewSite(NewSpec{Domain: "a.com", Docroot: "/x/y", Type: "drupal"}, "/v", missing); err == nil {
		t.Fatal("a missing drupal.conf must be an error")
	}
}

// fakeInstall emulates `install -d [-m -o -g] dir` and `install -m 644 src dst` without needing root or webuser.
func (h *harness) withInstall() {
	os.WriteFile(filepath.Join(h.bin, "install"), []byte(`#!/bin/sh
echo install "$@" >> `+h.dir+`/calls
d=; a=
while [ $# -gt 0 ]; do case "$1" in -d) d=1;; -m|-o|-g) shift;; *) a="$a $1";; esac; shift; done
if [ -n "$d" ]; then mkdir -p $a; else set -- $a; cp "$1" "$2"; fi
`), 0o755)
}

func TestNewSiteScript(t *testing.T) {
	mk := func() (*harness, NewPlan, string) {
		h := newHarness(t)
		h.withCertbot()
		h.withInstall()
		root := filepath.Join(h.dir, "www", "example.com")
		p, err := BuildNewSite(NewSpec{Domain: "example.com", Docroot: root, Type: "static", Canonical: "apex"}, h.vhosts, func(string) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		snippets := filepath.Join(h.dir, "snippets")
		os.MkdirAll(snippets, 0o755)
		p.Snippet = filepath.Join(snippets, "static.conf")
		os.WriteFile(filepath.Join(h.dir, "final"), []byte(p.Final), 0o644)
		os.WriteFile(filepath.Join(h.dir, "stage"), []byte(p.Stage), 0o644)
		os.WriteFile(filepath.Join(h.dir, "snip"), []byte(p.SnippetBody), 0o644)
		return h, p, root
	}
	script := func(h *harness, p NewPlan) string {
		return NewSiteScript(p, filepath.Join(h.dir, "final"), filepath.Join(h.dir, "stage"), filepath.Join(h.dir, "snip"))
	}

	// success: webroot + acme dir, snippet, full vhost, two reloads, certbot dry run then issue
	h, p, root := mk()
	if out, err := h.runEnv(script(h, p)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := h.calls()
	if h.read(p.File) != p.Final || !h.exists(filepath.Join(root, "acme-challenge")) || !h.exists(p.Snippet) || strings.Count(c, "systemctl reload nginx") != 2 ||
		!strings.Contains(c, "certbot certonly --non-interactive --webroot -w "+p.Acme+" --cert-name example.com -d example.com -d www.example.com --dry-run") {
		t.Fatalf("create failed; calls=\n%s", c)
	}
	// refuses to touch an existing site, including a disabled one
	if _, err := h.runEnv(script(h, p)); err == nil {
		t.Fatal("must refuse when the vhost exists")
	}
	h2, p2, _ := mk()
	os.WriteFile(p2.File+".disabled", []byte("x"), 0o644)
	if _, err := h2.runEnv(script(h2, p2)); err == nil || h2.exists(p2.File) {
		t.Fatal("must refuse when a .disabled twin exists")
	}

	// failures remove the new vhost (and a snippet this run created) and leave nothing live
	for name, env := range map[string][]string{"dry run": {"CERTBOT_FAIL=dry"}, "issue": {"CERTBOT_FAIL=real"}, "first nginx -t": {"NGINX_FAIL_CALLS=1"}, "final nginx -t": {"NGINX_FAIL_CALLS=2"}} {
		h, p, _ := mk()
		if out, err := h.runEnv(script(h, p), env...); err == nil {
			t.Fatalf("%s: expected failure\n%s", name, out)
		}
		if h.exists(p.File) || h.exists(p.Snippet) {
			t.Errorf("%s: vhost/snippet left behind", name)
		}
	}
	// a pre-existing webroot is used as is (not re-created), a pre-existing snippet is kept
	h3, p3, root3 := mk()
	os.MkdirAll(root3, 0o755)
	os.WriteFile(p3.Snippet, []byte("MINE"), 0o644)
	if out, err := h3.runEnv(script(h3, p3), "CERTBOT_FAIL=real"); err == nil {
		t.Fatalf("expected failure\n%s", out)
	}
	if h3.read(p3.Snippet) != "MINE" || strings.Contains(h3.calls(), "install -d -m 755 -o webuser -g webuser "+root3+"\n") {
		t.Fatal("existing snippet/webroot must be left alone")
	}
}

// A subdomain has a single name; the save script must pass exactly that to certbot (no www, no panic).
func TestSaveScriptSubdomain(t *testing.T) {
	h := newHarness(t)
	h.withCertbot()
	f := filepath.Join(h.vhosts, "old.example.com.conf")
	os.WriteFile(f, []byte("ORIGINAL"), 0o644)
	os.WriteFile(filepath.Join(h.dir, "final"), []byte("FINAL"), 0o644)
	os.WriteFile(filepath.Join(h.dir, "stage"), []byte("STAGE"), 0o644)
	p := Plan{File: f, NewFile: filepath.Join(h.vhosts, "new.example.com.conf"), Acme: "/srv/acme", CertName: "new.example.com",
		NeedCert: true, Names: []string{"new.example.com"}, Renamed: true}
	if out, err := h.runEnv(SaveScript(p, filepath.Join(h.dir, "final"), filepath.Join(h.dir, "stage"), "", h.backup)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if c := h.calls(); !strings.Contains(c, "--cert-name new.example.com -d new.example.com --dry-run") || strings.Contains(c, "www.") {
		t.Fatalf("certbot args wrong for a subdomain:\n%s", c)
	}
}
