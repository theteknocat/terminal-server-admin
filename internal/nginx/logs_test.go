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

func TestPHPFence(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf") // hand-written fastcgi location: a PHP site
	out := mustApply(t, orig, Settings{PHP: &PHPValues{Upload: "100", Memory: "512", Exec: "120", Vars: "5000"}})
	want := `set $site_php_value "upload_max_filesize=100M\npost_max_size=108M\nmemory_limit=512M\nmax_execution_time=120\nmax_input_vars=5000";`
	if !strings.Contains(out, want) {
		t.Fatalf("php fence missing or wrong:\n%s", out)
	}
	if !strings.Contains(out, "client_max_body_size 108M;") {
		t.Fatalf("nginx's body limit should follow the input size:\n%s", out)
	}
	in := ParseSettings(out)
	if in.MarkerErr != "" || !in.PHPFence || in.PHP != (PHPValues{"100", "108", "512", "120", "5000"}) || in.MaxUpload != "108M" {
		t.Fatalf("parse after apply: %+v", in)
	}
	if again := mustApply(t, out, Settings{PHP: &in.PHP}); again != out {
		t.Fatal("not idempotent")
	}
	if kept := mustApply(t, out, Settings{}); kept != out {
		t.Fatal("a form that passes no PHP values must leave the fence alone")
	}
	// an explicit input size wins over the automatic one
	if o := mustApply(t, orig, Settings{PHP: &PHPValues{Upload: "10", Post: "50"}}); !strings.Contains(o, "post_max_size=50M") || !strings.Contains(o, "client_max_body_size 50M;") {
		t.Fatalf("override ignored:\n%s", o)
	}
	// all blank: the variable is still defined (the snippets reference it), and nginx keeps its own limit
	blank := mustApply(t, orig, Settings{PHP: &PHPValues{}})
	if !strings.Contains(blank, `set $site_php_value "";`) || strings.Contains(blank, "client_max_body_size") {
		t.Fatalf("blank values:\n%s", blank)
	}
}

func TestPHPFenceOnlyForPHPSites(t *testing.T) {
	static := fixture(t, "misc.peter-epp.dev.conf")
	if o := mustApply(t, static, Settings{PHP: &PHPValues{Upload: "10"}}); strings.Contains(o, "tsa:begin php") {
		t.Fatalf("a static site gets no php fence:\n%s", o)
	}
	// switching a static site to a PHP type adds the fence (the snippet references the variable)
	sw := mustApply(t, noRouting(t), Settings{Type: "laravel", PHP: &PHPValues{}})
	if !strings.Contains(sw, "tsa:begin php") {
		t.Fatalf("a PHP type needs the variable defined:\n%s", sw)
	}
}

func TestPHPValidation(t *testing.T) {
	orig := fixture(t, "peter-epp.dev.conf")
	for name, v := range map[string]PHPValues{
		"post below upload": {Upload: "100", Post: "50"},
		"not a number":      {Memory: "lots"},
		"zero memory":       {Memory: "0"},
	} {
		if _, err := Apply(orig, Settings{PHP: &v}); err == nil {
			t.Errorf("%s should be rejected", name)
		}
	}
	if _, err := Apply(orig, Settings{PHP: &PHPValues{Exec: "0"}}); err != nil {
		t.Errorf("0 means unlimited for max execution time: %v", err)
	}
	if SizeToMB("64M") != "64" || SizeToMB("2G") != "2048" || SizeToMB("512k") != "1" || SizeToMB("x") != "" || SizeToMB("") != "" {
		t.Error("SizeToMB")
	}
}

func TestPHPFenceDamage(t *testing.T) {
	out := mustApply(t, fixture(t, "peter-epp.dev.conf"), Settings{PHP: &PHPValues{Upload: "10"}})
	bad := strings.Replace(out, `set $site_php_value`, `set $other`, 1)
	if ParseSettings(bad).MarkerErr == "" {
		t.Error("foreign content inside the php fence must be flagged")
	}
}

func TestNewPHPSiteGetsTheFence(t *testing.T) {
	p, err := BuildNewSite(NewSpec{Domain: "x.example.com", Docroot: "/var/www/vhosts/x", Type: "laravel", MaxUpload: "32M"}, "/etc/nginx/vhosts.d", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Final, "upload_max_filesize=32M") || !strings.Contains(p.Final, "client_max_body_size 40M;") {
		t.Fatalf("wizard upload size should become the PHP limits:\n%s", p.Final)
	}
	if !strings.Contains(SnippetTemplate("laravel"), "fastcgi_param PHP_VALUE $site_php_value;") {
		t.Error("PHP templates must pass the settings on")
	}
}

func TestPHPAdoptsHandWrittenBodyLimit(t *testing.T) {
	orig := strings.Replace(fixture(t, "peter-epp.dev.conf"), "    add_header Strict-Transport-Security", "    client_max_body_size 64M;\n\n    add_header Strict-Transport-Security", 1)
	if ParseSettings(orig).HandUpload != "64M" {
		t.Fatal("test setup: expected a hand-written limit")
	}
	if kept := mustApply(t, orig, Settings{PHP: &PHPValues{}}); !strings.Contains(kept, "    client_max_body_size 64M;\n") || strings.Contains(kept, "tsa:begin upload") {
		t.Fatalf("with no size set the hand-written limit stays:\n%s", kept)
	}
	out := mustApply(t, orig, Settings{PHP: &PHPValues{Post: "64"}})
	if strings.Count(out, "client_max_body_size") != 1 || !strings.Contains(out, "tsa:begin upload") || ParseSettings(out).HandUpload != "" {
		t.Fatalf("the managed limit should replace the hand-written one:\n%s", out)
	}
	if again := mustApply(t, out, Settings{PHP: &PHPValues{Post: "64"}}); again != out {
		t.Fatal("not idempotent")
	}
}
