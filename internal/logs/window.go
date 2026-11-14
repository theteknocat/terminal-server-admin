package logs

import (
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Window returns the entries of every nginx log (the main access/error logs and each site's own) between from and to
// that keep accepts, newest first. complete is false when a log was too big to scan back that far.
// It reads through a fresh Files so it never disturbs what the Logs screen has open.
func Window(f Feed, from, to time.Time, keep func(Entry) bool) (out []Entry, complete bool) {
	in := func(e Entry) bool { return !e.Time.Before(from) && !e.Time.After(to) && keep(e) }
	complete = true
	switch f := f.(type) {
	case *Files:
		g := &Files{Dir: f.Dir}
		names, _ := filepath.Glob(filepath.Join(f.Dir, "*.log"))
		for _, p := range names {
			name := strings.TrimSuffix(filepath.Base(p), ".log")
			s := source{name: name, parse: ParseAccess}
			switch {
			case strings.HasSuffix(name, "error"):
				s.parse = ParseError
			case !strings.HasSuffix(name, "access"):
				continue
			}
			if i := strings.LastIndexByte(name, '.'); i > 0 { // example.com.access: that site's own file
				s.site = name[:i]
			}
			c := newCursor(g, s, false)
			g.spent = 0
			for {
				e, ok := c.head()
				if !ok || e.Time.Before(from) {
					complete = complete && (ok || c.done)
					break
				}
				c.buf = c.buf[1:]
				if in(e) {
					out = append(out, e)
				}
			}
			if c.cur != nil {
				c.cur.close()
			}
		}
	case *mem:
		if f.load() != nil {
			return nil, false
		}
		for _, e := range f.cache {
			if in(e) {
				out = append(out, e)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, complete
}
