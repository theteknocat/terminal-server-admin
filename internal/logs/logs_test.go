package logs

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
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

func openAll(t *testing.T, f *Files, q Query, n int) ([]Entry, bool) {
	t.Helper()
	if err := f.Open(q); err != nil {
		t.Fatal(err)
	}
	es, more, err := f.Next(n)
	if err != nil {
		t.Fatal(err)
	}
	return es, more
}

func TestOpenMergesAndReadsRotated(t *testing.T) {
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
	es, more := openAll(t, f, Query{}, 100)
	if len(es) != 3 || more {
		t.Fatalf("got %d entries, more %v", len(es), more)
	}
	if es[0].Time.Before(es[1].Time) || es[1].Time.Before(es[2].Time) {
		t.Error("entries should be newest first across both logs")
	}
	if es[1].Src != "error" { // 22:29:42 error sits between the old and new access lines
		t.Errorf("order: %s %s %s", es[0].Src, es[1].Src, es[2].Src)
	}
	es, more = openAll(t, &Files{Dir: d}, Query{}, 1)
	if len(es) != 1 || !more {
		t.Errorf("a page of 1 should leave more behind, got %d more %v", len(es), more)
	}
}

func TestPollSeesAppendsAndRotation(t *testing.T) {
	d := t.TempDir()
	write(t, d, "access.log", acc)
	f := &Files{Dir: d}
	openAll(t, f, Query{}, 10)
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

func TestOpenUnreadableDir(t *testing.T) {
	es, more := openAll(t, &Files{Dir: "/nonexistent-dir"}, Query{}, 10)
	if len(es) != 0 || more {
		t.Errorf("a missing directory is just no logs, got %d", len(es))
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
	w("access.log", line("1.1.1.1", "/main", "x.test")+line("1.1.1.1", "/oldmain", "a.example"))
	w("a.example.access.log", line("2.2.2.2", "/site", "a.example"))
	w("a.example.access.log-20261102", line("2.2.2.2", "/rotated", "old.example"))
	w("b.example.access.log", line("3.3.3.3", "/other", "b.example"))
	f := &Files{Dir: dir}
	es, _ := openAll(t, f, Query{Site: "a.example", Needle: "a.example", Match: func(e Entry) bool { return e.Site == "a.example" }}, 100)
	got := map[string]string{}
	for _, e := range es {
		got[e.Path] = e.Log
	}
	if len(es) != 3 || got["/oldmain"] != "" || got["/site"] != "a.example" || got["/rotated"] != "a.example" {
		t.Fatalf("only the site's own files and its matching main-log lines: %v", got)
	}
	hs, _ := f.Hosts()
	seen := map[Seen]bool{}
	for _, h := range hs {
		seen[h] = true
	}
	if !seen[Seen{Log: "a.example"}] || !seen[Seen{Log: "b.example"}] || !seen[Seen{Host: "x.test"}] {
		t.Errorf("hosts and per-site logs should be listed without loading everything: %v", hs)
	}
}

func TestPagingBackwardsFiltersWithoutLoadingEverything(t *testing.T) {
	d := t.TempDir()
	var acc, errs strings.Builder
	for i := 0; i < 12000; i++ { // well over one 256 KB chunk
		host := "other.test"
		if i%2 == 0 {
			host = "mine.test"
		}
		sec := i % 60
		min := (i / 60) % 60
		hr := i / 3600
		acc.WriteString(`1.1.1.1 - - [03/Nov/2026:` + pad2(hr) + ":" + pad2(min) + ":" + pad2(sec) + ` -0600] "GET /p` + strconv.Itoa(i) + ` HTTP/1.1" 200 5 "-" "ua" "-" "` + host + `"` + "\n")
	}
	for i := 0; i < 3000; i++ { // three-line entries: some straddle a chunk boundary
		sec := i % 60
		min := (i / 60) % 60
		errs.WriteString("2026/11/03 05:" + pad2(min) + ":" + pad2(sec) + ` [error] 1#1: *1 FastCGI sent in stderr: "PHP message: boom ` + strconv.Itoa(i) + "\nTrace line\nmore\" while reading response header, client: 1.1.1.1, server: mine.test, request: \"GET / HTTP/1.1\", host: \"mine.test\"\n")
	}
	write2 := func(name, body string) { os.WriteFile(filepath.Join(d, name), []byte(body), 0o644) }
	write2("access.log", acc.String())
	write2("error.log", errs.String())
	f := &Files{Dir: d}
	q := Query{Needle: "mine.test", Match: func(e Entry) bool { return e.Site == "mine.test" }}
	if err := f.Open(q); err != nil {
		t.Fatal(err)
	}
	var accN, errN int
	var last time.Time
	pages := 0
	for {
		es, more, err := f.Next(500)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, e := range es {
			if !last.IsZero() && e.Time.After(last) {
				t.Fatal("entries must come newest first across pages")
			}
			last = e.Time
			if e.Src == "access" {
				accN++
				if e.Site != "mine.test" {
					t.Fatal("other hosts must be filtered out")
				}
			} else {
				errN++
				if !strings.Contains(e.Raw, "Trace line") {
					t.Fatalf("a multi-line error entry lost its continuation lines: %q", e.Raw)
				}
			}
		}
		if !more {
			break
		}
	}
	if accN != 6000 || errN != 3000 || pages < 10 {
		t.Errorf("want every matching entry exactly once over several pages: access %d error %d pages %d", accN, errN, pages)
	}
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func TestCountMatchesWhatPagingReturns(t *testing.T) {
	d := t.TempDir()
	var acc, errs strings.Builder
	statuses := []string{"200", "404", "444", "500", "301"}
	for i := 0; i < 3000; i++ {
		host := "other.test"
		if i%3 == 0 {
			host = "mine.test"
		}
		acc.WriteString(`1.1.1.1 - - [03/Nov/2026:10:00:00 -0600] "GET /p HTTP/1.1" ` + statuses[i%5] + ` 5 "https://mine.test/ref" "ua" "-" "` + host + `"` + "\n")
	}
	for i := 0; i < 200; i++ {
		errs.WriteString(`2026/11/03 05:00:00 [error] 1#1: *1 boom` + "\nTrace\n" + `more, client: 1.1.1.1, server: mine.test, request: "GET / HTTP/1.1", host: "mine.test"` + "\n")
	}
	os.WriteFile(filepath.Join(d, "access.log"), []byte(acc.String()), 0o644)
	os.WriteFile(filepath.Join(d, "error.log"), []byte(errs.String()), 0o644)
	os.WriteFile(filepath.Join(d, "mine.test.access.log"), []byte(strings.Repeat(`1.1.1.1 - - [03/Nov/2026:11:00:00 -0600] "GET /own HTTP/1.1" 200 5 "-" "ua" "-" "mine.test"`+"\n", 50)), 0o644)
	f := &Files{Dir: d}
	q := Query{Site: "mine.test", Needle: "mine.test", Match: func(e Entry) bool { return e.Site == "mine.test" }}
	tl, err := f.Count(q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Open(q); err != nil {
		t.Fatal(err)
	}
	var want Tally
	for {
		es, more, _ := f.Next(300)
		for _, e := range es {
			want.Add(e)
		}
		if !more {
			break
		}
	}
	if tl != want {
		t.Errorf("the count must equal what paging returns (a referer naming the site must not count):\n count %+v\n paged %+v", tl, want)
	}
	if tl.Access != 1050 || tl.Error != 200 {
		t.Errorf("unexpected totals: %+v", tl)
	}
}

func TestServerWideLogs(t *testing.T) {
	d := t.TempDir()
	fpm, cb := filepath.Join(d, "fpm"), filepath.Join(d, "cb")
	os.MkdirAll(fpm, 0o755)
	os.MkdirAll(cb, 0o755)
	os.WriteFile(filepath.Join(fpm, "error.log"), []byte(`[03-Nov-2026 06:55:33] NOTICE: Terminating ...
[03-Nov-2026 06:55:52] WARNING: [pool www] ACL set, listen.owner = 'webuser' is ignored
[04-Nov-2026 06:44:30] NOTICE: fpm is running, pid 618
`), 0o644)
	os.WriteFile(filepath.Join(cb, "letsencrypt.log"), []byte(`2026-11-01 04:16:52,541:DEBUG:certbot._internal.main:certbot version: 3.1.0
2026-11-01 04:16:52,565:INFO:certbot.ocsp:Cannot extract OCSP URI from /etc/letsencrypt/live/x/cert.pem
2026-11-01 04:16:53,000:ERROR:certbot._internal.renewal:Failed to renew certificate x
Traceback (most recent call last):
  File "/usr/lib/python3.9/x.py", line 1, in <module>
ValueError: boom
2026-11-01 04:16:54,000:DEBUG:certbot._internal.main:done
`), 0o644)
	f := &Files{Dir: d, FPMDir: fpm, CertbotDir: cb}

	hs, _ := f.Hosts()
	got := map[string]bool{}
	for _, h := range hs {
		got[h.Log] = true
	}
	if !got["(php-fpm)"] || !got["(certbot)"] {
		t.Errorf("both server-wide logs should be offered: %v", hs)
	}

	es, more := openAll(t, f, Query{Kind: KindFPM}, 10)
	if len(es) != 3 || more || es[0].Level != "notice" || es[1].Level != "warning" || es[0].Log != "(php-fpm)" || !es[2].Time.Before(es[0].Time) {
		t.Fatalf("php-fpm entries, newest first: %+v", es)
	}
	if !strings.Contains(es[1].Msg, "[pool www] ACL set") || !es[0].Noisy() || es[1].Noisy() {
		t.Errorf("notices are the noise, warnings are not: %+v", es[1])
	}

	es, _ = openAll(t, f, Query{Kind: KindCertbot}, 10)
	if len(es) != 4 {
		t.Fatalf("the traceback belongs to the ERROR entry above it: %d entries", len(es))
	}
	var errE Entry
	for _, e := range es {
		if e.Level == "error" {
			errE = e
		}
	}
	if !strings.Contains(errE.Msg, "ValueError: boom") || strings.Count(errE.Raw, "\n") != 3 {
		t.Errorf("traceback lines should stay with the entry: %q", errE.Raw)
	}

	tl, _ := f.Count(Query{Kind: KindCertbot}, nil)
	if tl.Error != 4 || tl.Noise != 2 {
		t.Errorf("certbot tally: %+v", tl)
	}
	tl, _ = f.Count(Query{Kind: KindFPM}, nil)
	if tl.Error != 3 || tl.Noise != 2 {
		t.Errorf("php-fpm tally: %+v", tl)
	}
}

func TestAccessTimings(t *testing.T) {
	base := `1.2.3.4 - - [11/Nov/2026:19:00:00 -0600] "GET /x HTTP/1.1" 200 10 "-" "ua" "-"`
	for _, c := range []struct {
		line   string
		has    bool
		rt, up float64
		site   string
	}{
		{base, false, 0, 0, ""},
		{base + ` "a.example"`, false, 0, 0, "a.example"},
		{base + ` "a.example" 0.512 0.480`, true, 0.512, 0.48, "a.example"},
		{base + ` "a.example" 2.000 -`, true, 2, 0, "a.example"},
		{base + ` 0.250 0.250`, true, 0.25, 0.25, ""},
		{base + ` "a.example" 3.100 0.004, 3.090`, true, 3.1, 0.004, "a.example"},
	} {
		e, ok := ParseAccess(c.line)
		if !ok || e.HasTimes != c.has || e.ReqTime != c.rt || e.UpTime != c.up || e.Site != c.site {
			t.Errorf("%q: ok=%v %+v", c.line, ok, e)
		}
		rt, qok := QuickTimes(c.line)
		if qok != c.has || (c.has && rt != c.rt) {
			t.Errorf("QuickTimes %q = %v, %v", c.line, rt, qok)
		}
	}
}
