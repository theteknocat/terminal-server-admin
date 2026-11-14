package nginx

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.Local)
	ts := func(days int) string { return now.Add(-time.Duration(days) * 24 * time.Hour).Format("20060102-150405") }
	for _, n := range []string{
		"a.conf.bak-" + ts(40), // old, not newest: goes
		"a.conf.bak-" + ts(35), // old, not newest: goes
		"a.conf.bak-" + ts(1),  // newest: stays
		"b.conf.bak-" + ts(60), // old but b's only copy: stays
		"c.conf.deleted-" + ts(100),
		"d.conf.deleted-" + ts(40),
		"php.ini.bak-garbage", // no valid time: untouched
		"notes.txt",
	} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	os.Symlink("x", filepath.Join(dir, "e.conf.bak-"+ts(90)))
	if got := PruneBackups(dir, now); got != 3 {
		t.Fatalf("removed %d, want 3", got)
	}
	ents, _ := os.ReadDir(dir)
	var left []string
	for _, e := range ents {
		left = append(left, e.Name())
	}
	sort.Strings(left)
	want := []string{"a.conf.bak-" + ts(1), "b.conf.bak-" + ts(60), "d.conf.deleted-" + ts(40), "e.conf.bak-" + ts(90), "notes.txt", "php.ini.bak-garbage"}
	if len(left) != len(want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	for i := range want {
		if left[i] != want[i] {
			t.Fatalf("left %v, want %v", left, want)
		}
	}
}
