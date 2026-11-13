package db

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
)

// AppHost is the host new app users get: every existing app user is @127.0.0.1 (apps connect over TCP to it).
const AppHost = "127.0.0.1"

var (
	dbNameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)  // no quoting surprises in SQL or shell
	userRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`) // existing users have hyphens (peter-portfolio)
)

// ValidName reports whether s is an acceptable new database name.
func ValidName(s string) bool { return dbNameRe.MatchString(s) }

// ValidUser reports whether s is an acceptable new user name.
func ValidUser(s string) bool { return userRe.MatchString(s) }

const pwChars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789" // no look-alikes (0/O, 1/l/I)

// GenPassword returns 24 random characters (about 140 bits), safe unquoted in SQL, shell and .env files.
func GenPassword() string {
	b := make([]byte, 24)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(pwChars))))
		if err != nil {
			panic(err) // crypto/rand failing means the system is broken; never fall back to a weak password
		}
		b[i] = pwChars[n.Int64()]
	}
	return string(b)
}

// CreateSQL creates the user, then the database, then grants the user everything on that database only.
// ALL PRIVILEGES never includes GRANT OPTION (that needs WITH GRANT OPTION), matching the existing app users.
// pass is put in the SQL as given: pass "••••••" for a version safe to show.
func CreateSQL(name, user, pass string) string {
	return fmt.Sprintf("CREATE USER '%[2]s'@'%[4]s' IDENTIFIED BY '%[3]s';\nCREATE DATABASE `%[1]s` CHARACTER SET utf8mb4;\nGRANT ALL PRIVILEGES ON `%[1]s`.* TO '%[2]s'@'%[4]s';\n",
		name, user, pass, AppHost)
}

// CreateScript checks that neither the database nor the user exists, then feeds sqlFile (holding the password; root-only,
// so the password is never in a command line or the job output) to mariadb and deletes it. name and user must be valid.
func CreateScript(name, user, sqlFile string) string {
	return fmt.Sprintf(`set -e
f=%[3]s
trap 'rm -f "$f"' EXIT
n=$(mariadb -N -B -e "select count(*) from information_schema.schemata where schema_name='%[1]s'")
[ "$n" = 0 ] || { echo "Database %[1]s already exists: nothing changed"; exit 1; }
n=$(mariadb -N -B -e "select count(*) from mysql.user where User='%[2]s' and Host='%[4]s'")
[ "$n" = 0 ] || { echo "User %[2]s@%[4]s already exists: nothing changed"; exit 1; }
mariadb < "$f"
echo "Created database %[1]s and user %[2]s@%[4]s"
`, name, user, sqlFile, AppHost)
}
