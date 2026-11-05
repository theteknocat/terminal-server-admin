package logs

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Query picks the entries of one site out of the logs. The site's own per-site files are read whole; the shared
// main logs hold every site, so their lines are cut down first by Needle (a cheap substring test on the raw line,
// done before any parsing) and then by Match.
type Query struct {
	Site   string
	Needle string           // main-log lines must contain it ("" = no prefilter)
	Match  func(Entry) bool // the final test for main-log entries (nil = keep all)
}

// Seen is a (per-site log, hostname) pair found without loading the logs; either part may be empty.
type Seen struct{ Log, Host string }

// Feed is where the UI gets log entries: real files, fixtures or the demo generator.
type Feed interface {
	Open(q Query) error                                  // start reading one site, newest entries first
	Next(n int) ([]Entry, bool, error)                   // the next n older entries, newest first; false = nothing older is left
	Poll() ([]Entry, error)                              // entries added to the opened site since Open/Poll, oldest first
	Hosts() ([]Seen, error)                              // sites and hosts seen in a quick look at the recent logs
	Count(q Query, cancelled func() bool) (Tally, error) // how many entries the site has in all, by kind
}

// Loader is the simple whole-list feed the demo and the tests use; Mem makes a Feed of one.
type Loader interface {
	Load(want int) ([]Entry, error) // newest `want` per log, oldest first
	Poll() ([]Entry, error)         // entries added since the last Load/Poll
}

const (
	chunk     = 256 << 10 // bytes read per step when going backwards through a file
	scanLimit = 48 << 20  // bytes scanned per Next call before it hands back what it has
	hostScan  = 4 << 20   // bytes of the main access log looked at for Hosts
)

// cursor walks one log (the current file, then its rotated files) from the newest line backwards.
type cursor struct {
	f     *Files
	src   source
	start func(line string) bool // a line that begins an entry (error entries continue over several lines)
	filt  bool                   // main log: apply the query's prefilter
	files []string
	fi    int
	cur   *backFile
	buf   []Entry // newest first
	done  bool
}

// backFile reads a file from its end in chunks.
type backFile struct {
	fh    *os.File
	pos   int64    // bytes before this offset are unread
	rem   []byte   // the partial first line of the chunk read last (its head lies earlier in the file)
	carry []string // lines at the front of that chunk that continue an entry starting earlier
	lines []string // a gzip file is read whole: its lines, consumed from the end
	gz    bool
}

func newCursor(f *Files, s source, filt bool) *cursor {
	c := &cursor{f: f, src: s, filt: filt, files: f.files(s.name)}
	c.start = func(string) bool { return true }
	if strings.HasSuffix(s.name, "error") {
		c.start = isErrorStart
	}
	return c
}

// isErrorStart is a cheap test for nginx's "2026/11/05 10:12:13 [error] ..." line start.
func isErrorStart(l string) bool {
	return len(l) > 20 && l[4] == '/' && l[7] == '/' && l[10] == ' ' && l[13] == ':'
}

func (c *cursor) open() bool {
	for c.fi < len(c.files) {
		p := c.files[c.fi]
		c.fi++
		fh, err := os.Open(p)
		if err != nil {
			continue
		}
		b := &backFile{fh: fh}
		if strings.HasSuffix(p, ".gz") {
			z, err := gzip.NewReader(fh)
			if err != nil {
				fh.Close()
				continue
			}
			data, _ := io.ReadAll(io.LimitReader(z, 128<<20))
			fh.Close()
			b.gz, b.lines = true, strings.Split(strings.TrimRight(string(data), "\n"), "\n")
			c.f.spent += int64(len(data))
		} else {
			end, _ := fh.Seek(0, io.SeekEnd)
			b.pos = end
		}
		c.cur = b
		return true
	}
	return false
}

// fill reads backwards until the buffer holds an entry or the logs are exhausted (or the scan budget is spent).
func (c *cursor) fill() {
	for len(c.buf) == 0 && !c.done {
		if c.f.spent > scanLimit {
			return
		}
		if c.cur == nil && !c.open() {
			c.done = true
			return
		}
		lines, atStart := c.cur.step(c.f)
		c.group(lines, atStart)
		if atStart {
			c.cur.close()
			c.cur = nil
		}
	}
}

