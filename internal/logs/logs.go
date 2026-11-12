// Package logs reads and parses nginx's access and error logs (current and rotated) into one stream.
package logs

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Entry is one parsed log line. Access lines set Status/Method/Path/...; error lines set Level/Msg/...
type Entry struct {
	Time   time.Time
	Src    string // "access" or "error"
	Log    string // the site a per-site log file belongs to (from its name, e.g. example.com.access.log); "" = the main log
	Site   string // access: $host (only if the log_format has it); error: server:
	Client string
	Raw    string

	// access
	Status    int
	Method    string
	Path      string // request target, or the whole request line if it isn't "METHOD target PROTO"
	Proto     string
	Bytes     int64
	Referer   string
	Agent     string
	Forwarded string
	ReqTime   float64 // $request_time in seconds; HasTimes says whether the log format records it
	UpTime    float64 // $upstream_response_time (the first one, if there were several; 0 when "-")
	HasTimes  bool

	// error
	Level    string
	Msg      string
	Request  string
	Upstream string
	Host     string
}

var (
	accessRe = regexp.MustCompile(`^(\S+) - (\S+) \[([^\]]+)\] "([^"]*)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"(?: "([^"]*)")?(?: "([^"]*)")?(?: (\d+\.\d+) (-|\d[^ ,]*)(?:[ ,:].*)?)?\s*$`)
	errorRe  = regexp.MustCompile(`(?s)^(\d{4}/\d\d/\d\d \d\d:\d\d:\d\d) \[(\w+)\] \d+#\d+: (?:\*\d+ )?(.*)$`)
	kvRe     = regexp.MustCompile(`(client|server|request|upstream|host|referrer): ("[^"]*"|[^,]*)`)
)

func dash(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// ParseAccess parses a line in nginx's default "combined"-style format, optionally followed by "$host".
func ParseAccess(line string) (Entry, bool) {
	m := accessRe.FindStringSubmatch(line)
	if m == nil {
		return Entry{}, false
	}
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", m[3])
	if err != nil {
		return Entry{}, false
	}
	e := Entry{Time: t, Src: "access", Raw: line, Client: m[1], Referer: dash(m[7]), Agent: dash(m[8]), Forwarded: dash(m[9]), Site: dash(m[10])}
	if m[11] != "" {
		e.HasTimes = true
		e.ReqTime, _ = strconv.ParseFloat(m[11], 64)
		e.UpTime, _ = strconv.ParseFloat(m[12], 64) // "-" (static files) stays 0
	}
	e.Status, _ = strconv.Atoi(m[5])
	e.Bytes, _ = strconv.ParseInt(m[6], 10, 64)
	if p := strings.Fields(m[4]); len(p) == 3 {
		e.Method, e.Path, e.Proto = p[0], p[1], p[2]
	} else {
		e.Path = m[4] // malformed request (TLS probes, binary junk): show it as is
	}
	return e, true
}

// ParseError parses an nginx error log line, splitting off the trailing ", client: …, server: …" fields.
func ParseError(line string) (Entry, bool) {
	m := errorRe.FindStringSubmatch(line)
	if m == nil {
		return Entry{}, false
	}
	t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], time.Local)
	if err != nil {
		return Entry{}, false
	}
	e := Entry{Time: t, Src: "error", Raw: line, Level: m[2], Msg: m[3]}
	if i := strings.LastIndex(m[3], ", client: "); i >= 0 { // the key/values close the entry, which may span several lines
		e.Msg = m[3][:i]
		for _, kv := range kvRe.FindAllStringSubmatch(m[3][i:], -1) {
			v := strings.Trim(kv[2], `" `)
			switch kv[1] {
			case "client":
				e.Client = v
			case "server":
				e.Site = v
			case "request":
				e.Request = v
			case "upstream":
				e.Upstream = v
			case "host":
				e.Host = v
			case "referrer":
				e.Referer = v
			}
		}
	}
	return e, true
}

