package db

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxTsaAge is how long tsa's own dumps are kept.
const MaxTsaAge = 24 * time.Hour

// Sweep deletes tsa's own dumps (and dumps left half-written) older than MaxTsaAge under <root>/tsa, then any database
// directory that is left empty. Only files matching tsa's name pattern are touched; AutoMariaDBBackup's tree never is.
// The sampler runs it every minute.
func Sweep(root string, now time.Time) (removed int) {
	base := filepath.Join(root, TsaDir)
	dirs, _ := os.ReadDir(base)
	for _, d := range dirs {
		if !d.IsDir() || !ValidName(d.Name()) {
			continue
		}
		dir := filepath.Join(base, d.Name())
		files, _ := os.ReadDir(dir)
		left := len(files)
		for _, f := range files {
			name := f.Name()
			if !strings.HasPrefix(name, TsaDir+"_") || f.Type()&os.ModeSymlink != 0 {
				continue
			}
			var when time.Time
			if b, ok := ParseBackup(Entry{Name: name}); ok {
				when = b.Time
			} else if strings.HasSuffix(name, ".sql.gz.part") { // an interrupted dump: its mtime says when
				if fi, err := f.Info(); err == nil {
					when = fi.ModTime()
				}
			}
			if !when.IsZero() && now.Sub(when) > MaxTsaAge && os.Remove(filepath.Join(dir, name)) == nil {
				removed++
				left--
			}
		}
		if left == 0 {
			os.Remove(dir) // only succeeds when empty
		}
	}
	return removed
}
