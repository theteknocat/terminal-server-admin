package logs

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	acc  = `204.236.254.102 - - [02/Nov/2026:22:29:43 -0600] "GET / HTTP/2.0" 403 555 "-" "Mozilla/5.0 (X11; Linux x86_64) Chrome/151.0.0.0 Safari/537.36" "-"`
	accH = acc + ` "foobaz.peter-epp.dev"`
	errL = `2026/11/02 22:29:42 [error] 1553217#1553217: *30486 directory index of "/var/www/vhosts/foobar.peter-epp.dev/" is forbidden, client: 3.231.102.4, server: foobaz.peter-epp.dev, request: "GET / HTTP/2.0", host: "foobaz.peter-epp.dev"`
	emrg = `2026/11/02 22:06:38 [emerg] 1561601#1561601: unknown directive "foobar" in /etc/nginx/vhosts.d/foobaz.peter-epp.dev.conf:30`
)

func TestParseAccess(t *testing.T) {
	e, ok := ParseAccess(acc)
	if !ok || e.Status != 403 || e.Method != "GET" || e.Path != "/" || e.Client != "204.236.254.102" || e.Site != "" || e.Bytes != 555 || e.Referer != "" {
		t.Fatalf("%+v ok=%v", e, ok)
	}
	if e.Time.UTC().Format("15:04:05") != "04:29:43" { // -0600 -> UTC
		t.Errorf("time %v", e.Time)
	}
	e, ok = ParseAccess(accH)
	if !ok || e.Site != "foobaz.peter-epp.dev" || e.Forwarded != "" {
		t.Fatalf("host field: %+v", e)
	}
	// TLS junk sent to a plain port isn't "METHOD target PROTO"
	e, ok = ParseAccess(`1.2.3.4 - - [02/Nov/2026:22:29:43 -0600] "\x16\x03\x01" 400 157 "-" "-" "-"`)
	if !ok || e.Method != "" || e.Path != `\x16\x03\x01` || e.Status != 400 {
		t.Fatalf("junk request: %+v", e)
	}
	if _, ok := ParseAccess("not a log line"); ok {
		t.Error("garbage must not parse")
	}
}

func TestParseError(t *testing.T) {
	e, ok := ParseError(errL)
	if !ok || e.Level != "error" || e.Client != "3.231.102.4" || e.Site != "foobaz.peter-epp.dev" || e.Request != "GET / HTTP/2.0" || e.Host != "foobaz.peter-epp.dev" {
		t.Fatalf("%+v ok=%v", e, ok)
	}
	if !strings.HasPrefix(e.Msg, "directory index of") || strings.Contains(e.Msg, "client:") {
		t.Errorf("msg should stop before the key/values: %q", e.Msg)
	}
	e, ok = ParseError(emrg)
	if !ok || e.Level != "emerg" || e.Client != "" || !strings.Contains(e.Msg, ".conf:30") {
		t.Fatalf("no key/values: %+v", e)
	}
}