// Files reads logs from one directory (normally /var/log/nginx). It is not safe for concurrent use.
type Files struct {
	Dir        string
	FPMDir     string           // php-fpm's log directory ("" = no php-fpm log)
	CertbotDir string           // certbot's log directory ("" = no certbot log)
	off        map[string]int64 // current files: how far Poll has read

	q       Query
	live    []source // what Poll reads: the opened site's current files
	cursors []*cursor
	spent   int64 // bytes scanned by the current Next call
}

type source struct {
	name  string // file name without ".log": "access", "error", "example.com.access"
	site  string // "" for the main logs; the site (or "(php-fpm)", "(certbot)") for its own files
	parse func(string) (Entry, bool)
	dir   string                 // "" = the nginx log directory
	start func(line string) bool // a line that begins an entry; nil = nginx's rule for the file name
}

// Kinds of server-wide log besides nginx's, which the picker offers as "(php-fpm)" and "(certbot)".
const (
	KindFPM     = "php-fpm"
	KindCertbot = "certbot"
)

// KindSite is the picker name of a server-wide log.
func KindSite(kind string) string { return "(" + kind + ")" }

// srcFor lists what to read for a query: the nginx main logs (filtered) and the site's own files, or one
// server-wide log. filt marks the shared logs whose lines must be cut down to the site.
type srcFor struct {
	s    source
	filt bool
}

func (f *Files) sourcesFor(q Query) []srcFor {
	switch q.Kind {
	case KindFPM:
		return []srcFor{{source{name: "error", site: KindSite(KindFPM), parse: ParseFPM, dir: f.FPMDir, start: isFPMStart}, false}}
	case KindCertbot:
		return []srcFor{{source{name: "letsencrypt", site: KindSite(KindCertbot), parse: ParseCertbot, dir: f.CertbotDir, start: isCertbotStart}, false}}
	}
	out := []srcFor{{source{name: "access", parse: ParseAccess}, true}, {source{name: "error", parse: ParseError}, true}}
	if q.Site != "" {
		for _, k := range []struct {
			kind  string
			parse func(string) (Entry, bool)
		}{{"access", ParseAccess}, {"error", ParseError}} {
			if _, err := os.Stat(filepath.Join(f.Dir, q.Site+"."+k.kind+".log")); err == nil {
				out = append(out, srcFor{source{name: q.Site + "." + k.kind, site: q.Site, parse: k.parse}, false})
			}
		}
	}
	return out
}

// dirOf is where a source's files live.
func (f *Files) dirOf(s source) string {
	if s.dir != "" {
		return s.dir
	}
	return f.Dir
}

// startOf is the rule telling whether a line begins an entry.
func (s source) startOf() func(string) bool {
	switch {
	case s.start != nil:
		return s.start
	case strings.HasSuffix(s.name, "error"):
		return isErrorStart
	}
	return func(string) bool { return true }
}

// tag marks entries with the site of the per-site file they came from.
func tag(es []Entry, site string) []Entry {
	for i := range es {
		es[i].Log = site
	}
	return es
}

// parseLines turns lines into entries. A line that doesn't start an entry continues the previous one:
// nginx logs a PHP exception relayed from FastCGI as several lines under one timestamp.
func parseLines(lines []string, parse func(string) (Entry, bool)) []Entry {
	var es []Entry
	for _, l := range lines {
		if e, ok := parse(l); ok {
			es = append(es, e)
		} else if n := len(es); n > 0 && strings.TrimSpace(l) != "" {
			if e, ok := parse(es[n-1].Raw + "\n" + l); ok {
				es[n-1] = e
			}
		}
	}
	return es
}

// files lists name.log first, then rotated copies newest first.
func (f *Files) files(dir, name string) []string {
	cur := filepath.Join(dir, name+".log")
	rot, _ := filepath.Glob(filepath.Join(dir, name+".log-*"))
	more, _ := filepath.Glob(filepath.Join(dir, name+".log.*"))
	rot = append(rot, more...)
	sort.Sort(sort.Reverse(sort.StringSlice(rot))) // dateext names sort chronologically
	return append([]string{cur}, rot...)
}

