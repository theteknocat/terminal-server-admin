package sample

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tsa/internal/clean"
	"tsa/internal/sys"
)

// A snapshot is a text file written when a sample shows trouble: who was using the memory and CPU, which URLs threw 5xx,
// what MariaDB was doing, the recent error logs. How much work it does depends on how the server is doing right now:
// a healthy server gets everything with generous timeouts; a struggling one gets the cheap parts only, at low priority,
// and the file says what was skipped.

// Level is how much the server can spare for a snapshot.
type Level int

const (
	Relaxed Level = iota // plenty of memory and CPU: everything, long timeouts
	Careful              // tight: everything, short timeouts, low priority
	Minimal              // struggling: only what /proc and the log files give, lowest priority
)

func (l Level) String() string { return [...]string{"relaxed", "careful", "minimal"}[l] }

// levelFor judges the server from the same numbers the sample holds.
func levelFor(m sys.Metrics) Level {
	avail := m.MemTotal - m.MemUsed
	mb := avail >> 20
	cpus := float64(max(1, m.CPUs))
	switch {
	case mb < lowMem, m.Load[0] >= 2*cpus, m.SwapTotal > 0 && m.SwapUsed*10 > m.SwapTotal*9 && mb < 200:
		return Minimal
	case mb < 300, avail*4 < m.MemTotal, m.Load[0] >= cpus:
		return Careful
	}
	return Relaxed
}

type profile struct {
	timeout   time.Duration // for each command that is run
	lines     int           // log lines per file
	procs     int           // processes per list
	cpuWindow bool          // measure CPU over a second (needs the wait)
	commands  bool          // run journalctl and the MariaDB client at all
	nice      int
}

func profileFor(l Level) profile {
	switch l {
	case Minimal:
		return profile{2 * time.Second, 10, 5, false, false, 19}
	case Careful:
		return profile{5 * time.Second, 20, 10, true, true, 10}
	}
	return profile{20 * time.Second, 40, 15, true, true, 0}
}

// Tunables the tests shorten.
var (
	cpuWindow = time.Second
	snapGap   = 10 * time.Minute // at most one snapshot in this time
)

// execRun runs a command with a time limit and returns at most limit bytes of its output, swapped in tests.
var execRun = func(timeout time.Duration, limit int, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if len(out) > limit {
		out = out[:limit]
	}
	return string(out), err
}

type trigState struct {
	Run  map[string]int `json:"run"`  // consecutive samples each trigger has been on
	Last int64          `json:"last"` // when the last snapshot was taken
}

type reason struct {
	name, text string
	min        int // consecutive samples before it counts
	hit        bool
}

func triggers(r Row, m sys.Metrics, fpmMax int) []reason {
	return []reason{
		{"fpm", fmt.Sprintf("php-fpm at its worker limit (%d/%d)", r.FPM, fpmMax), 3, fpmMax > 0 && r.FPM >= fpmMax},
		{"mem", fmt.Sprintf("free memory %d MB", r.Mem), 2, r.Mem < lowMem},
		{"load", fmt.Sprintf("load %.1f on %d CPU", r.Load, m.CPUs), 3, m.CPUs > 0 && r.Load >= 2*float64(m.CPUs)},
		{"5xx", fmt.Sprintf("%d server errors (5xx) in %d requests", r.E5xx, r.Reqs), 1, r.E5xx >= 5 && r.E5xx*20 >= r.Reqs},
		{"slow", fmt.Sprintf("%d slow requests (%.0f s or more)", r.Slow, SlowSecs), 2, r.Slow >= 5},
		{"db", "MariaDB did not answer", 1, r.DB < 0},
		{"lock", fmt.Sprintf("InnoDB row-lock waits (%d at once)", r.DBLck), 3, r.DBLck >= 1},
		{"down", strings.Join(r.Down, " and ") + " not running", 1, len(r.Down) > 0},
	}
}

