package nginx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogsFenceEveryBlock(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf") // port-80 block + main block
	out := mustApply(t, orig, Settings{Logs: true})
	if n := strings.Count(out, "tsa:begin logs"); n != 2 {
		t.Fatalf("want a logs fence in both server blocks, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, "access_log /var/log/nginx/peter-epp.dev.access.log main;") || !strings.Contains(out, "error_log /var/log/nginx/peter-epp.dev.error.log;") {
		t.Fatalf("log paths missing:\n%s", out)
	}
	if in := ParseSettings(out); in.MarkerErr != "" || !in.LogFence || in.LogDomain != "peter-epp.dev" || in.HandLogs {
		t.Fatalf("parse after apply: %+v", in)
	}
	if again := mustApply(t, out, Settings{Logs: true}); again != out {
		t.Fatal("Apply must be idempotent with logs")
	}
	if kept := mustApply(t, out, Settings{}); kept != out {
		t.Fatal("an existing logs fence is kept when the form doesn't ask for it")
	}

	// the redirect block (generated, fenced as canonical) logs too, and is regenerated with the fence
	red := mustApply(t, out, Settings{Logs: true, Canonical: "apex"})
	if n := strings.Count(red, "tsa:begin logs"); n != 3 {
		t.Fatalf("want 3 logs fences with a redirect block, got %d:\n%s", n, red)
	}
	if in := ParseSettings(red); in.MarkerErr != "" || in.Redirects != 1 || in.Canonical != "apex" {
		t.Fatalf("redirect block with logs didn't parse: %+v", in)
	}
	if again := mustApply(t, red, Settings{Logs: true, Canonical: "apex"}); again != red {
		t.Fatal("not idempotent with a redirect block")
	}
	// ... and a redirect block that already exists gets the fence without being regenerated
	if both := mustApply(t, mustApply(t, orig, Settings{Canonical: "apex"}), Settings{Logs: true}); strings.Count(both, "tsa:begin logs") != 3 {
		t.Fatalf("existing redirect block should be given the fence:\n%s", both)
	}
	// back to serving both names drops the redirect block and its fence
	if back := mustApply(t, red, Settings{Canonical: "both"}); strings.Count(back, "tsa:begin logs") != 2 {
		t.Fatalf("redirect block's fence should go with it:\n%s", back)
	}
}

func TestLogsRenameMovesFiles(t *testing.T) {
	orig := fixture(t, "misc.peter-epp.dev.conf")
	first, err := BuildPlan(orig, "/etc/nginx/vhosts.d/misc.peter-epp.dev.conf", Settings{Logs: true}, func(string) []string { return []string{"misc.peter-epp.dev"} }, nil)
	if err != nil || !first.LogsAdded || len(first.LogMoves) != 0 || !first.Changed {
		t.Fatalf("first save should add logs and move nothing: %+v %v", first, err)
	}
	lookup := func(string) []string { return []string{"new.peter-epp.dev"} }
	p, err := BuildPlan(first.Final, "/etc/nginx/vhosts.d/misc.peter-epp.dev.conf", Settings{Logs: true, Domain: "new.peter-epp.dev"}, lookup, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.LogsAdded || len(p.LogMoves) != 2 || p.LogMoves[0].From != "/var/log/nginx/misc.peter-epp.dev.access.log" || p.LogMoves[1].To != "/var/log/nginx/new.peter-epp.dev.error.log" {
		t.Fatalf("rename should move both logs: %+v", p.LogMoves)
	}
	if strings.Contains(p.Final, "misc.peter-epp.dev.access.log") || !strings.Contains(p.Final, "new.peter-epp.dev.access.log") {
		t.Fatalf("fence not renamed:\n%s", p.Final)
	}
	if !strings.Contains(SaveScript(p, "/tmp/f", "", "", "/b"), "mvlogs '/var/log/nginx/misc.peter-epp.dev.access.log' '/var/log/nginx/new.peter-epp.dev.access.log'") {
		t.Fatal("script should move the logs before reloading")
	}
}

func TestLogsHandWrittenLeftAlone(t *testing.T) {
	orig := strings.Replace(fixture(t, "misc.peter-epp.dev.conf"), "listen 443", "access_log /var/log/nginx/mine.log;\n    listen 443", 1)
	out := mustApply(t, orig, Settings{Logs: true})
	if strings.Contains(out, "tsa:begin logs") || ParseSettings(orig).HandLogs != true {
		t.Fatal("hand-written logging must not get a second fence")
	}
}

func TestLogsFenceDamage(t *testing.T) {
	out := mustApply(t, fixture(t, "misc.peter-epp.dev.conf"), Settings{Logs: true})
	bad := strings.Replace(out, "error_log /var/log/nginx/misc.peter-epp.dev.error.log;", "error_log /tmp/x;", 1)
	if in := ParseSettings(bad); in.MarkerErr == "" {
		t.Error("foreign content inside the logs fence must be flagged")
	}
	twice := strings.Replace(out, "# tsa:end logs", "# tsa:end logs\n    # tsa:begin logs\n    # tsa:end logs", 1)
	if in := ParseSettings(twice); in.MarkerErr == "" {
		t.Error("two logs fences in one block must be flagged")
	}
}

// the shell helpers are real code: run them on a temp dir
func TestMvlogsScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	w := func(name, body string) { os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644) }
	w("old.access.log", "now")
	w("old.access.log-20261102.gz", "rotated")
	w("old.access.log.1", "rotated too")
	w("older.access.log", "different site")
	w("new.access.log", "") // what nginx -t leaves behind
	run := func(tail string) (string, error) {
		out, err := exec.Command("bash", "-c", "set -e\nMOVED=\n"+logMoveFuncs+tail).CombinedOutput()
		return string(out), err
	}
	if out, err := run("mvlogs '" + dir + "/old.access.log' '" + dir + "/new.access.log'"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, n := range []string{"new.access.log", "new.access.log-20261102.gz", "new.access.log.1", "older.access.log"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("missing %s after the move", n)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "new.access.log")); string(b) != "now" {
		t.Errorf("the empty placeholder should have been replaced, got %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.access.log")); err == nil {
		t.Error("old file should be gone")
	}
	// undo
	if out, err := run("mvlogs '" + dir + "/new.access.log' '" + dir + "/old.access.log'\nunmove\n"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "new.access.log")); string(b) != "now" {
		t.Error("unmove should put the files back")
	}
	// never overwrite a non-empty file
	w("old.access.log", "x")
	if out, err := run("mvlogs '" + dir + "/old.access.log' '" + dir + "/new.access.log'"); err == nil || !strings.Contains(out, "refusing") {
		t.Errorf("must refuse to overwrite a non-empty target: %v\n%s", err, out)
	}
}

func TestSaveScriptWithLogMovesIsValidShell(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	p := Plan{File: "/etc/nginx/vhosts.d/a.conf", NewFile: "/etc/nginx/vhosts.d/b.conf", Renamed: true, NeedCert: true, Acme: "/x", CertName: "b", Names: []string{"b"},
		LogMoves: []LogMove{{"/var/log/nginx/a.access.log", "/var/log/nginx/b.access.log"}}}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(SaveScript(p, "/tmp/f", "/tmp/s", "/tmp/n", "/b"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
