package logs

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"strings"
)

// Tally counts a site's entries by the things the filters care about, so the screen can say "40-52 of 18,204"
// before everything is loaded.
type Tally struct {
	Access, Error int    // Error also counts a server-wide log's entries (php-fpm, certbot)
	Noise         int    // of those, the noisy ones (php-fpm notices, certbot debug)
	Class         [4]int // access entries by status class 2xx..5xx
	N444          int    // 444s (counted in Class[2] too)
	Other         int    // access entries with a status outside 2xx..5xx
}

// Add counts one entry.
func (t *Tally) Add(e Entry) {
	switch e.Src {
	case "access":
		t.addStatus(e.Status)
	default:
		t.Error++
		if e.Noisy() {
			t.Noise++
		}
	}
}

func (t *Tally) addStatus(s int) {
	t.Access++
	if c := s/100 - 2; c >= 0 && c < 4 {
		t.Class[c]++
	} else {
		t.Other++
	}
	if s == 444 {
		t.N444++
	}
}

// quickStatus reads the status code out of an access line without parsing the whole line (0 if it can't).
func quickStatus(l string) int {
	i := strings.IndexByte(l, '"')
	if i < 0 {
		return 0
	}
	j := strings.IndexByte(l[i+1:], '"')
	if j < 0 || i+1+j+5 > len(l) {
		return 0
	}
	n := 0
	for _, c := range l[i+1+j+2 : i+1+j+5] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// Count tallies every entry of the query's site: its own files, and the lines of the main logs that match.
// It reads whole files (rotated ones too) and can run alongside Next; cancelled is polled so a stale count stops early.
func (f *Files) Count(q Query, cancelled func() bool) (Tally, error) {
	var t Tally
	srcs := f.sourcesFor(q)
	for _, x := range srcs {
		start := x.s.startOf()
		multi := x.s.start != nil || strings.HasSuffix(x.s.name, "error")
		for _, p := range f.files(f.dirOf(x.s), x.s.name) {
			if cancelled != nil && cancelled() {
				return t, nil
			}
			fh, err := os.Open(p)
			if err != nil {
				continue
			}
			var r io.Reader = fh
			if strings.HasSuffix(p, ".gz") {
				z, err := gzip.NewReader(fh)
				if err != nil {
					fh.Close()
					continue
				}
				r = z
			}
			countFile(r, x.s, x.filt, multi, start, q, &t, cancelled)
			fh.Close()
		}
	}
	return t, nil
}

func countFile(r io.Reader, s source, filt, isErr bool, start func(string) bool, q Query, t *Tally, cancelled func() bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var entry []string // the error entry being collected (it may span lines)
	flush := func() {
		if len(entry) == 0 {
			return
		}
		defer func() { entry = entry[:0] }()
		if !filt {
			if s.dir != "" { // a server-wide log: its entries are counted by level
				if es := parseLines(entry, s.parse); len(es) > 0 {
					t.Add(es[0])
				}
			} else {
				t.Error++
			}
			return
		}
		if q.Needle != "" && !anyContains(entry, q.Needle) {
			return
		}
		if es := parseLines(entry, s.parse); len(es) > 0 {
			e := es[0]
			e.Log = s.site
			if q.Match == nil || q.Match(e) {
				t.Error++
			}
		}
	}
	for n := 0; sc.Scan(); n++ {
		if n&0xffff == 0 && cancelled != nil && cancelled() {
			return
		}
		l := sc.Text()
		if isErr {
			if start(l) {
				flush()
			}
			entry = append(entry, l)
			continue
		}
		if !filt {
			t.addStatus(quickStatus(l))
			continue
		}
		if q.Needle != "" && !strings.Contains(l, q.Needle) {
			continue
		}
		if e, ok := s.parse(l); ok {
			e.Log = s.site
			if q.Match == nil || q.Match(e) {
				t.addStatus(e.Status)
			}
		}
	}
	if isErr {
		flush()
	}
}

// Status is the HTTP status of an access line (0 if it can't be read).
func Status(l string) int { return quickStatus(l) }