func write(t *testing.T, dir, name string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMergesAndReadsRotated(t *testing.T) {
	d := t.TempDir()
	write(t, d, "access.log", acc)
	write(t, d, "error.log", errL)
	// a rotated, gzipped access log from the day before
	old := strings.Replace(acc, "02/Nov", "01/Nov", 1)
	fh, _ := os.Create(filepath.Join(d, "access.log-20261101.gz"))
	z := gzip.NewWriter(fh)
	z.Write([]byte(old + "\n"))
	z.Close()
	fh.Close()

	f := &Files{Dir: d}
	es, err := f.Load(100)
	if err != nil || len(es) != 3 {
		t.Fatalf("got %d entries, err %v", len(es), err)
	}
	if es[0].Time.After(es[1].Time) || es[1].Time.After(es[2].Time) {
		t.Error("entries should be oldest first across both logs")
	}
	if es[1].Src != "error" { // 22:29:42 error sits between the old and new access lines
		t.Errorf("order: %s %s %s", es[0].Src, es[1].Src, es[2].Src)
	}
	es, _ = (&Files{Dir: d}).Load(1)
	if len(es) != 2 { // newest 1 per log
		t.Errorf("want 1 per log, got %d", len(es))
	}
}

func TestPollSeesAppendsAndRotation(t *testing.T) {
	d := t.TempDir()
	write(t, d, "access.log", acc)
	f := &Files{Dir: d}
	if _, err := f.Load(10); err != nil {
		t.Fatal(err)
	}
	if es, _ := f.Poll(); len(es) != 0 {
		t.Fatalf("nothing new yet, got %d", len(es))
	}
	fh, _ := os.OpenFile(filepath.Join(d, "access.log"), os.O_APPEND|os.O_WRONLY, 0)
	fh.WriteString(accH + "\n" + "half a li") // an unfinished last line must wait
	fh.Close()
	es, _ := f.Poll()
	if len(es) != 1 || es[0].Site != "foobaz.peter-epp.dev" {
		t.Fatalf("want the one complete new line, got %+v", es)
	}
	write(t, d, "access.log", acc) // rotation: smaller file than before
	if es, _ = f.Poll(); len(es) != 1 {
		t.Fatalf("after rotation the new file is read from the top, got %d", len(es))
	}
}

func TestLoadUnreadableDir(t *testing.T) {
	if _, err := (&Files{Dir: "/nonexistent-dir"}).Load(10); err != nil {
		t.Errorf("a missing directory is just no logs, got %v", err)
	}
}

func TestMultiLineErrorEntry(t *testing.T) {
	lines := []string{
		`2026/11/02 22:10:01 [error] 1#1: *9 FastCGI sent in stderr: "PHP message: Uncaught exception`,
		`Type: Slim\Exception\HttpNotFoundException`,
		`Code: 404`,
		`" while reading response header from upstream, client: 203.0.113.9, server: peter-epp.dev, request: "GET /api/x HTTP/2.0", upstream: "fastcgi://unix:/run/php-fpm/www.sock:", host: "peter-epp.dev"`,
		errL,
	}
	es := parseLines(lines, ParseError)
	if len(es) != 2 {
		t.Fatalf("continuation lines belong to the entry above: %d entries", len(es))
	}
	e := es[0]
	if e.Client != "203.0.113.9" || e.Site != "peter-epp.dev" || e.Request != "GET /api/x HTTP/2.0" || !strings.Contains(e.Upstream, "fastcgi") {
		t.Errorf("key/values on the last line must still be found: %+v", e)
	}
	if !strings.Contains(e.Msg, "Code: 404") || strings.Contains(e.Msg, "client:") || strings.Count(e.Raw, "\n") != 3 {
		t.Errorf("message/raw should span all the lines: %q", e.Msg)
	}
}

func TestPerSiteLogs(t *testing.T) {
	dir := t.TempDir()
	w := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	line := func(ip, path, host string) string {
		return ip + ` - - [03/Nov/2026:10:00:00 -0600] "GET ` + path + ` HTTP/1.1" 200 5 "-" "ua" "-" "` + host + `"` + "\n"
	}
	w("access.log", line("1.1.1.1", "/main", "x.test"))
	w("a.example.access.log", line("2.2.2.2", "/site", "a.example"))
	w("a.example.access.log-20261102", line("2.2.2.2", "/rotated", "old.example"))
	f := &Files{Dir: dir}
	es, err := f.Load(100)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range es {
		got[e.Path] = e.Log
	}
	if len(es) != 3 || got["/main"] != "" || got["/site"] != "a.example" || got["/rotated"] != "a.example" {
		t.Fatalf("entries should be tagged with the site of their file: %v", got)
	}
	// a site that starts logging later is picked up from its first byte
	w("b.example.access.log", line("3.3.3.3", "/new", "b.example"))
	more, _ := f.Poll()
	if len(more) != 1 || more[0].Log != "b.example" || more[0].Path != "/new" {
		t.Fatalf("a new per-site file should be polled: %+v", more)
	}
}
