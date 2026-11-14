package nginx

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Backup retention in BackupDir: pre-change copies (<file>.bak-<time>) live BakAge, but the newest copy of each file is
// always kept; deleted vhosts (<file>.deleted-<time>, the only copy left) live DeletedAge.
const (
	BakAge     = 30 * 24 * time.Hour
	DeletedAge = 90 * 24 * time.Hour
)

// PruneBackups applies that retention to dir. Only regular files whose names carry one of tsa's suffixes and a valid
// time are touched. The sampler runs it every minute.
func PruneBackups(dir string, now time.Time) (removed int) {
	ents, _ := os.ReadDir(dir)
	type bak struct {
		name string
		t    time.Time
	}
	newest := map[string]bak{} // per original file name
	var baks []bak
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		for _, suf := range []string{".bak-", ".deleted-"} {
			i := strings.LastIndex(name, suf)
			if i <= 0 {
				continue
			}
			t, err := time.ParseInLocation("20060102-150405", name[i+len(suf):], time.Local)
			if err != nil {
				break
			}
			if suf == ".deleted-" {
				if now.Sub(t) > DeletedAge && os.Remove(filepath.Join(dir, name)) == nil {
					removed++
				}
				break
			}
			b := bak{name, t}
			baks = append(baks, b)
			if n, ok := newest[name[:i]]; !ok || t.After(n.t) {
				newest[name[:i]] = b
			}
			break
		}
	}
	for _, b := range baks {
		orig := b.name[:strings.LastIndex(b.name, ".bak-")]
		if newest[orig].name != b.name && now.Sub(b.t) > BakAge && os.Remove(filepath.Join(dir, b.name)) == nil {
			removed++
		}
	}
	return removed
}
