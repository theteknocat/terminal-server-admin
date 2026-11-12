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
