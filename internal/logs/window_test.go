package logs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	dir := t.TempDir()
	at := func(m int) time.Time { return time.Date(2026, 11, 14, 14, m, 0, 0, time.Local) }
	acc := func(m, st int) string {
		return `1.2.3.4 - - [` + at(m).Format("02/Jan/2006:15:04:05 -0700") + `] "GET /x HTTP/1.1" ` + map[int]string{200: "200", 502: "502"}[st] + ` 5 "-" "ua"` + "\n"
	}
	os.WriteFile(filepath.Join(dir, "example.com.access.log"), []byte(acc(1, 502)+acc(5, 502)+acc(6, 200)+acc(9, 502)), 0o644)
	os.WriteFile(filepath.Join(dir, "error.log"), []byte(at(5).Format("2006/01/02 15:04:05")+" [error] 1#1: *1 upstream timed out, client: 1.2.3.4\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "other.txt"), []byte("junk\n"), 0o644)
	es, complete := Window(&Files{Dir: dir}, at(4), at(8), func(e Entry) bool { return e.Status >= 500 || e.Src == "error" })
	if !complete || len(es) != 2 {
		t.Fatalf("complete=%v, %d entries: %+v", complete, len(es), es)
	}
	for _, e := range es {
		if e.Src == "access" && e.Log != "example.com" {
			t.Errorf("per-site entry not tagged with its site: %q", e.Log)
		}
	}
}
