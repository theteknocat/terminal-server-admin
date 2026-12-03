package db

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// TsaDir is where tsa's own dumps go under the backup root (one directory per database). They are short-lived: the
// sweeper deletes them after 24 h.
const TsaDir = "tsa"

// DumpPath is where DumpScript puts a dump of name made at t.
func DumpPath(root, name string, t time.Time) string {
	return root + "/" + TsaDir + "/" + name + "/" + TsaDir + "_" + name + t.Format("_2006-01-02_15h04m05") + ".sql.gz"
}

// DumpScript dumps one database into DumpPath(root, name, at), niced, after a rough free-space check.
// It leaves the file's path in $dump for whatever follows in the same script.
func DumpScript(root, name string, bytes int64, at time.Time) string {
	needKB := bytes/1024/4 + 10240 // ponytail: gzip'd SQL is usually well under a quarter of the on-disk size; +10 MB headroom
	return fmt.Sprintf(`set -e -o pipefail
umask 077
d=%[1]s/%[2]s/%[3]s
mkdir -p "$d"
# umask 077 makes these 700: give them the parent's ACL instead, like the AutoMariaDBBackup dirs (a listing ACL)
for x in %[1]s/%[2]s "$d"; do getfacl -p --omit-header "$(dirname "$x")" 2>/dev/null | setfacl --set-file=- "$x" 2>/dev/null || true; done
avail=$(df -Pk "$d" | awk 'NR==2{print $4}')
[ "$avail" -gt %[4]d ] || { echo "Not enough free disk for a backup of %[3]s (${avail} KB free)"; exit 1; }
dump=%[5]s
echo "▸ Backing up %[3]s"
trap 'rm -f "$dump.part"' EXIT
nice -n 10 ionice -c3 mariadb-dump --single-transaction --routines --triggers --events %[3]s | gzip > "$dump.part"
mv "$dump.part" "$dump"
echo "Saved $dump ($(du -h "$dump" | cut -f1))"
`, root, TsaDir, name, needKB, DumpPath(root, name, at))
}

// seeItThrough goes in front of a DROP: no trap can undo one, so the script carries on to the end even if the SSH
// connection drops or tsa quits (output then goes nowhere).
const seeItThrough = `trap '' HUP INT TERM PIPE
echo() { command echo "$@" 2>/dev/null || :; }
`

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.%_:-]{1,255}$`)

// DeleteSpec is what a deletion removes. With DropDB false only the backups go (a set whose database is already gone).
type DeleteSpec struct {
	Name    string
	DropDB  bool
	Users   []string // "user@host" to drop
	Backups bool     // also delete <root>/{daily,weekly,monthly}/<name> (and tsa/<name> unless KeepTsa)
	KeepTsa bool     // a dump just made by DumpScript stays
}

// Validate refuses anything that would put an unchecked name into SQL or an rm -rf path.
func (s DeleteSpec) Validate() error {
	if !ValidName(s.Name) {
		return fmt.Errorf("%q is not a name tsa can delete safely (letters, digits and _ only)", s.Name)
	}
	for _, u := range s.Users {
		i := strings.LastIndex(u, "@")
		if i < 1 || !ValidUser(u[:i]) || !hostRe.MatchString(u[i+1:]) {
			return fmt.Errorf("user %q has characters tsa won't put into a DROP USER", u)
		}
	}
	return nil
}

// DeleteScript drops the database and users and removes the backup directories. It re-checks first that the database
// exists (DropDB) or does not (backups only), so a stale screen can't delete the wrong thing. Call Validate first.
func DeleteScript(root string, s DeleteSpec) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	want := map[bool]string{true: "1", false: "0"}[s.DropDB]
	fmt.Fprintf(&b, "n=$(mariadb -N -B -e \"select count(*) from information_schema.schemata where schema_name='%s'\")\n", s.Name)
	if s.DropDB {
		fmt.Fprintf(&b, "[ \"$n\" = %s ] || { echo \"Database %s not found: nothing deleted\"; exit 1; }\n", want, s.Name)
		b.WriteString(seeItThrough)
		fmt.Fprintf(&b, "echo \"▸ Dropping database %[1]s\"\nmariadb -e 'DROP DATABASE `%[1]s`'\n", s.Name)
	} else {
		fmt.Fprintf(&b, "[ \"$n\" = %s ] || { echo \"Database %s exists: its backups are not deleted\"; exit 1; }\n", want, s.Name)
	}
	for _, u := range s.Users {
		i := strings.LastIndex(u, "@")
		fmt.Fprintf(&b, "mariadb -e \"DROP USER '%s'@'%s'\"\necho \"Dropped user %s\"\n", u[:i], u[i+1:], u)
	}
	if s.Backups {
		if !s.DropDB {
			b.WriteString(seeItThrough)
		}
		dirs := []string{"daily", "weekly", "monthly"}
		if !s.KeepTsa {
			dirs = append(dirs, TsaDir)
		}
		b.WriteString("echo \"▸ Deleting backups\"\n")
		for _, p := range dirs {
			fmt.Fprintf(&b, "rm -rf -- '%s/%s/%s'\n", root, p, s.Name)
		}
		fmt.Fprintf(&b, "echo \"Deleted the backups of %s\"\n", s.Name)
	}
	return b.String()
}

var charsetRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// ImportScript replaces database name with the contents of src (.sql or .sql.gz): it first dumps the database (tsa's
// 24 h folder), then drops and recreates it with its charset (database-level grants survive a DROP DATABASE in MariaDB)
// and feeds the file in. Lines that would switch to or create another database (USE, CREATE DATABASE, as a dump made
// with --databases has) are dropped, so the data always lands in name. src must be a regular file, not a symlink.
func ImportScript(root, name, charset, src string, bytes int64, at time.Time) (string, error) {
	switch {
	case !ValidName(name):
		return "", fmt.Errorf("%q is not a name tsa can import into", name)
	case !charsetRe.MatchString(charset):
		return "", fmt.Errorf("unexpected charset %q", charset)
	case !safePath.MatchString(src) || !(strings.HasSuffix(src, ".sql") || strings.HasSuffix(src, ".sql.gz")):
		return "", fmt.Errorf("%s is not a .sql or .sql.gz file tsa can read safely", src)
	}
	cat := "cat"
	if strings.HasSuffix(src, ".gz") {
		cat = "zcat"
	}
	return fmt.Sprintf(`set -e -o pipefail
f=%[1]s
[ -f "$f" ] && [ ! -L "$f" ] || { echo "$f is not a regular file: nothing changed"; exit 1; }
%[2]sbefore="$dump"
%[6]secho "▸ Replacing %[3]s"
mariadb -e 'DROP DATABASE `+"`%[3]s`"+`; CREATE DATABASE `+"`%[3]s`"+` CHARACTER SET %[4]s'
if ! %[5]s "$f" | sed -E '/^(CREATE DATABASE|USE )/d' | nice -n 10 mariadb %[3]s; then
  echo "The import failed part way: %[3]s may be incomplete. Its previous contents are in $before"
  exit 1
fi
echo "Imported $(basename "$f") into %[3]s (previous contents saved in $before)"
`, src, DumpScript(root, name, bytes, at), name, charset, cat, seeItThrough), nil
}