// maybeSnapshot counts how long each trigger has been on and writes a snapshot when one has just crossed its threshold
// (once per episode), unless one was taken lately.
// ponytail: a trigger that fires inside the quiet gap is not retried; shorten snapGap if that proves to hide things.
func maybeSnapshot(d Dirs, r Row, m sys.Metrics, st logStats, now time.Time) {
	path := filepath.Join(d.p(d.Data), "triggers.json")
	var ts trigState
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &ts)
	}
	if ts.Run == nil {
		ts.Run = map[string]int{}
	}
	var active []string
	fresh := false
	for _, t := range triggers(r, m, FPMMax(d.Root)) {
		if !t.hit {
			delete(ts.Run, t.name)
			continue
		}
		ts.Run[t.name]++
		if ts.Run[t.name] >= t.min {
			active = append(active, t.text)
		}
		if ts.Run[t.name] == t.min {
			fresh = true
		}
	}
	if fresh && now.Unix()-ts.Last >= int64(snapGap/time.Second) {
		if writeSnapshot(d, r, m, active, st, now) == nil {
			ts.Last = now.Unix()
		}
	}
	if b, err := json.Marshal(ts); err == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
}

// lowerPriority renices the calling goroutine's work and the commands it starts. Linux keeps niceness per thread, so
// the goroutine is pinned to the one that was reniced, for good: only root could raise it again.
func lowerPriority(nice int) {
	runtime.LockOSThread()
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, 0, nice)
}

