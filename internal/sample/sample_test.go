package sample

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func w(t *testing.T, path, s string, appendTo bool) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	fl := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendTo {
		fl = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, fl, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(s)
	f.Close()
}

func line(st string) string {
	return `1.2.3.4 - - [11/Nov/2026:19:00:00 -0600] "GET / HTTP/1.1" ` + st + " 10 \"-\" \"-\" \"-\" \"x\"\n"
}

func TestSample(t *testing.T) {
	root := t.TempDir()
	d := Default(root)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)
	logp := filepath.Join(root, "/var/log/nginx/a.example.access.log")

	// fake /proc: two fpm workers, a master that doesn't count, 3 sockets (2 established on 443/80, 1 listening)
	w(t, filepath.Join(root, "proc/10/cmdline"), "php-fpm: pool www\x00", false)
	w(t, filepath.Join(root, "proc/11/cmdline"), "php-fpm: pool www\x00", false)
	w(t, filepath.Join(root, "proc/12/cmdline"), "php-fpm: master process (/etc/php-fpm.conf)\x00", false)
	w(t, filepath.Join(root, "proc/net/tcp"), "  sl  local_address rem_address st\n"+
		"   0: 0100007F:01BB 0100007F:9999 01 x\n   1: 0100007F:0050 0100007F:9998 01 x\n   2: 00000000:01BB 00000000:0000 0A x\n", false)

	w(t, logp, line("200")+line("500"), false) // backlog: must not be counted on the first run
	r, err := Run(d, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.FPM != 2 || r.Conns != 2 || r.Reqs != 0 {
		t.Fatalf("first run: %+v", r)
	}

	w(t, logp, line("200")+line("502")+line("503")+"1.2.3.4 half a li", true) // partial last line waits
	r, _ = Run(d, now.Add(time.Minute))
	if r.Reqs != 3 || r.E5xx != 2 {
		t.Fatalf("second run: %+v", r)
	}

	w(t, logp, "ne\n"+line("404"), true) // the partial line completes (no status: not counted) + one more
	r, _ = Run(d, now.Add(2*time.Minute))
	if r.Reqs != 1 || r.E5xx != 0 {
		t.Fatalf("third run: %+v", r)
	}

	os.Remove(logp) // rotation: a new, smaller file is read from the start
	w(t, logp, line("500"), false)
	r, _ = Run(d, now.Add(3*time.Minute))
	if r.Reqs != 1 || r.E5xx != 1 {
		t.Fatalf("after rotation: %+v", r)
	}

	// prune: a 40-day-old file goes, yesterday's stays; today's file has 4 rows
	data := filepath.Join(root, "/var/lib/tsa")
	w(t, filepath.Join(data, "samples-20260930.jsonl"), "{}\n", false)
	w(t, filepath.Join(data, "samples-20261110.jsonl"), "{}\n", false)
	Run(d, now.Add(4*time.Minute))
	if _, err := os.Stat(filepath.Join(data, "samples-20260930.jsonl")); err == nil {
		t.Fatal("old file kept")
	}
	if _, err := os.Stat(filepath.Join(data, "samples-20261110.jsonl")); err != nil {
		t.Fatal("recent file removed")
	}
	b, _ := os.ReadFile(filepath.Join(data, "samples-20261111.jsonl"))
	if n := strings.Count(string(b), "\n"); n != 5 {
		t.Fatalf("rows today: %d", n)
	}
}

func TestInstallFixture(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	if err := Install(root, &sb); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, unitDir, "tsa-sample.service"))
	if err != nil || !strings.Contains(string(b), "ExecStart=/usr/local/bin/tsa --sample") {
		t.Fatalf("service: %v %q", err, b)
	}
	if err := Remove(root, &sb); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, unitDir, "tsa-sample.timer")); err == nil {
		t.Fatal("timer not removed")
	}
}

func TestEnsure(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	if got, _ := Ensure(root, "/tmp/tsa-test", &sb); got != "" {
		t.Fatal("acted from a test binary")
	}
	if got, err := Ensure(root, binPath, &sb); got != "installed" || err != nil {
		t.Fatalf("first run: %q %v", got, err)
	}
	if got, _ := Ensure(root, binPath, &sb); got != "" {
		t.Fatalf("acted twice: %q", got)
	}
	tp := filepath.Join(root, unitDir, "tsa-sample.timer")
	os.WriteFile(tp, []byte("old schedule"), 0o644)
	if got, _ := Ensure(root, binPath, &sb); got != "updated" {
		t.Fatalf("stale unit: %q", got)
	}
	if b, _ := os.ReadFile(tp); string(b) != timer {
		t.Fatal("timer not rewritten")
	}
	Remove(root, &sb)
	if got, _ := Ensure(root, binPath, &sb); got != "" {
		t.Fatal("reinstalled after remove")
	}
	Install(root, &sb) // explicit install clears the marker
	Remove(root, &sb)
	os.Remove(filepath.Join(root, offFile))
	if got, _ := Ensure(root, binPath, &sb); got != "installed" {
		t.Fatal("no install once the marker is gone")
	}
}

func TestNotable(t *testing.T) {
	var rows []Row
	base := int64(1_000_000)
	for i := 0; i < 30; i++ {
		r := Row{T: base + int64(i)*60, Mem: 200, FPM: 3, Reqs: 50}
		if i >= 5 && i < 9 { // 4 min at the worker limit
			r.FPM = 6
		}
		if i == 12 { // one bad minute
			r.E5xx, r.Reqs = 20, 60
		}
		if i == 14 || i == 15 {
			r.Mem = 60
		}
		if i == 2 {
			r.DB = -1
		}
		if i >= 26 && i < 29 {
			r.DBLck = 2
		}
		rows = append(rows, r)
	}
	rows = append(rows[:20:20], rows[25:]...) // a 5-minute hole after row 19 -> 6 min gap
	got := Notable(rows, 6, 1)
	text := ""
	for _, e := range got {
		text += e.Text + "\n"
	}
	for _, want := range []string{"php-fpm at 6/6 workers for 4 min", "20 server errors", "memory under 100 MB for 2 min (low 60 MB)", "MariaDB did not answer for 1 min", "InnoDB row-lock waits for 3 min (up to 2 at once)", "no samples for 6 min"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if len(got) != 6 {
		t.Errorf("events: %d\n%s", len(got), text)
	}
}

func TestDB(t *testing.T) {
	if r, c, l := parseDB("Innodb_row_lock_current_waits\t2\nThreads_connected\t7\nThreads_running\t3\n"); r != 3 || c != 7 || l != 2 {
		t.Fatalf("parse: %d %d %d", r, c, l)
	}
	old := dbQuery
	defer func() { dbQuery = old }()
	dbQuery = func() (int, int, int, int) { return -1, 0, 0, 0 }
	d := Default(t.TempDir())
	d.NoDB = false
	r, err := Run(d, time.Now())
	if err != nil || r.DB != -1 {
		t.Fatalf("db down not recorded: %+v %v", r, err)
	}
	if r, _ := Run(Default(t.TempDir()), time.Now()); r.DB != 0 {
		t.Fatal("fixture run queried the database")
	}
}
