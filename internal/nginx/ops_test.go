package nginx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// harness runs the generated scripts against fake nginx/systemctl so the shell logic itself is exercised.
type harness struct {
	t                        *testing.T
	dir, vhosts, bin, backup string
}

func newHarness(t *testing.T) *harness {
	d := t.TempDir()
	h := &harness{t: t, dir: d, vhosts: filepath.Join(d, "vhosts.d"), bin: filepath.Join(d, "bin"), backup: filepath.Join(d, "bk")}
	for _, p := range []string{h.vhosts, h.bin} {
		os.MkdirAll(p, 0o755)
	}
	os.WriteFile(filepath.Join(h.bin, "nginx"), []byte("#!/bin/sh\necho nginx $@ >> "+d+"/calls\nexit $NGINX_RC\n"), 0o755)
	os.WriteFile(filepath.Join(h.bin, "systemctl"), []byte("#!/bin/sh\necho systemctl $@ >> "+d+"/calls\n"), 0o755)
	return h
}

func (h *harness) run(script, rc string) (string, error) {
	c := exec.Command("sh", "-c", script)
	c.Env = append(os.Environ(), "PATH="+h.bin+":"+os.Getenv("PATH"), "NGINX_RC="+rc)
	out, err := c.CombinedOutput()
	return string(out), err
}

