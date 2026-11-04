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

	// error
	Level    string
	Msg      string
	Request  string
	Upstream string
	Host     string
}

var (
	accessRe = regexp.MustCompile(`^(\S+) - (\S+) \[([^\]]+)\] "([^"]*)" (\d{3}) (\d+|-) "([^"]*)" "([^"]*)"(?: "([^"]*)")?(?: "([^"]*)")?\s*$`)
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
	Dir string
	off map[string]int64 // current files: how far Poll has read
}

type source struct {
	name  string // file name without ".log": "access", "error", "example.com.access"
	site  string // "" for the main logs
	parse func(string) (Entry, bool)
}

// sources are the main access/error logs plus every per-site <domain>.access.log / <domain>.error.log.
// It is looked up each time, so a site that starts logging while the screen is open is picked up.
func (f *Files) sources() []source {
	out := []source{{"access", "", ParseAccess}, {"error", "", ParseError}}
	for _, k := range []struct {
		kind  string
		parse func(string) (Entry, bool)
	}{{"access", ParseAccess}, {"error", ParseError}} {
		m, _ := filepath.Glob(filepath.Join(f.Dir, "*."+k.kind+".log"))
		sort.Strings(m)
		for _, p := range m {
			name := strings.TrimSuffix(filepath.Base(p), ".log")
			out = append(out, source{name, strings.TrimSuffix(name, "."+k.kind), k.parse})
		}
	}
	return out
}

// tag marks entries with the site of the per-site file they came from.
func tag(es []Entry, site string) []Entry {
	for i := range es {
		es[i].Log = site
	}
	return es
}

// maxTail caps how much of one file is read, so a huge log can't swamp a small server.
const maxTail = 8 << 20

// Load returns up to want of the newest entries per log, oldest first, reading rotated files
// (access.log-2026…, .gz) when the current one doesn't hold enough.
func (f *Files) Load(want int) ([]Entry, error) {
	f.off = map[string]int64{}
	var all []Entry
	var firstErr error
	found := false
	for _, s := range f.sources() {
		files := f.files(s.name)
		var got []Entry
		for i, p := range files {
			lines, end, err := readLines(p)
			if err != nil {
				if firstErr == nil && !os.IsNotExist(err) {
					firstErr = err
				}
				continue
			}
			found = true
			if i == 0 {
				f.off[p] = end
			}
			got = append(tag(parseLines(lines, s.parse), s.site), got...)
			if len(got) >= want {
				break
			}
		}
		if len(got) > want {
			got = got[len(got)-want:]
		}
		all = append(all, got...)
	}
	if !found && firstErr != nil {
		return nil, firstErr
	}
	sortByTime(all)
	return all, nil
}

// Poll returns entries appended since the last Load/Poll. If a log was rotated it restarts that file.
func (f *Files) Poll() ([]Entry, error) {
	if f.off == nil {
		f.off = map[string]int64{}
	}
	var all []Entry
	for _, s := range f.sources() {
		p := filepath.Join(f.Dir, s.name+".log")
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		off := f.off[p]
		if st.Size() < off {
			off = 0 // rotated underneath us
		}
		if st.Size() == off {
			continue
		}
		fh, err := os.Open(p)
		if err != nil {
			return all, err
		}
		fh.Seek(off, io.SeekStart)
		data, _ := io.ReadAll(io.LimitReader(fh, maxTail))
		fh.Close()
		if n := strings.LastIndexByte(string(data), '\n'); n >= 0 {
			data = data[:n+1] // never consume a half-written last line
		} else {
			continue
		}
		f.off[p] = off + int64(len(data))
		all = append(all, tag(parseLines(strings.Split(strings.TrimRight(string(data), "\n"), "\n"), s.parse), s.site)...)
	}
	sortByTime(all)
	return all, nil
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
func (f *Files) files(name string) []string {
	cur := filepath.Join(f.Dir, name+".log")
	rot, _ := filepath.Glob(filepath.Join(f.Dir, name+".log-*"))
	more, _ := filepath.Glob(filepath.Join(f.Dir, name+".log.*"))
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

// Feed is where the UI gets log entries: real files, fixtures or the demo generator.
type Feed interface {
	Load(want int) ([]Entry, error) // newest `want` per log, oldest first
	Poll() ([]Entry, error)         // entries added since the last Load/Poll
}