func (b *backFile) close() {
	if b.fh != nil {
		b.fh.Close()
	}
}

// step returns the next older complete lines (oldest first), including any carried over, and whether the start of
// the file was reached.
func (b *backFile) step(f *Files) ([]string, bool) {
	if b.gz {
		l := b.lines
		b.lines = nil
		return l, true
	}
	from := max(0, b.pos-chunk)
	buf := make([]byte, b.pos-from)
	n, _ := b.fh.ReadAt(buf, from)
	buf = append(buf[:n], b.rem...)
	f.spent += int64(n)
	b.pos = from
	text := string(buf)
	var lines []string
	if from > 0 { // the first line is partial: keep it for the next, earlier chunk
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			b.rem = []byte(text)
			return nil, false
		}
		b.rem, text = []byte(text[:i]), text[i+1:]
	} else {
		b.rem = nil
	}
	lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}
	lines = append(lines, b.carry...)
	b.carry = nil
	return lines, from == 0
}

// group turns lines (oldest first) into entries and pushes the matching ones, newest first, onto the buffer.
// Lines before the first entry start continue an entry that begins earlier: they wait in carry.
func (c *cursor) group(lines []string, atStart bool) {
	first := -1
	for i, l := range lines {
		if c.start(l) {
			first = i
			break
		}
	}
	if first < 0 {
		first = len(lines)
	}
	if !atStart && first > 0 {
		c.cur.carry = append([]string(nil), lines[:first]...)
	}
	lines = lines[first:]
	var ents [][]string
	for _, l := range lines {
		if c.start(l) || len(ents) == 0 {
			ents = append(ents, []string{l})
		} else {
			ents[len(ents)-1] = append(ents[len(ents)-1], l)
		}
	}
	q := c.f.q
	for i := len(ents) - 1; i >= 0; i-- {
		if c.filt && q.Needle != "" && !anyContains(ents[i], q.Needle) {
			continue
		}
		es := parseLines(ents[i], c.src.parse)
		if len(es) == 0 {
			continue
		}
		e := es[0]
		e.Log = c.src.site
		if c.filt && q.Match != nil && !q.Match(e) {
			continue
		}
		c.buf = append(c.buf, e)
	}
}

func anyContains(lines []string, needle string) bool {
	for _, l := range lines {
		if strings.Contains(l, needle) {
			return true
		}
	}
	return false
}

func (c *cursor) head() (Entry, bool) {
	c.fill()
	if len(c.buf) == 0 {
		return Entry{}, false
	}
	return c.buf[0], true
}

// Open starts reading one site: the main access and error logs (filtered) and the site's own per-site files.
func (f *Files) Open(q Query) error {
	for _, c := range f.cursors {
		if c.cur != nil {
			c.cur.close()
		}
	}
	f.q, f.cursors, f.live, f.off = q, nil, nil, map[string]int64{}
	srcs := []struct {
		s    source
		filt bool
	}{{source{"access", "", ParseAccess}, true}, {source{"error", "", ParseError}, true}}
	if q.Site != "" {
		for _, k := range []struct {
			kind  string
			parse func(string) (Entry, bool)
		}{{"access", ParseAccess}, {"error", ParseError}} {
			if _, err := os.Stat(filepath.Join(f.Dir, q.Site+"."+k.kind+".log")); err == nil {
				srcs = append(srcs, struct {
					s    source
					filt bool
				}{source{q.Site + "." + k.kind, q.Site, k.parse}, false})
			}
		}
	}
	for _, x := range srcs {
		f.cursors = append(f.cursors, newCursor(f, x.s, x.filt))
		f.live = append(f.live, x.s)
		p := filepath.Join(f.Dir, x.s.name+".log")
		if st, err := os.Stat(p); err == nil {
			f.off[p] = st.Size()
		}
	}
	return nil
}

// Next merges the sources newest first.
func (f *Files) Next(n int) ([]Entry, bool, error) {
	f.spent = 0
	var out []Entry
	for len(out) < n {
		best, at := Entry{}, -1
		for i, c := range f.cursors {
			if e, ok := c.head(); ok && (at < 0 || e.Time.After(best.Time)) {
				best, at = e, i
			}
		}
		if at < 0 {
			break
		}
		f.cursors[at].buf = f.cursors[at].buf[1:]
		out = append(out, best)
	}
	more := false
	for _, c := range f.cursors {
		if !c.done || len(c.buf) > 0 {
			more = true
		}
	}
	return out, more, nil
}

