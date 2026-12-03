package nginx

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedWriteIsRestored(t *testing.T) {
	h := newHarness(t)
	h.withCertbot()
	f := filepath.Join(h.vhosts, "a.conf")
	gone := filepath.Join(h.dir, "gone") // `cat gone > f` empties f and then fails
	stage := filepath.Join(h.dir, "stage")
	os.WriteFile(stage, []byte("STAGE"), 0o644)
	os.WriteFile(filepath.Join(h.bin, "php"), []byte("#!/bin/sh\necho ok\n"), 0o755)
	for name, script := range map[string]string{
		"apply":  ApplyScript(f, gone, h.backup),
		"save":   SaveScript(Plan{File: f, NewFile: f}, gone, "", "", h.backup),
		"rename": SaveScript(Plan{File: f, NewFile: f + ".new"}, gone, "", "", h.backup),
		"phpini": PHPIniScript(f, gone, h.backup),
	} {
		os.WriteFile(f, []byte("ORIGINAL"), 0o644)
		out, err := h.runEnv(script)
		if err == nil || h.read(f) != "ORIGINAL" || h.exists(f+".new") || strings.Count(out, "\nRestored\n") != 1 {
			t.Errorf("%s: err=%v file=%q\n%s", name, err, h.read(f), out)
		}
	}

	os.Remove(f)
	p := NewPlan{File: f, Docroot: h.dir, Acme: h.dir, CertName: "a", Names: []string{"a"}}
	if out, err := h.runEnv(NewSiteScript(p, gone, stage, "")); err == nil || h.exists(f) || !strings.Contains(out, "Cleaned up") {
		t.Errorf("new site: err=%v left=%v\n%s", err, h.exists(f), out)
	}
}

func TestInterruptedScriptRollsBack(t *testing.T) {
	h := newHarness(t)
	f, nw := filepath.Join(h.vhosts, "a.conf"), filepath.Join(h.dir, "new")
	os.WriteFile(nw, []byte("NEW"), 0o644)
	fake := func(body string) { os.WriteFile(filepath.Join(h.bin, "nginx"), []byte("#!/bin/sh\n"+body+"\n"), 0o755) }

	// the SSH connection drops while nginx -t runs
	fake("kill -HUP $PPID")
	os.WriteFile(f, []byte("ORIGINAL"), 0o644)
	if out, err := h.runEnv(ApplyScript(f, nw, h.backup)); err == nil || h.read(f) != "ORIGINAL" || strings.Contains(h.calls(), "reload") {
		t.Errorf("hangup: err=%v file=%q\n%s", err, h.read(f), out)
	}
	if out, err := h.runEnv(ToggleScript(f, false, h.backup)); err == nil || !h.exists(f) || h.exists(f+".disabled") {
		t.Errorf("hangup during toggle: err=%v\n%s", err, out)
	}

	// tsa quits while nginx -t runs: the pipe its output goes to closes
	gate := filepath.Join(h.dir, "gate")
	fake("while [ ! -e " + gate + " ]; do sleep 0.05; done; echo testing")
	c := exec.Command("sh", "-c", ApplyScript(f, nw, h.backup))
	c.Env = append(os.Environ(), "PATH="+h.bin+":"+os.Getenv("PATH"))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.Stdout, c.Stderr = w, w
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	for s := bufio.NewScanner(r); s.Scan() && !strings.Contains(s.Text(), "Testing"); {
	}
	r.Close()
	os.WriteFile(gate, nil, 0o644)
	if err := c.Wait(); err == nil || h.read(f) != "ORIGINAL" {
		t.Errorf("closed pipe: err=%v file=%q", err, h.read(f))
	}
}
