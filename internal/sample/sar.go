package sample

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SarPoint is one minute of sysstat's record: what the kernel measured about the CPU and swap, which tsa's own samples lack.
type SarPoint struct {
	T      int64   // unix seconds
	IOWait float64 // % of CPU time spent waiting for disk
	Steal  float64 // % of CPU time the host gave to other virtual machines
	Swap   float64 // pages swapped in and out per second
}

const sarDir = "/var/log/sa"

// Thresholds for the events below (sustained for three or more samples).
const (
	sarIOWait = 20.0
	sarSteal  = 10.0
	sarSwap   = 200.0
)

// SarAvailable reports whether sysstat is installed and has data to read.
func SarAvailable(root string) bool {
	if _, err := exec.LookPath("sadf"); err != nil {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(root, sarDir, "sa[0-9][0-9]"))
	return len(files) > 0
}

type sarCache struct {
	mod time.Time
	pts []SarPoint
}

var (
	sarMu    sync.Mutex
	sarFiles = map[string]sarCache{} // a day's file only changes while it is the current one: reparse when its mtime moves
)

// LoadSar reads the sysstat day files that overlap the window, oldest first. Files are parsed in parallel.
func LoadSar(root string, since, to time.Time) []SarPoint {
	var paths []string
	for day := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.Local); !day.After(to); day = day.AddDate(0, 0, 1) {
		p := filepath.Join(root, sarDir, fmt.Sprintf("sa%02d", day.Day()))
		if st, err := os.Stat(p); err == nil && !st.ModTime().Before(since) { // an older mtime is last month's file of that day number
			paths = append(paths, p)
		}
	}
	results := make([][]SarPoint, len(paths))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 2) // a month of sadf at once swamps a one-core server
	for i, p := range paths {
		wg.Add(1)
		slots <- struct{}{}
		go func(i int, p string) {
			defer func() { <-slots; wg.Done() }()
			results[i] = readSarFile(p)
		}(i, p)
	}
	wg.Wait()
	var out []SarPoint
	for _, r := range results {
		for _, pt := range r {
			if pt.T >= since.Unix() && pt.T <= to.Unix() {
				out = append(out, pt)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

func readSarFile(path string) []SarPoint {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	sarMu.Lock()
	c, ok := sarFiles[path]
	sarMu.Unlock()
	if ok && c.mod.Equal(st.ModTime()) {
		return c.pts
	}
	// a full day is ~170 KB; the snapshot cap of 64 KB once cut every past day off mid-morning
	out, err := execRun(20*time.Second, 8<<20, "sadf", "-d", "-U", path, "--", "-u", "-W")
	if err != nil && out == "" {
		return nil
	}
	pts := parseSadf(out)
	sarMu.Lock()
	sarFiles[path] = sarCache{st.ModTime(), pts}
	sarMu.Unlock()
	return pts
}

// parseSadf reads `sadf -d -U` output: blocks of rows, each under a "# hostname;interval;timestamp;col;col…" header.
func parseSadf(out string) []SarPoint {
	byT := map[int64]*SarPoint{}
	var cols []string
	for _, ln := range strings.Split(out, "\n") {
		if h, ok := strings.CutPrefix(ln, "# "); ok {
			cols = strings.Split(h, ";")
			continue
		}
		f := strings.Split(ln, ";")
		if len(f) < 4 || len(f) != len(cols) {
			continue
		}
		t, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		p := byT[t]
		if p == nil {
			p = &SarPoint{T: t}
			byT[t] = p
		}
		for i := 3; i < len(f); i++ {
			v, _ := strconv.ParseFloat(f[i], 64)
			switch cols[i] {
			case "%iowait":
				p.IOWait = v
			case "%steal":
				p.Steal = v
			case "pswpin/s", "pswpout/s":
				p.Swap += v
			}
		}
	}
	out2 := make([]SarPoint, 0, len(byT))
	for _, p := range byT {
		out2 = append(out2, *p)
	}
	sort.Slice(out2, func(i, j int) bool { return out2[i].T < out2[j].T })
	return out2
}

// sarStep is sysstat's sampling interval in seconds, read off the data (the median gap, so reboots and holes don't
// count): every 10 minutes on a stock AlmaLinux, every minute on some servers. 60 when there is nothing to go on.
func sarStep(pts []SarPoint) int64 {
	var gaps []int64
	for i := 1; i < len(pts); i++ {
		if g := pts[i].T - pts[i-1].T; g > 0 {
			gaps = append(gaps, g)
		}
	}
	if len(gaps) == 0 {
		return 60
	}
	slices.Sort(gaps)
	return gaps[len(gaps)/2]
}

// SarNotable finds sustained (3 minutes or more) disk wait, CPU steal and heavy swapping. Newest first. A sysstat
// point is the average of the interval that ends at its time, so a run starts one interval before its first point.
func SarNotable(pts []SarPoint) []Event {
	var ev []Event
	step := sarStep(pts)
	gap := max(180, step*3/2) // how far apart two points of one run may be
	run := func(hit func(SarPoint) bool, val func(SarPoint) float64, text func(peak float64, mins int) string) {
		start := -1
		peak := 0.0
		flush := func(end int) {
			if start >= 0 {
				if secs := pts[end-1].T - pts[start].T + step; secs >= 180 {
					ev = append(ev, Event{At: time.Unix(pts[start].T-step, 0), Dur: time.Duration(secs) * time.Second, Text: text(peak, int((secs+30)/60)), Warn: true})
				}
			}
			start, peak = -1, 0
		}
		for i, p := range pts {
			if hit(p) && (start < 0 || p.T-pts[i-1].T <= gap) {
				if start < 0 {
					start = i
				}
				peak = max(peak, val(p))
				continue
			}
			flush(i)
			if hit(p) {
				start, peak = i, val(p)
			}
		}
		flush(len(pts))
	}
	run(func(p SarPoint) bool { return p.IOWait >= sarIOWait }, func(p SarPoint) float64 { return p.IOWait },
		func(peak float64, m int) string { return fmt.Sprintf("disk I/O wait up to %.0f%% for %d min", peak, m) })
	run(func(p SarPoint) bool { return p.Steal >= sarSteal }, func(p SarPoint) float64 { return p.Steal },
		func(peak float64, m int) string {
			return fmt.Sprintf("CPU steal up to %.0f%% for %d min (the host is busy with other machines)", peak, m)
		})
	run(func(p SarPoint) bool { return p.Swap >= sarSwap }, func(p SarPoint) float64 { return p.Swap },
		func(peak float64, m int) string {
			return fmt.Sprintf("heavy swapping, up to %.0f pages/s for %d min", peak, m)
		})
	sort.Slice(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
	return ev
}
