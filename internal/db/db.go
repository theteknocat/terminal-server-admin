// Package db reads MariaDB state for the Databases screen: databases, their users and their backups.
package db

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Backup is one AutoMariaDBBackup dump (file name parsed, mtime is not trusted).
type Backup struct {
	File   string
	Period string // daily, weekly, monthly, or tsa (tsa's own short-lived dumps)
	Time   time.Time
	Size   int64
}

// DB is one database as the screen shows it.
type DB struct {
	Name    string
	Charset string
	Tables  int
	Bytes   int64
	Users   []string // "user@host" with privileges on this database
	Sites   []string // domains linked to it in tsa's links file
	Backups []Backup // newest first
	Orphan  bool     // backups exist but the database does not
}

// Last is the newest backup time, zero when there is none.
func (d DB) Last() time.Time {
	if len(d.Backups) == 0 {
		return time.Time{}
	}
	return d.Backups[0].Time
}

// Snapshot is everything the Databases screen shows. Err is set when MariaDB could not be read.
type Snapshot struct {
	Err      string
	DBs      []DB
	Links    Links               // the links file as read
	Grants   map[string][]string // "user@host" -> every database it has some right in, "*" = server-wide
	NoGrants bool                // that couldn't be read: no user can be called unused
}

// Entry is a file in a backup directory.
type Entry struct {
	Name string
	Size int64
}

var system = map[string]bool{"information_schema": true, "performance_schema": true, "sys": true, "mysql": true}

// backupRe matches AutoMariaDBBackup's daily_<db>_2026-11-12_03h00m_Thursday.sql.gz and tsa's tsa_<db>_2026-11-12_23h05m10.sql.gz.
var backupRe = regexp.MustCompile(`^(daily|weekly|monthly|tsa)_.+_(\d{4}-\d{2}-\d{2})_(\d{2})h(\d{2})m(?:\d{2})?(?:_[^_.]+)?\.sql\.gz$`)

// ParseBackup reads a dump file name; ok is false for anything else.
func ParseBackup(e Entry) (Backup, bool) {
	m := backupRe.FindStringSubmatch(e.Name)
	if m == nil {
		return Backup{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", m[2]+" "+m[3]+":"+m[4], time.Local)
	if err != nil {
		return Backup{}, false
	}
	return Backup{File: e.Name, Period: m[1], Time: t, Size: e.Size}, true
}

// ParseSchemas reads `select name, charset, table count, bytes` rows (tab separated, no header).
func ParseSchemas(out string) []DB {
	var dbs []DB
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(ln, "\t")
		if len(f) < 4 || system[f[0]] {
			continue
		}
		n, _ := strconv.Atoi(f[2])
		b, _ := strconv.ParseInt(strings.Split(f[3], ".")[0], 10, 64)
		dbs = append(dbs, DB{Name: f[0], Charset: f[1], Tables: n, Bytes: b})
	}
	return dbs
}

// ParseUsers reads `select Db, User, Host` rows into database name -> "user@host" list.
func ParseUsers(out string) map[string][]string {
	m := map[string][]string{}
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(ln, "\t")
		if len(f) < 3 {
			continue
		}
		name := strings.ReplaceAll(f[0], `\_`, "_") // mysql.db escapes underscores
		m[name] = append(m[name], f[1]+"@"+f[2])
	}
	return m
}

const (
	qSchemas = "select s.schema_name, s.default_character_set_name, count(t.table_name), coalesce(sum(t.data_length+t.index_length),0) " +
		"from information_schema.schemata s left join information_schema.tables t on t.table_schema=s.schema_name " +
		"group by s.schema_name, s.default_character_set_name order by s.schema_name"
	qUsers = "select Db, User, Host from mysql.db order by Db, User"
	// every right that DROP USER would take with it; "*" is server-wide (global privileges or a granted role)
	qGrants = "select Db, User, Host from mysql.db union select Db, User, Host from mysql.tables_priv " +
		"union select Db, User, Host from mysql.columns_priv union select Db, User, Host from mysql.procs_priv " +
		"union select '*', User, Host from mysql.roles_mapping " +
		"union select '*', User, Host from mysql.user where concat(char(39), User, char(39, 64, 39), Host, char(39)) in " + // 'user'@'host'
		"(select grantee from information_schema.user_privileges where privilege_type <> 'USAGE' or is_grantable = 'YES')"
)

// Gather asks MariaDB and the backup tree (backupRoot/{daily,weekly,monthly}/<db>/). list returns a directory's files.
func Gather(run func(name string, args ...string) (string, error), list func(dir string) ([]Entry, error), read func(path string) (string, error), backupRoot string) Snapshot {
	out, err := run("mariadb", "-N", "-B", "-e", qSchemas)
	if err != nil {
		return Snapshot{Err: strings.TrimSpace(err.Error() + " " + out)}
	}
	dbs := ParseSchemas(out)
	var users map[string][]string
	if uo, err := run("mariadb", "-N", "-B", "-e", qUsers); err == nil {
		users = ParseUsers(uo)
	}
	var grants map[string][]string
	gout, gerr := run("mariadb", "-N", "-B", "-e", qGrants)
	if gerr == nil {
		grants = map[string][]string{}
		for scope, us := range ParseUsers(gout) {
			for _, u := range us {
				grants[u] = append(grants[u], scope)
			}
		}
	}
	byName := map[string]*DB{}
	for i := range dbs {
		dbs[i].Users = users[dbs[i].Name]
		byName[dbs[i].Name] = &dbs[i]
	}
	orphans := map[string]*DB{}
	for _, period := range []string{"daily", "weekly", "monthly", TsaDir} {
		dirs, err := list(backupRoot + "/" + period)
		if err != nil {
			continue
		}
		for _, d := range dirs { // a database's directory shows up as an entry named after it
			if system[d.Name] {
				continue
			}
			files, err := list(backupRoot + "/" + period + "/" + d.Name)
			if err != nil {
				continue
			}
			target := byName[d.Name]
			if target == nil {
				if orphans[d.Name] == nil {
					orphans[d.Name] = &DB{Name: d.Name, Orphan: true}
				}
				target = orphans[d.Name]
			}
			for _, f := range files {
				if b, ok := ParseBackup(f); ok {
					target.Backups = append(target.Backups, b)
				}
			}
		}
	}
	for _, o := range orphans {
		dbs = append(dbs, *o)
	}
	lt, _ := read(LinksPath)
	links := ParseLinks(lt)
	for i := range dbs {
		dbs[i].Sites = links[dbs[i].Name]
	}
	for i := range dbs {
		sort.Slice(dbs[i].Backups, func(a, b int) bool { return dbs[i].Backups[a].Time.After(dbs[i].Backups[b].Time) })
	}
	sort.SliceStable(dbs, func(a, b int) bool { return !dbs[a].Orphan && dbs[b].Orphan })
	return Snapshot{DBs: dbs, Links: links, Grants: grants, NoGrants: gerr != nil}
}

// UsedElsewhere reports whether dropping user ("user@host") along with database name would take away other rights too.
// Not knowing counts as yes.
func (s Snapshot) UsedElsewhere(user, name string) bool {
	return s.NoGrants || slices.ContainsFunc(s.Grants[user], func(scope string) bool { return scope != name })
}
