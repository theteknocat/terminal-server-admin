// Package sample records one row of server signals per run (`tsa --sample`, from a systemd timer).
// It holds what sysstat lacks (php-fpm workers, web connections, requests and 5xx since the last run)
// plus load/memory/swap so the Overview graphs and the trigger checks need only this file.
package sample

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tsa/internal/logs"
	"tsa/internal/sys"
)

// Row is one sample. Memory and swap are MB.
type Row struct {
	T     int64    `json:"t"` // unix seconds
	Load  float64  `json:"load"`
	Mem   uint64   `json:"mem"`              // MemAvailable
	Swap  uint64   `json:"swap"`             // swap in use
	FPM   int      `json:"fpm"`              // php-fpm worker processes (the pool's children)
	Conns int      `json:"conns"`            // established TCP connections on ports 80 and 443
	Reqs  int      `json:"reqs"`             // access lines since the previous sample
	E5xx  int      `json:"e5xx"`             // of those, status 5xx
	Slow  int      `json:"slow,omitempty"`   // of those, taking SlowSecs or more (needs $request_time in the log format)
	DB    int      `json:"db,omitempty"`     // MariaDB: 1 answered, -1 did not answer in time, absent = no MariaDB (or a fixture run)
	DBRun int      `json:"dbrun,omitempty"`  // Threads_running
	DBCon int      `json:"dbcon,omitempty"`  // Threads_connected
	DBLck int      `json:"dblock,omitempty"` // InnoDB row lock waits happening now
	Down  []string `json:"down,omitempty"`   // installed services with no master process: "nginx", "php-fpm"
}

// SlowSecs is the request time from which a request counts as slow.
const SlowSecs = 2.0

// Keep is how many days of sample files are kept.
const Keep = 30

// maxRead caps what one run reads from one log (a huge backlog is skipped, not slurped into RAM).
const maxRead = 32 << 20

// Dirs are the places Run touches; Root prefixes all of them (fixtures).
type Dirs struct {
	Root, Data, Logs, Proc string
	FPMLog                 string // php-fpm log directory
	NoDB                   bool   // skip the MariaDB query (fixtures)
}

// Default is the live server.
func Default(root string) Dirs {
	return Dirs{Root: root, Data: "/var/lib/tsa", Logs: "/var/log/nginx", Proc: "/proc", FPMLog: "/var/log/php-fpm", NoDB: root != ""}
}

func (d Dirs) p(s string) string { return filepath.Join(d.Root, s) }

// Run takes one sample, appends it to today's file and prunes old files.
func Run(d Dirs, now time.Time) (Row, error) {
	data := d.p(d.Data)
	r, m, st, err := gather(d, now)
	if err != nil {
		return r, err
	}
	line, _ := json.Marshal(r)
	f, err := os.OpenFile(filepath.Join(data, "samples-"+now.Format("20060102")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return r, err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		maybeSnapshot(d, r, m, st, now)
	}
	prune(data, now)
	return r, err
}

// gather takes the readings of one sample.
func gather(d Dirs, now time.Time) (r Row, m sys.Metrics, st logStats, err error) {
	data := d.p(d.Data)
	if err = os.MkdirAll(data, 0o755); err != nil {
		return
	}
	m = readMetrics()
	r = Row{T: now.Unix(), Load: m.Load[0], Mem: (m.MemTotal - m.MemUsed) >> 20, Swap: m.SwapUsed >> 20}
	proc := d.p(d.Proc)
	ps := scanProcs(proc)
	r.FPM = ps.workers
	r.Down = ps.down(d)
	r.Conns = countConns(proc)
	st = countLogs(filepath.Join(data, "state.json"), d.p(d.Logs))
	r.Reqs, r.E5xx, r.Slow = st.reqs, st.e5xx, st.slow
	if !d.NoDB {
		r.DB, r.DBRun, r.DBCon, r.DBLck = dbQuery()
	}
	return
}

// TakeNow writes a snapshot right away, whatever the triggers say ("tsa --snapshot"), and returns its path.
// It reads the web logs like a sample does, so the next sample counts only what came after.
func TakeNow(d Dirs, now time.Time) (string, error) {
	r, m, st, err := gather(d, now)
	if err != nil {
		return "", err
	}
	if err := writeSnapshot(d, r, m, []string{"taken by hand (tsa --snapshot)"}, st, now); err != nil {
		return "", err
	}
	return filepath.Join(d.p(d.Data), "snapshots", "snap-"+now.Format("20060102-150405")+".txt"), nil
}

// readMetrics is swapped in tests, which must not depend on the machine they run on.
var readMetrics = sys.ReadMetrics

// procs is what one pass over /proc found.
type procs struct {
	seen       int  // process directories read (0 = /proc is not there: a fixture)
	workers    int  // php-fpm pool children
	nginx, fpm bool // a master process exists
}

func scanProcs(proc string) (ps procs) {
	ents, _ := os.ReadDir(proc)
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		ps.seen++
		switch {
		case bytes.HasPrefix(b, []byte("php-fpm: pool ")):
			ps.workers++
		case bytes.HasPrefix(b, []byte("php-fpm: master process")):
			ps.fpm = true
		case bytes.HasPrefix(b, []byte("nginx: master process")):
			ps.nginx = true
		}
	}
	return
}

