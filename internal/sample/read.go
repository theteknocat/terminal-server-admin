package sample

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// lowMem is the free memory (MB) under which something is wrong, for events and snapshots alike.
const lowMem = 100

// First is when the oldest kept sample was taken (zero = none). History older than Keep days is pruned, so it says
// "since" only up to that age.
func First(d Dirs) time.Time {
	files, _ := filepath.Glob(filepath.Join(d.p(d.Data), "samples-*.jsonl"))
	sort.Strings(files)
	for _, p := range files {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var r Row
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.T > 0 {
				f.Close()
				return time.Unix(r.T, 0)
			}
		}
		f.Close()
	}
	return time.Time{}
}

// Load returns the rows recorded since the given time, oldest first (bad lines are skipped).
func Load(d Dirs, since time.Time) []Row {
	var rows []Row
	for day := since.Truncate(24 * time.Hour).Add(-24 * time.Hour); !day.After(time.Now().Add(24 * time.Hour)); day = day.Add(24 * time.Hour) {
		f, err := os.Open(filepath.Join(d.p(d.Data), "samples-"+day.Format("20060102")+".jsonl"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var r Row
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.T >= since.Unix() {
				rows = append(rows, r)
			}
		}
		f.Close()
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].T < rows[j].T })
	return rows
}

// Event is something worth a look in the sample history.
type Event struct {
	At   time.Time
	Dur  time.Duration
	Text string
	Warn bool // false = informational (a gap in the data)
}

// Notable finds the events in rows (oldest first): php-fpm at its worker limit, low memory, 5xx bursts, high load
// and gaps in the data. Newest first. maxFPM and cpus are the server's limits (0 = skip that check).
// ponytail: fixed thresholds; make them settings when they prove noisy.
func Notable(rows []Row, maxFPM, cpus int) []Event {
	var ev []Event
	// run finds stretches of consecutive rows (no gap over 3 min) where hit is true and lasting at least min rows.
	run := func(hit func(Row) bool, min int, text func(rs []Row) string) {
		var cur []Row
		flush := func() {
			if len(cur) >= min {
				ev = append(ev, Event{time.Unix(cur[0].T, 0), time.Duration(len(cur)) * time.Minute, text(cur), true})
			}
			cur = nil
		}
		for i, r := range rows {
			if !hit(r) || (len(cur) > 0 && r.T-rows[i-1].T > 180) {
				flush()
			}
			if hit(r) {
				cur = append(cur, r)
			}
		}
		flush()
	}
	if maxFPM > 0 {
		run(func(r Row) bool { return r.FPM >= maxFPM }, 3, func(rs []Row) string {
			return fmt.Sprintf("php-fpm at %d/%d workers for %d min", maxFPM, maxFPM, len(rs))
		})
	}
	run(func(r Row) bool { return r.Mem < lowMem }, 2, func(rs []Row) string {
		lo := rs[0].Mem
		for _, r := range rs {
			lo = min(lo, r.Mem)
		}
		return fmt.Sprintf("memory under 100 MB for %d min (low %d MB)", len(rs), lo)
	})
	run(func(r Row) bool { return r.E5xx >= 5 && r.E5xx*20 >= r.Reqs }, 1, func(rs []Row) string {
		n, q := 0, 0
		for _, r := range rs {
			n, q = n+r.E5xx, q+r.Reqs
		}
		return fmt.Sprintf("%d server errors (5xx) in %d requests", n, q)
	})
	run(func(r Row) bool { return len(r.Down) > 0 }, 1, func(rs []Row) string {
		return fmt.Sprintf("%s not running for %d min", strings.Join(rs[0].Down, " and "), len(rs))
	})
	run(func(r Row) bool { return r.DB < 0 }, 1, func(rs []Row) string {
		return fmt.Sprintf("MariaDB did not answer for %d min", len(rs))
	})
	run(func(r Row) bool { return r.DBLck >= 1 }, 3, func(rs []Row) string {
		hi := 0
		for _, r := range rs {
			hi = max(hi, r.DBLck)
		}
		return fmt.Sprintf("InnoDB row-lock waits for %d min (up to %d at once)", len(rs), hi)
	})
	run(func(r Row) bool { return r.Slow >= 5 }, 2, func(rs []Row) string {
		n := 0
		for _, r := range rs {
			n += r.Slow
		}
		return fmt.Sprintf("%d slow requests (%.0f s or more) over %d min", n, SlowSecs, len(rs))
	})
	if cpus > 0 {
		run(func(r Row) bool { return r.Load >= 2*float64(cpus) }, 3, func(rs []Row) string {
			hi := 0.0
			for _, r := range rs {
				hi = max(hi, r.Load)
			}
			return fmt.Sprintf("load %.1f for %d min (%d CPU)", hi, len(rs), cpus)
		})
	}
	for i := 1; i < len(rows); i++ {
		if gap := time.Duration(rows[i].T-rows[i-1].T) * time.Second; gap > 5*time.Minute {
			ev = append(ev, Event{time.Unix(rows[i-1].T, 0), gap, "no samples for " + span(gap) + " (server down, or sampler not running)", false})
		}
	}
	sort.Slice(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
	return ev
}

func span(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%dh %02dm", m/60, m%60)
}