func writeSnapshot(d Dirs, r Row, m sys.Metrics, why []string, st logStats, now time.Time) error {
	lvl := levelFor(m)
	p := profileFor(lvl)
	if p.nice > 0 {
		lowerPriority(p.nice)
	}
	start := time.Now()
	var skipped []string
	var b strings.Builder
	sec := func(title string) { fmt.Fprintf(&b, "\n== %s ==\n", title) }

	host, _ := os.Hostname()
	fmt.Fprintf(&b, "tsa snapshot %s on %s\nWhy: %s\n", now.Format("2006-01-02 15:04:05"), host, strings.Join(why, "; "))
	fmt.Fprintf(&b, "State: load %.2f on %d CPU, %d MB free of %d MB, swap %d of %d MB\n", r.Load, m.CPUs, r.Mem, m.MemTotal>>20, r.Swap, m.SwapTotal>>20)

	sec("Processes by memory")
	procsList := readProcs(d.p(d.Proc))
	b.WriteString(procTable(d.p(d.Proc), procsList, p.procs, func(a, b procInfo) bool { return a.rss > b.rss }, false))
	if p.cpuWindow {
		time.Sleep(cpuWindow)
		after := readProcs(d.p(d.Proc))
		for i := range procsList {
			for _, a := range after {
				if a.pid == procsList[i].pid {
					procsList[i].cpu = float64(a.ticks-procsList[i].ticks) / 100 / cpuWindow.Seconds() * 100
				}
			}
		}
		sec(fmt.Sprintf("Processes by CPU (over %s)", cpuWindow))
		b.WriteString(procTable(d.p(d.Proc), procsList, p.procs, func(a, b procInfo) bool { return a.cpu > b.cpu }, true))
	} else {
		skipped = append(skipped, "CPU per process")
	}

	if len(st.tops5xx) > 0 {
		sec("Server errors (5xx) since the last sample: status, site, request")
		type kv struct {
			k string
			n int
		}
		var l []kv
		for k, n := range st.tops5xx {
			l = append(l, kv{k, n})
		}
		sort.Slice(l, func(i, j int) bool { return l[i].n > l[j].n || l[i].n == l[j].n && l[i].k < l[j].k })
		for i, e := range l {
			if i == 10 {
				fmt.Fprintf(&b, "  … and %d more\n", len(l)-10)
				break
			}
			fmt.Fprintf(&b, "  %4d × %s\n", e.n, e.k)
		}
	}

	if len(st.topsSlow) > 0 {
		sec(fmt.Sprintf("Slow requests (%.0f s or more) since the last sample: count, slowest, site, request", SlowSecs))
		type kv struct {
			k string
			v slowInfo
		}
		var l []kv
		for k, v := range st.topsSlow {
			l = append(l, kv{k, v})
		}
		sort.Slice(l, func(i, j int) bool { return l[i].v.n > l[j].v.n || l[i].v.n == l[j].v.n && l[i].k < l[j].k })
		for i, e := range l {
			if i == 10 {
				fmt.Fprintf(&b, "  … and %d more\n", len(l)-10)
				break
			}
			fmt.Fprintf(&b, "  %4d × %5.1f s  %s\n", e.v.n, e.v.max, e.k)
		}
	}

	if p.commands && r.DB > 0 {
		if out, err := execRun(p.timeout, 64<<10, "mariadb", "-e", "SHOW FULL PROCESSLIST"); err == nil {
			sec("MariaDB processlist")
			b.WriteString(out)
		} else {
			fmt.Fprintf(&b, "\n(MariaDB processlist failed: %v)\n", err)
		}
	} else if !p.commands && r.DB > 0 {
		skipped = append(skipped, "MariaDB processlist")
	}

	if files, _ := filepath.Glob(filepath.Join(d.p(d.Logs), "*error.log")); len(files) > 0 {
		files = recent(files, now.Add(-15*time.Minute), 8)
		for _, f := range files {
			sec("nginx " + filepath.Base(f) + fmt.Sprintf(" (last %d lines)", p.lines))
			b.WriteString(tail(f, p.lines))
		}
	}
	if f := filepath.Join(d.p(d.FPMLog), "error.log"); fileExists(f) {
		sec(fmt.Sprintf("php-fpm error.log (last %d lines)", p.lines))
		b.WriteString(tail(f, p.lines))
	}

	if p.commands {
		if out, err := execRun(p.timeout, 64<<10, "journalctl", "-k", "--since", "-15min", "--no-pager", "-q"); err == nil {
			var hits []string
			for _, ln := range strings.Split(out, "\n") {
				if low := strings.ToLower(ln); strings.Contains(low, "out of memory") || strings.Contains(low, "oom") || strings.Contains(low, "killed process") {
					hits = append(hits, ln)
				}
			}
			sec("Kernel memory messages (last 15 min)")
			if len(hits) == 0 {
				b.WriteString("none\n")
			}
			b.WriteString(strings.Join(hits[:min(len(hits), 20)], "\n"))
			b.WriteString("\n")
		}
	} else {
		skipped = append(skipped, "kernel OOM messages")
	}

	head := fmt.Sprintf("Mode: %s (timeout %s, nice %d). Took %s.", lvl, p.timeout, p.nice, time.Since(start).Round(10*time.Millisecond))
	if len(skipped) > 0 {
		head += " Skipped to go easy on the server: " + strings.Join(skipped, ", ") + "."
	}
	text := clean.Text(strings.Replace(b.String(), "\nState:", "\n"+head+"\nState:", 1)) // it quotes logs, queries and command lines

	dir := filepath.Join(d.p(d.Data), "snapshots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "snap-"+now.Format("20060102-150405")+".txt"), []byte(text), 0o600)
}

type procInfo struct {
	pid   int
	comm  string
	cmd   string
	rss   uint64 // KB
	ticks uint64 // utime+stime, clock ticks (100 a second)
	cpu   float64
}

// readProcs reads /proc/<pid>/stat and statm directly: no ps process, no shell.
func readProcs(proc string) []procInfo {
	var out []procInfo
	ents, _ := os.ReadDir(proc)
	page := uint64(os.Getpagesize()) / 1024
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(proc, e.Name(), "stat"))
		if err != nil {
			continue
		}
		s := string(b)
		lp, rp := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if lp < 0 || rp < lp {
			continue
		}
		f := strings.Fields(s[rp+1:]) // starts at field 3 (state)
		if len(f) < 13 {
			continue
		}
		ut, _ := strconv.ParseUint(f[11], 10, 64)
		st, _ := strconv.ParseUint(f[12], 10, 64)
		pi := procInfo{pid: pid, comm: s[lp+1 : rp], ticks: ut + st}
		if m, err := os.ReadFile(filepath.Join(proc, e.Name(), "statm")); err == nil {
			if mf := strings.Fields(string(m)); len(mf) > 1 {
				rp, _ := strconv.ParseUint(mf[1], 10, 64)
				pi.rss = rp * page
			}
		}
		out = append(out, pi)
	}
	return out
}