// down names the services that are installed but have no master process. Nothing is said when /proc could not be read.
func (ps procs) down(d Dirs) (out []string) {
	if ps.seen == 0 {
		return nil
	}
	for _, s := range []struct {
		name, bin string
		up        bool
	}{{"nginx", "/usr/sbin/nginx", ps.nginx}, {"php-fpm", "/usr/sbin/php-fpm", ps.fpm}} {
		if _, err := os.Stat(d.p(s.bin)); err == nil && !s.up {
			out = append(out, s.name)
		}
	}
	return
}

// countConns counts ESTABLISHED sockets whose local port is 80 or 443 (/proc/net/tcp and tcp6, state 01).
func countConns(proc string) int {
	n := 0
	for _, name := range []string{"tcp", "tcp6"} {
		b, _ := os.ReadFile(filepath.Join(proc, "net", name))
		for _, ln := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(ln)
			if len(f) < 4 || f[3] != "01" {
				continue
			}
			if i := strings.LastIndexByte(f[1], ':'); i >= 0 {
				if p, _ := strconv.ParseUint(f[1][i+1:], 16, 32); p == 80 || p == 443 {
					n++
				}
			}
		}
	}
	return n
}

type pos struct {
	Ino uint64 `json:"ino"`
	Off int64  `json:"off"`
}

// logStats is what one run found in the web logs' new lines.
type logStats struct {
	reqs, e5xx, slow int
	tops5xx          map[string]int // "status site METHOD path" -> count
	topsSlow         map[string]slowInfo
}

type slowInfo struct {
	n   int
	max float64
}