func (h *harness) calls() string {
	b, _ := os.ReadFile(filepath.Join(h.dir, "calls"))
	return string(b)
}
func (h *harness) read(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
func (h *harness) exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestToggle(t *testing.T) {
	h := newHarness(t)
	f := filepath.Join(h.vhosts, "a.conf")
	os.WriteFile(f, []byte("server {}"), 0o644)

	// success: renamed, backed up, reloaded
	if out, err := h.run(ToggleScript(f, false, h.backup), "0"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if h.exists(f) || !h.exists(f+".disabled") || !strings.Contains(h.calls(), "systemctl reload nginx") {
		t.Fatalf("disable did not apply; calls=%q", h.calls())
	}
	if m, _ := filepath.Glob(h.backup + "/a.conf.bak-*"); len(m) != 1 {
		t.Fatalf("backup missing: %v", m)
	}

	// failure on enable: rename reverted, no reload, non-zero exit
	os.Remove(filepath.Join(h.dir, "calls"))
	if out, err := h.run(ToggleScript(f+".disabled", true, h.backup), "1"); err == nil {
		t.Fatalf("expected failure\n%s", out)
	}
	if h.exists(f) || !h.exists(f+".disabled") || strings.Contains(h.calls(), "reload") {
		t.Fatalf("enable was not reverted; calls=%q", h.calls())
	}

	// refuses to clobber an existing target
	os.WriteFile(f, []byte("other"), 0o644)
	if _, err := h.run(ToggleScript(f+".disabled", true, h.backup), "0"); err == nil || h.read(f) != "other" {
		t.Fatal("should refuse when target exists")
	}
}

func TestApply(t *testing.T) {
	h := newHarness(t)
	f := filepath.Join(h.vhosts, "a.conf")
	n := filepath.Join(h.dir, "new")
	os.WriteFile(f, []byte("old"), 0o644)
	os.WriteFile(n, []byte("new"), 0o644)

	if out, err := h.run(ApplyScript(f, n, h.backup), "0"); err != nil || h.read(f) != "new" || !strings.Contains(h.calls(), "reload") {
		t.Fatalf("apply failed: %v\n%s", err, out)
	}
	os.WriteFile(f, []byte("old"), 0o644)
	os.Remove(filepath.Join(h.dir, "calls"))
	if _, err := h.run(ApplyScript(f, n, h.backup), "1"); err == nil || h.read(f) != "old" || strings.Contains(h.calls(), "reload") {
		t.Fatalf("failed apply must restore and not reload; got %q calls=%q", h.read(f), h.calls())
	}
}

func TestQuoting(t *testing.T) {
	h := newHarness(t)
	f := filepath.Join(h.vhosts, "it's a.conf") // quote in the name must not break the script
	os.WriteFile(f, []byte("x"), 0o644)
	if out, err := h.run(ToggleScript(f, false, h.backup), "0"); err != nil || !h.exists(f+".disabled") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// fakeCertbot logs its arguments and fails when CERTBOT_FAIL matches the mode ("dry" or "real").
func (h *harness) withCertbot() {
	os.WriteFile(filepath.Join(h.bin, "certbot"), []byte(`#!/bin/sh
echo certbot "$@" >> `+h.dir+`/calls
case "$*" in *--dry-run*) [ "$CERTBOT_FAIL" = dry ] && exit 1;; *) [ "$CERTBOT_FAIL" = real ] && exit 1;; esac
exit 0
`), 0o755)
	// nginx -t fails on the call numbers listed (1-based) in NGINX_FAIL_CALLS
	os.WriteFile(filepath.Join(h.bin, "nginx"), []byte(`#!/bin/sh
c=$(grep -c '^nginx' `+h.dir+`/calls 2>/dev/null); n=$(( ${c:-0} + 1 ))
echo nginx "$@" >> `+h.dir+`/calls
for f in $NGINX_FAIL_CALLS; do [ "$f" = "$n" ] && exit 1; done
exit 0
`), 0o755)
}

func (h *harness) runEnv(script string, env ...string) (string, error) {
	c := exec.Command("sh", "-c", script)
	c.Env = append(os.Environ(), append([]string{"PATH=" + h.bin + ":" + os.Getenv("PATH")}, env...)...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func TestSaveScript(t *testing.T) {
	mk := func() (*harness, Plan, string, string) {
		h := newHarness(t)
		h.withCertbot()
		f := filepath.Join(h.vhosts, "old.dev.conf")
		os.WriteFile(f, []byte("ORIGINAL"), 0o644)
		fin, stg := filepath.Join(h.dir, "final"), filepath.Join(h.dir, "stage")
		os.WriteFile(fin, []byte("FINAL"), 0o644)
		os.WriteFile(stg, []byte("STAGE"), 0o644)
		p := Plan{File: f, NewFile: filepath.Join(h.vhosts, "new.dev.conf"), Acme: "/srv/acme", CertName: "new.dev",
			NeedCert: true, Names: []string{"new.dev", "www.new.dev"}, Renamed: true}
		return h, p, fin, stg
	}
	state := func(h *harness, p Plan) string { return h.read(p.File) + "|" + fmt.Sprint(h.exists(p.NewFile)) }

	// success: stage -> dry run -> issue -> rename -> final, reloaded twice
	h, p, fin, stg := mk()
	if out, err := h.runEnv(SaveScript(p, fin, stg, "", h.backup)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := h.calls()
	if h.exists(p.File) || h.read(p.NewFile) != "FINAL" || strings.Count(c, "systemctl reload nginx") != 2 ||
		!strings.Contains(c, "certbot certonly --non-interactive --webroot -w /srv/acme --cert-name new.dev -d new.dev -d www.new.dev --dry-run") ||
		!strings.Contains(c, "-d www.new.dev\n") || strings.Contains(c, "--expand") {
		t.Fatalf("success path wrong; file=%q calls:\n%s", h.read(p.NewFile), c)
	}
	if m, _ := filepath.Glob(h.backup + "/old.dev.conf.bak-*"); len(m) != 1 {
		t.Fatal("backup missing")
	}

	// expand uses --expand on the existing lineage
	h, p, fin, stg = mk()
	p.Expand, p.Renamed, p.NewFile = true, false, p.File
	if _, err := h.runEnv(SaveScript(p, fin, stg, "", h.backup)); err != nil || !strings.Contains(h.calls(), "--expand") || h.read(p.File) != "FINAL" {
		t.Fatalf("expand path wrong: %v\n%s", err, h.calls())
	}

	// failures all restore the original file, leave no renamed file, and never issue after a failed dry run
	for name, env := range map[string][]string{
		"dry run fails":       {"CERTBOT_FAIL=dry"},
		"issue fails":         {"CERTBOT_FAIL=real"},
		"stage nginx -t fail": {"NGINX_FAIL_CALLS=1"},
		"final nginx -t fail": {"NGINX_FAIL_CALLS=2"},
	} {
		h, p, fin, stg = mk()
		out, err := h.runEnv(SaveScript(p, fin, stg, "", h.backup), env...)
		if err == nil || state(h, p) != "ORIGINAL|false" || !strings.Contains(out, "Restored") {
			t.Errorf("%s: want restore, got state=%q err=%v\n%s", name, state(h, p), err, out)
		}
		if name == "dry run fails" && strings.Contains(h.calls(), "certbot certonly --non-interactive --webroot -w /srv/acme --cert-name new.dev -d new.dev -d www.new.dev\n") {
			t.Errorf("real issuance must not run after a failed dry run:\n%s", h.calls())
		}
	}

	// no certificate work: no stage, no certbot
	h, p, fin, stg = mk()
	p.NeedCert, p.Renamed, p.NewFile = false, false, p.File
	if _, err := h.runEnv(SaveScript(p, fin, stg, "", h.backup)); err != nil || strings.Contains(h.calls(), "certbot") || h.read(p.File) != "FINAL" {
		t.Fatalf("plain save wrong: %v\n%s", err, h.calls())
	}

	// refuses to clobber an existing target of a rename
	h, p, fin, stg = mk()
	os.WriteFile(p.NewFile, []byte("OTHER"), 0o644)
	if _, err := h.runEnv(SaveScript(p, fin, stg, "", h.backup)); err == nil || h.read(p.NewFile) != "OTHER" || h.read(p.File) != "ORIGINAL" {
		t.Fatal("must refuse when the new file exists")
	}
}

func TestSaveScriptSnippet(t *testing.T) {
	h := newHarness(t)
	h.withCertbot()
	f := filepath.Join(h.vhosts, "a.conf")
	os.WriteFile(f, []byte("ORIGINAL"), 0o644)
	fin, snt := filepath.Join(h.dir, "final"), filepath.Join(h.dir, "snip")
	os.WriteFile(fin, []byte("FINAL"), 0o644)
	os.WriteFile(snt, []byte("SNIPPET"), 0o644)
	sn := filepath.Join(h.dir, "snippets", "laravel.conf")
	os.MkdirAll(filepath.Dir(sn), 0o755)
	p := Plan{File: f, NewFile: f, Snippet: sn}

	// failure after the snippet was created removes it again, and restores the vhost
	if _, err := h.runEnv(SaveScript(p, fin, "", snt, h.backup), "NGINX_FAIL_CALLS=1"); err == nil || h.exists(sn) || h.read(f) != "ORIGINAL" {
		t.Fatalf("failed save must remove the snippet it created (exists=%v, file=%q)", h.exists(sn), h.read(f))
	}
	// success creates it
	if out, err := h.runEnv(SaveScript(p, fin, "", snt, h.backup)); err != nil || h.read(sn) != "SNIPPET" || h.read(f) != "FINAL" {
		t.Fatalf("snippet not created: %v\n%s", err, out)
	}
	// an existing snippet is never overwritten, and a failed save never deletes it
	os.WriteFile(sn, []byte("MINE"), 0o644)
	os.WriteFile(f, []byte("ORIGINAL"), 0o644)
	os.Remove(filepath.Join(h.dir, "calls"))
	if _, err := h.runEnv(SaveScript(p, fin, "", snt, h.backup), "NGINX_FAIL_CALLS=1"); err == nil || h.read(sn) != "MINE" {
		t.Fatalf("existing snippet must survive a failed save untouched: %q", h.read(sn))
	}
	os.WriteFile(f, []byte("ORIGINAL"), 0o644)
	if _, err := h.runEnv(SaveScript(p, fin, "", snt, h.backup)); err != nil || h.read(sn) != "MINE" {
		t.Fatalf("existing snippet must not be overwritten: %q", h.read(sn))
	}
}
