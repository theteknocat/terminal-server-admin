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
	if in.MarkerErr != "" || !in.PHPFence || in.PHP != (PHPValues{"100", "108", "512", "120", "5000", ""}) || in.MaxUpload != "108M" {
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
	if blank := mustApply(t, orig, Settings{PHP: &PHPValues{}}); strings.Contains(blank, "client_max_body_size") {
		t.Fatalf("cleared values fall back to the server default: the hand-written limit goes too:\n%s", blank)
	}
	out := mustApply(t, orig, Settings{PHP: &PHPValues{Post: "64"}})
	if strings.Count(out, "client_max_body_size") != 1 || !strings.Contains(out, "tsa:begin upload") || ParseSettings(out).HandUpload != "" {
		t.Fatalf("the managed limit should replace the hand-written one:\n%s", out)
	}
	if again := mustApply(t, out, Settings{PHP: &PHPValues{Post: "64"}}); again != out {
		t.Fatal("not idempotent")
	}
}

func TestPHPIniDefaultsAndFile(t *testing.T) {
	v := ParsePHPIni("; comment\nupload_max_filesize = 64M\npost_max_size = 72M\nmemory_limit=256M\nmax_execution_time = 30\n", "memory_limit = 512M\n")
	if v.Upload != "64M" || v.Post != "72M" || v.Memory != "512M" || v.Exec != "30" || v.Vars != "1000" || v.PostMB() != "72" {
		t.Fatalf("%+v", v)
	}
	if ParsePHPIni().Post != "8M" {
		t.Error("PHP's own defaults apply when no file sets a value")
	}
	if !strings.Contains(DefaultsFile("72"), "client_max_body_size 72M;") || DefaultsFile("") != "" {
		t.Error("DefaultsFile")
	}
	var p Plan
	p.NeedDefaults("", false, "72")
	if p.DefaultsBody == "" || !p.Changed {
		t.Fatal("a missing defaults file must be written")
	}
	p = Plan{}
	p.NeedDefaults(DefaultsFile("72"), true, "72")
	if p.DefaultsBody != "" || p.Changed {
		t.Fatal("an up-to-date defaults file is left alone")
	}
	p.NeedDefaults(DefaultsFile("72"), true, "100")
	if !strings.Contains(p.DefaultsBody, "100M") {
		t.Fatal("a changed php.ini value updates the file")
	}
}

func TestPHPParamInsertion(t *testing.T) {
	// a hand-written PHP location in the vhost gets the line once
	out := mustApply(t, fixture(t, "peter-epp.dev.conf"), Settings{PHP: &PHPValues{}})
	if n := strings.Count(out, phpParam); n != 1 || !strings.Contains(out, "fastcgi_pass unix:/run/php-fpm/www.sock;\n        "+phpParam) {
		t.Fatalf("want the param once, right after fastcgi_pass, got %d:\n%s", n, out)
	}
	if again := mustApply(t, out, Settings{PHP: &PHPValues{Upload: "10"}}); strings.Count(again, phpParam) != 1 {
		t.Fatal("must not add the line twice")
	}
	if untouched := mustApply(t, fixture(t, "peter-epp.dev.conf"), Settings{}); strings.Contains(untouched, phpParam) {
		t.Fatal("a form that passes no PHP values must not touch the locations")
	}
	// snippets
	snip := "location ~ \\.php$ {\n    include fastcgi_params;\n    fastcgi_pass unix:/run/php-fpm/www.sock;\n}\n\nlocation / {\n    try_files $uri =404;\n}\n"
	if !LacksPHPParam(snip) {
		t.Fatal("snippet lacks the param")
	}
	got, ok := AddPHPParam(snip)
	if !ok || strings.Count(got, phpParam) != 1 || !strings.Contains(got, "fastcgi_pass unix:/run/php-fpm/www.sock;\n    "+phpParam) || LacksPHPParam(got) {
		t.Fatalf("snippet edit:\n%s", got)
	}
	if again, ok := AddPHPParam(got); ok || again != got {
		t.Fatal("snippet edit must be idempotent")
	}
	if _, ok := AddPHPParam("location / {\n    try_files $uri =404;\n}\n"); ok {
		t.Fatal("a snippet with no PHP location needs nothing")
	}
}

func TestExtrasScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	df, se := filepath.Join(dir, "tsa-php.conf"), filepath.Join(dir, "drupal.conf")
	os.WriteFile(se, []byte("location ~ \\.php$ {\n    fastcgi_pass x;\n}\n"), 0o644)
	body, _ := AddPHPParam("location ~ \\.php$ {\n    fastcgi_pass x;\n}\n")
	script := "set -e\nB=" + sq(filepath.Join(dir, "bak")) + "\nDF=" + sq(df) + "\nSE=" + sq(se) + "\nDFNEW=\nDFBK=\nSEBK=\n" + extrasScript(DefaultsFile("72"), body)
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, _ := os.ReadFile(df); string(b) != DefaultsFile("72") {
		t.Errorf("defaults file: %q", b)
	}
	if b, _ := os.ReadFile(se); string(b) != body+"" && string(b) != body {
		t.Errorf("snippet: %q want %q", b, body)
	}
	if bk, _ := filepath.Glob(filepath.Join(dir, "bak", "drupal.conf.bak-*")); len(bk) != 1 {
		t.Errorf("the snippet must be backed up first: %v", bk)
	}
}

func TestSetIni(t *testing.T) {
	in := "[PHP]\n;memory_limit = 128M\nmemory_limit = 128M\nupload_max_filesize = 2M\n;date.timezone =\n"
	out := SetIni(in, "memory_limit", "256M")
	if !strings.Contains(out, "\nmemory_limit = 256M\n") || strings.Count(out, "memory_limit") != 2 || !strings.Contains(out, ";memory_limit = 128M") {
		t.Errorf("active line should change, comment stay:\n%s", out)
	}
	if out = SetIni(in, "date.timezone", "UTC"); !strings.Contains(out, "\ndate.timezone = UTC\n") || strings.Contains(out, ";date.timezone") {
		t.Errorf("comment should activate:\n%s", out)
	}
	if out = SetIni(in, "max_input_vars", "5000"); !strings.HasSuffix(out, "max_input_vars = 5000\n") {
		t.Errorf("should append:\n%q", out)
	}
	if SetIni(in, "upload_max_filesize", "2M") != in {
		t.Error("same value must be a no-op")
	}
}

func TestPHPIniScript(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	stub := func(name, body string) {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	}
	// the fake php complains when the ini file contains BAD
	stub("php", `grep -q BAD "$2" && echo "PHP: syntax error in $2" || echo ok`)
	stub("php-fpm", `exit 0`)
	stub("systemctl", `echo "systemctl $*" >> `+dir+`/calls`)
	run := func(content string) (string, string) {
		ini, nw := filepath.Join(dir, "php.ini"), filepath.Join(dir, "new.ini")
		os.WriteFile(ini, []byte("memory_limit = 128M\n"), 0o644)
		os.WriteFile(nw, []byte(content), 0o644)
		os.Remove(filepath.Join(dir, "calls"))
		cmd := exec.Command("sh", "-c", PHPIniScript(ini, nw, filepath.Join(dir, "bk")))
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		b, _ := os.ReadFile(ini)
		calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if (err == nil) != (strings.Contains(content, "BAD") == false) {
			t.Errorf("content %q: err=%v\n%s", content, err, out)
		}
		return string(b), string(calls)
	}
	if got, calls := run("memory_limit = 256M\n"); got != "memory_limit = 256M\n" || !strings.Contains(calls, "reload php-fpm") {
		t.Errorf("good file: got %q calls %q", got, calls)
	}
	if got, calls := run("memory_limit = BAD\n"); got != "memory_limit = 128M\n" || calls != "" {
		t.Errorf("bad file must be restored, no reload: got %q calls %q", got, calls)
	}
}
