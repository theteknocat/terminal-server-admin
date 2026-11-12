// Package sample records one row of server signals per run (`tsa --sample`, from a systemd timer).
// It holds what sysstat lacks (php-fpm workers, web connections, requests and 5xx since the last run)
// plus load/memory/swap so the Overview graphs and the trigger checks need only this file.
package sample

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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
	T     int64   `json:"t"` // unix seconds
	Load  float64 `json:"load"`
	Mem   uint64  `json:"mem"`   // MemAvailable
	Swap  uint64  `json:"swap"`  // swap in use
	FPM   int     `json:"fpm"`   // php-fpm worker processes (the pool's children)
	Conns int     `json:"conns"` // established TCP connections on ports 80 and 443
	Reqs  int     `json:"reqs"`  // access lines since the previous sample
	E5xx  int     `json:"e5xx"`  // of those, status 5xx
}

// Keep is how many days of sample files are kept.
const Keep = 30

// maxRead caps what one run reads from one log (a huge backlog is skipped, not slurped into RAM).
const maxRead = 32 << 20

// Dirs are the places Run touches; Root prefixes all of them (fixtures).
type Dirs struct{ Root, Data, Logs, Proc string }

// Default is the live server.
func Default(root string) Dirs {
	return Dirs{Root: root, Data: "/var/lib/tsa", Logs: "/var/log/nginx", Proc: "/proc"}
}

func (d Dirs) p(s string) string { return filepath.Join(d.Root, s) }

// Run takes one sample, appends it to today's file and prunes old files.
func Run(d Dirs, now time.Time) (Row, error) {
	data := d.p(d.Data)
	if err := os.MkdirAll(data, 0o755); err != nil {
		return Row{}, err
	}
	m := sys.ReadMetrics()
	r := Row{T: now.Unix(), Load: m.Load[0], Mem: (m.MemTotal - m.MemUsed) >> 20, Swap: m.SwapUsed >> 20}
	proc := d.p(d.Proc)
	r.FPM = countFPM(proc)
	r.Conns = countConns(proc)
	r.Reqs, r.E5xx = countLogs(filepath.Join(data, "state.json"), d.p(d.Logs))

	line, _ := json.Marshal(r)
	f, err := os.OpenFile(filepath.Join(data, "samples-"+now.Format("20060102")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return r, err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	prune(data, now)
	return r, err
}

func countFPM(proc string) int {
	n := 0
	ents, _ := os.ReadDir(proc)
	for _, e := range ents {
		if b, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline")); err == nil && bytes.HasPrefix(b, []byte("php-fpm: pool ")) {
			n++
		}
	}
	return n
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

// countLogs counts the lines each current *access.log gained since the last run. State is the
// inode + offset per file; the first ever run only records the ends (no backlog counted).
// ponytail: a log rotated between two runs loses its last minute (the old file is not re-read).
func countLogs(statePath, dir string) (reqs, e5xx int) {
	st := map[string]pos{}
	b, err := os.ReadFile(statePath)
	first := err != nil
	_ = json.Unmarshal(b, &st)
	files, _ := filepath.Glob(filepath.Join(dir, "*access.log"))
	next := map[string]pos{}
	for _, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		ino := fi.Sys().(*syscall.Stat_t).Ino
		old, seen := st[p]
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
				reqs++
				if s >= 500 {
					e5xx++
				}
			}
		}
		next[p] = pos{ino, off + int64(end)}
	}
	if out, err := json.Marshal(next); err == nil {
		_ = os.WriteFile(statePath, out, 0o644)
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
	cut := "samples-" + now.AddDate(0, 0, -Keep).Format("20060102") + ".jsonl"
	old, _ := filepath.Glob(filepath.Join(dir, "samples-*.jsonl"))
	sort.Strings(old)
	for _, p := range old {
		if filepath.Base(p) < cut {
			_ = os.Remove(p)
		}
	}
}