// countLogs counts the lines each current *access.log gained since the last run. State is the
// inode + offset per file; the first ever run only records the ends (no backlog counted).
// ponytail: a log rotated between two runs loses its last minute (the old file is not re-read).
func countLogs(statePath, dir string) (st logStats) {
	st.tops5xx, st.topsSlow = map[string]int{}, map[string]slowInfo{}
	saved := map[string]pos{}
	b, err := os.ReadFile(statePath)
	first := err != nil
	_ = json.Unmarshal(b, &saved)
	files, _ := filepath.Glob(filepath.Join(dir, "*access.log"))
	next := map[string]pos{}
	for _, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		ino := fi.Sys().(*syscall.Stat_t).Ino
		old, seen := saved[p]
		if !seen && first {
			next[p] = pos{ino, fi.Size()}
			continue
		}
		off := old.Off
		if !seen || old.Ino != ino || off > fi.Size() { // new or rotated file: from the start
			off = 0
		}
		if fi.Size()-off > maxRead {
			off = fi.Size() - maxRead
		}
		chunk := readAt(p, off, fi.Size()-off)
		end := bytes.LastIndexByte(chunk, '\n') + 1 // a half-written last line waits for the next run
		for _, ln := range strings.Split(string(chunk[:end]), "\n") {
			if s := logs.Status(ln); s != 0 {
				st.reqs++
				rt, timed := logs.QuickTimes(ln)
				slow := timed && rt >= SlowSecs
				if slow {
					st.slow++
				}
				if s >= 500 {
					st.e5xx++
				}
				if s >= 500 || slow {
					if e, ok := logs.ParseAccess(ln); ok {
						p, _, _ := strings.Cut(e.Path, "?") // the query string can hold anything
						if s >= 500 {
							st.tops5xx[fmt.Sprintf("%d %s %s %s", s, e.Site, e.Method, p)]++
						}
						if slow {
							k := fmt.Sprintf("%s %s %s", e.Site, e.Method, p)
							v := st.topsSlow[k]
							st.topsSlow[k] = slowInfo{v.n + 1, max(v.max, rt)}
						}
					}
				}
			}
		}
		next[p] = pos{ino, off + int64(end)}
	}
	if out, err := json.Marshal(next); err == nil {
		// write then rename, so a kill mid-write can't leave a half-written state file
		if os.WriteFile(statePath+".tmp", out, 0o644) == nil {
			_ = os.Rename(statePath+".tmp", statePath)
		}
	}
	return
}

func readAt(path string, off, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	got, _ := f.ReadAt(buf, off)
	return buf[:got]
}

func prune(dir string, now time.Time) {
	snaps, _ := filepath.Glob(filepath.Join(dir, "snapshots", "snap-*.txt"))
	scut := "snap-" + now.AddDate(0, 0, -Keep).Format("20060102")
	for _, p := range snaps {
		if filepath.Base(p) < scut {
			_ = os.Remove(p)
		}
	}
	cut := "samples-" + now.AddDate(0, 0, -Keep).Format("20060102") + ".jsonl"
	old, _ := filepath.Glob(filepath.Join(dir, "samples-*.jsonl"))
	sort.Strings(old)
	for _, p := range old {
		if filepath.Base(p) < cut {
			_ = os.Remove(p)
		}
	}
}

// dbQuery asks MariaDB for three status counters over the root socket (no password). It gives up after 5 s,
// so a clogged server cannot hang the sampler; that itself is recorded (db = -1).
// ponytail: one client process per run; a persistent connection would be cheaper but is more to keep alive.
var dbQuery = func() (state, run, con, lock int) {
	if _, err := exec.LookPath("mariadb"); err != nil {
		return 0, 0, 0, 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "mariadb", "-N", "-B", "-e",
		"SHOW GLOBAL STATUS WHERE Variable_name IN ('Threads_running','Threads_connected','Innodb_row_lock_current_waits')").Output()
	if err != nil {
		return -1, 0, 0, 0
	}
	run, con, lock = parseDB(string(out))
	return 1, run, con, lock
}

// parseDB reads the "name<TAB>value" lines of SHOW GLOBAL STATUS.
func parseDB(out string) (run, con, lock int) {
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) != 2 {
			continue
		}
		n, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "Threads_running":
			run = n
		case "Threads_connected":
			con = n
		case "Innodb_row_lock_current_waits":
			lock = n
		}
	}
	return
}

// FPMMax is php-fpm's pm.max_children from the pool file (0 = unknown).
func FPMMax(root string) int {
	b, _ := os.ReadFile(filepath.Join(root, "/etc/php-fpm.d/www.conf"))
	m := regexp.MustCompile(`(?m)^\s*pm\.max_children\s*=\s*(\d+)`).FindSubmatch(b)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(string(m[1]))
	return n
}
