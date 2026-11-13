package db

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// TransferDir is the folder in the sudo user's home for moving files both ways: downloads are staged there for them to scp,
// and .sql/.sql.gz files they scp there are offered for import.
const TransferDir = "tsa-transfer"

// DownloadDirsFile lists every staging folder ever used, so the sampler can sweep them without scanning homes.
const DownloadDirsFile = "/var/lib/tsa/download-dirs"

var safePath = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`) // nothing that needs quoting in a shell

// StageScript copies a backup into <home>/tsa-transfer as the user (mode 600, folder 700) and records the folder for
// the sweep. The home folder belongs to the user who ran sudo, so nobody else can plant a symlink there.
func StageScript(root, src, home, user string) (string, error) {
	src, home = filepath.Clean(src), filepath.Clean(home)
	switch {
	case !safePath.MatchString(src) || !strings.HasPrefix(src, filepath.Clean(root)+"/") || !strings.HasSuffix(src, ".sql.gz"):
		return "", fmt.Errorf("%s is not a backup under %s", src, root)
	case !safePath.MatchString(home) || home == "/":
		return "", fmt.Errorf("home folder %q is not usable", home)
	case !ValidUser(user) || user == "root":
		return "", fmt.Errorf("user %q can't receive downloads", user)
	}
	d := home + "/" + TransferDir
	return fmt.Sprintf(`set -e
d=%[1]s
[ ! -L "$d" ] || { echo "Refusing: $d is a symlink"; exit 1; }
install -d -m 700 -o %[2]s -g "$(id -gn %[2]s)" "$d"
install -m 600 -o %[2]s -g "$(id -gn %[2]s)" %[3]s "$d/"
mkdir -p %[4]s
grep -qxF "$d" %[5]s 2>/dev/null || echo "$d" >> %[5]s
echo "Copied to $d/%[6]s (removed after 24 h)"
`, d, user, src, filepath.Dir(DownloadDirsFile), DownloadDirsFile, filepath.Base(src)), nil
}

// SweepDownloads deletes staged copies older than MaxTsaAge from every folder in the list file. Each folder is opened
// as an os.Root, so a symlink inside can't lead the delete anywhere else; only *.sql.gz files are touched.
func SweepDownloads(listFile string, now time.Time) (removed int) {
	b, err := os.ReadFile(listFile)
	if err != nil {
		return 0
	}
	for _, dir := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasSuffix(dir, "/"+TransferDir) {
			continue
		}
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			continue
		}
		r, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		f, err := r.Open(".")
		if err != nil {
			r.Close()
			continue
		}
		es, _ := f.ReadDir(-1)
		f.Close()
		for _, e := range es {
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(e.Name(), ".sql.gz") || now.Sub(fi.ModTime()) <= MaxTsaAge {
				continue
			}
			if r.Remove(e.Name()) == nil {
				removed++
			}
		}
		r.Close()
	}
	return removed
}