func procTable(proc string, ps []procInfo, n int, less func(a, b procInfo) bool, withCPU bool) string {
	sort.Slice(ps, func(i, j int) bool { return less(ps[i], ps[j]) })
	var b strings.Builder
	if withCPU {
		b.WriteString("    PID    CPU%     RSS  COMMAND\n")
	} else {
		b.WriteString("    PID     RSS  COMMAND\n")
	}
	for i := 0; i < min(n, len(ps)); i++ {
		p := ps[i]
		cmd := p.comm
		if raw, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(p.pid), "cmdline")); err == nil && len(raw) > 0 {
			cmd = strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " "))
			if r := []rune(cmd); len(r) > 70 {
				cmd = string(r[:69]) + "…"
			}
		}
		if withCPU {
			fmt.Fprintf(&b, "%7d %6.1f %5d M  %s\n", p.pid, p.cpu, p.rss/1024, cmd)
		} else {
			fmt.Fprintf(&b, "%7d %5d M  %s\n", p.pid, p.rss/1024, cmd)
		}
	}
	return b.String()
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// recent keeps the files changed since t, newest first, at most n.
func recent(files []string, t time.Time, n int) []string {
	type f struct {
		p string
		m time.Time
	}
	var l []f
	for _, p := range files {
		if st, err := os.Stat(p); err == nil && st.ModTime().After(t) {
			l = append(l, f{p, st.ModTime()})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].m.After(l[j].m) })
	var out []string
	for i := 0; i < min(n, len(l)); i++ {
		out = append(out, l[i].p)
	}
	return out
}

// tail is the last n lines of a file, reading only its end.
func tail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return "(unreadable)\n"
	}
	defer f.Close()
	st, _ := f.Stat()
	off := max(0, st.Size()-64<<10)
	buf := make([]byte, st.Size()-off)
	got, _ := f.ReadAt(buf, off)
	lines := strings.Split(strings.TrimRight(string(buf[:got]), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}

// Snap is a snapshot file on disk.
type Snap struct {
	T    time.Time
	Path string
	Why  string // the "Why:" line
}

// Snapshots lists the snapshots taken since the given time, oldest first.
func Snapshots(d Dirs, since time.Time) []Snap {
	files, _ := filepath.Glob(filepath.Join(d.p(d.Data), "snapshots", "snap-*.txt"))
	sort.Strings(files)
	var out []Snap
	for _, p := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "snap-"), ".txt")
		t, err := time.ParseInLocation("20060102-150405", name, time.Local)
		if err != nil || t.Before(since) {
			continue
		}
		s := Snap{T: t, Path: p}
		if b, err := os.ReadFile(p); err == nil {
			for _, ln := range strings.Split(string(b), "\n") {
				if w, ok := strings.CutPrefix(ln, "Why: "); ok {
					s.Why = clean.Text(w)
					break
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// ReadSnapshot returns a snapshot's lines.
func ReadSnapshot(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return []string{"(cannot read " + path + ": " + err.Error() + ")"}
	}
	return strings.Split(strings.TrimRight(clean.Text(string(b)), "\n"), "\n") // cleaned again: older snapshots were written raw
}