// readLines returns the last lines of a (possibly gzipped) log and the byte offset it read up to.
func readLines(path string) ([]string, int64, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer fh.Close()
	var r io.Reader = fh
	var end int64
	if strings.HasSuffix(path, ".gz") {
		z, err := gzip.NewReader(fh)
		if err != nil {
			return nil, 0, err
		}
		r = io.LimitReader(z, maxTail*4)
	} else {
		end, _ = fh.Seek(0, io.SeekEnd)
		start := max(0, end-maxTail)
		fh.Seek(start, io.SeekStart)
		r = io.LimitReader(fh, end-start)
	}
	var lines []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if end > maxTail && len(lines) > 0 {
		lines = lines[1:] // the first line of a mid-file read is cut
	}
	return lines, end, nil
}

func sortByTime(es []Entry) {
	sort.SliceStable(es, func(i, j int) bool { return es[i].Time.Before(es[j].Time) })
}

// maxTail caps how much of one file readLines reads.
const maxTail = 8 << 20

var (
	fpmRe     = regexp.MustCompile(`(?s)^\[(\d\d-\w{3}-\d{4} \d\d:\d\d:\d\d)\] (\w+): (.*)$`)
	certbotRe = regexp.MustCompile(`(?s)^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d),\d+:(\w+):([^:]*):(.*)$`)
)

// ParseFPM parses a php-fpm master log line: "[01-Nov-2026 00:00:00] WARNING: [pool www] ...".
func ParseFPM(line string) (Entry, bool) {
	m := fpmRe.FindStringSubmatch(line)
	if m == nil {
		return Entry{}, false
	}
	t, err := time.ParseInLocation("02-Jan-2006 15:04:05", m[1], time.Local)
	if err != nil {
		return Entry{}, false
	}
	return Entry{Time: t, Src: KindFPM, Level: strings.ToLower(m[2]), Msg: strings.TrimSpace(m[3]), Raw: line}, true
}

// ParseCertbot parses a certbot log line: "2026-11-01 04:16:52,541:DEBUG:certbot._internal.main:message". Python
// tracebacks continue over several lines.
func ParseCertbot(line string) (Entry, bool) {
	m := certbotRe.FindStringSubmatch(line)
	if m == nil {
		return Entry{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
	if err != nil {
		return Entry{}, false
	}
	return Entry{Time: t, Src: KindCertbot, Level: strings.ToLower(m[2]), Msg: strings.TrimSpace(m[4]), Host: strings.TrimSpace(m[3]), Raw: line}, true
}

func isFPMStart(l string) bool {
	return len(l) > 22 && l[0] == '[' && l[3] == '-' && l[7] == '-' && l[12] == ' '
}

func isCertbotStart(l string) bool {
	return len(l) > 24 && l[4] == '-' && l[7] == '-' && l[10] == ' ' && l[13] == ':' && l[19] == ','
}

// Noisy reports an entry that a "quiet" view hides: php-fpm notices, certbot debug lines.
func (e Entry) Noisy() bool {
	return e.Src == KindFPM && e.Level == "notice" || e.Src == KindCertbot && e.Level == "debug"
}

// QuickTimes reads $request_time off the end of an access line without parsing the rest (ok is false when the log
// format does not record it, which is every line written before it was added).
func QuickTimes(l string) (reqTime float64, ok bool) {
	f := strings.Fields(l)
	for i := len(f) - 1; i >= 1 && i >= len(f)-6; i-- { // the upstream time can be several words ("0.004, 0.012")
		if v, err := strconv.ParseFloat(f[i-1], 64); err == nil && strings.Contains(f[i-1], ".") && !strings.HasSuffix(f[i-1], ",") && !strings.HasPrefix(f[i], "\"") && (f[i] == "-" || f[i][0] >= '0' && f[i][0] <= '9') {
			return v, true
		}
	}
	return 0, false
}
