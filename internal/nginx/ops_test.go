package nginx

import (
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