// Poll reads what was appended to the opened site's current files since the last call.
func (f *Files) Poll() ([]Entry, error) {
	var all []Entry
	for _, s := range f.live {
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
		data, _ := io.ReadAll(io.LimitReader(fh, 8<<20))
		fh.Close()
		n := strings.LastIndexByte(string(data), '\n')
		if n < 0 {
			continue
		}
		data = data[:n+1] // never consume a half-written last line
		f.off[p] = off + int64(len(data))
		filt := s.site == ""
		for _, e := range parseLines(strings.Split(strings.TrimRight(string(data), "\n"), "\n"), s.parse) {
			e.Log = s.site
			if filt && (f.q.Needle != "" && !strings.Contains(e.Raw, f.q.Needle) || f.q.Match != nil && !f.q.Match(e)) {
				continue
			}
			all = append(all, e)
		}
	}
	sortByTime(all)
	return all, nil
}

// Hosts lists the sites that have their own log files and the hosts in the tail of the main access log.
func (f *Files) Hosts() ([]Seen, error) {
	var out []Seen
	m, _ := filepath.Glob(filepath.Join(f.Dir, "*.access.log"))
	sort.Strings(m)
	for _, p := range m {
		out = append(out, Seen{Log: strings.TrimSuffix(filepath.Base(p), ".access.log")})
	}
	fh, err := os.Open(filepath.Join(f.Dir, "access.log"))
	if err != nil {
		return out, nil
	}
	defer fh.Close()
	end, _ := fh.Seek(0, io.SeekEnd)
	from := max(0, end-hostScan)
	buf := make([]byte, end-from)
	n, _ := fh.ReadAt(buf, from)
	seen := map[string]bool{}
	text := string(buf[:n])
	if from > 0 {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	for _, l := range strings.Split(text, "\n") {
		if e, ok := ParseAccess(l); ok && !seen[e.Site] {
			seen[e.Site] = true
			out = append(out, Seen{Host: e.Site})
		}
	}
	return out, nil
}

// Mem adapts a Loader (the demo generator, a test double) to a Feed: it loads everything once and pages through it.
func Mem(l Loader) Feed { return &mem{l: l} }

type mem struct {
	l     Loader
	cache []Entry // oldest first, loaded once
	all   []Entry // the opened site, newest first
	q     Query
	pos   int
	ready bool
}

func (m *mem) load() error {
	if m.ready {
		return nil
	}
	es, err := m.l.Load(1 << 30)
	m.cache, m.ready = es, err == nil
	return err
}

// in: a per-site file's entries belong to that site; main-log entries go by the query's Match.
func (m *mem) in(e Entry) bool {
	if e.Log != "" {
		return e.Log == m.q.Site
	}
	return m.q.Match == nil || m.q.Match(e)
}

func (m *mem) Open(q Query) error {
	m.q, m.pos, m.all = q, 0, nil
	if err := m.load(); err != nil {
		return err
	}
	for i := len(m.cache) - 1; i >= 0; i-- {
		if m.in(m.cache[i]) {
			m.all = append(m.all, m.cache[i])
		}
	}
	return nil
}

func (m *mem) Next(n int) ([]Entry, bool, error) {
	end := min(len(m.all), m.pos+n)
	out := m.all[m.pos:end]
	m.pos = end
	return out, m.pos < len(m.all), nil
}

func (m *mem) Poll() ([]Entry, error) {
	es, err := m.l.Poll()
	var out []Entry
	for _, e := range es {
		if m.in(e) {
			out = append(out, e)
		}
	}
	return out, err
}

func (m *mem) Hosts() ([]Seen, error) {
	if err := m.load(); err != nil {
		return nil, err
	}
	seen := map[Seen]bool{}
	var out []Seen
	for _, e := range m.cache {
		if s := (Seen{Log: e.Log, Host: e.Site}); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *mem) Count(q Query, cancelled func() bool) (Tally, error) {
	var t Tally
	if err := m.load(); err != nil {
		return t, err
	}
	old := m.q
	m.q = q
	for _, e := range m.cache {
		if m.in(e) {
			t.Add(e)
		}
	}
	m.q = old
	return t, nil
}
