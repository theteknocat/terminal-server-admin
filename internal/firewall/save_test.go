package firewall

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A save that fails must stop the script: no "success", and the old file stays.
func TestFailedSaveStopsTheScript(t *testing.T) {
	dir := t.TempDir()
	stub := func(name, body string) {
		os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	for _, n := range []string{"firewall-cmd", "fail2ban-client", "mkdir"} {
		stub(n, "exit 0")
	}
	run := func(script, old string) (string, error) {
		script = strings.ReplaceAll(strings.ReplaceAll(script, AllowPath, old), NotesPath, old)
		os.WriteFile(old, []byte("OLD"), 0o644)
		c := exec.Command("sh", "-c", script)
		c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		out, err := c.CombinedOutput()
		b, _ := os.ReadFile(old)
		if string(b) != "OLD" {
			t.Errorf("old file changed: %q\n%s", b, out)
		}
		return string(out), err
	}
	p := netip.MustParsePrefix("192.0.2.1/32")
	allow := AllowScript(nil, []Allowed{{}})
	for tool, scripts := range map[string][]string{"base64": {allow, BanScript(p, nil)}, "cp": {allow}} {
		stub(tool, "exit 1")
		for _, s := range scripts {
			if out, err := run(s, filepath.Join(dir, "saved")); err == nil || strings.Contains(out, "reloaded") {
				t.Errorf("%s fails: the script must stop: %v\n%s", tool, err, out)
			}
		}
		os.Remove(filepath.Join(dir, tool))
	}
}

func TestMultiLineIgnoreIP(t *testing.T) {
	jail := "[DEFAULT]\nignoreip = 127.0.0.1/8 ::1\n           192.0.2.1\n# a note\n\n\t198.51.100.0/24\nmaxretry = 3\n[sshd]\n  enabled = true\n"
	if got := strings.Join(BaseIgnore(jail), " "); got != "127.0.0.1/8 ::1 192.0.2.1 198.51.100.0/24" {
		t.Errorf("continuation lines lost: %q", got)
	}
	if got := IniValue("ignoreip =\n  192.0.2.1\n", "ignoreip"); got != "192.0.2.1" {
		t.Errorf("value starting on the next line: %q", got)
	}
}
