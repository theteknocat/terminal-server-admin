package db

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseBackup(t *testing.T) {
	b, ok := ParseBackup(Entry{"daily_marina_2026-11-12_03h00m_Thursday.sql.gz", 5})
	if !ok || b.Period != "daily" || b.Time.Hour() != 3 || b.Time.Day() != 12 {
		t.Fatalf("daily: %+v %v", b, ok)
	}
	if _, ok := ParseBackup(Entry{"weekly_x_2026-10-02_03h00m_40.sql.gz", 1}); !ok {
		t.Fatal("weekly with week number")
	}
	if _, ok := ParseBackup(Entry{"notes.txt", 1}); ok {
		t.Fatal("junk accepted")
	}
}

func TestGather(t *testing.T) {
	run := func(name string, args ...string) (string, error) {
		if args[len(args)-1] == qSchemas {
			return "information_schema\tutf8\t80\t1\nmarina\tutf8mb4\t329\t72000000\nmysql\tlatin1\t31\t9\n", nil
		}
		return "marina\tmarina\t127.0.0.1\n", nil
	}
	tree := map[string][]Entry{
		"/b/daily":        {{"marina", 0}, {"gone", 0}, {"mysql", 0}},
		"/b/daily/marina": {{"daily_marina_2026-11-11_03h00m_Wednesday.sql.gz", 2}, {"daily_marina_2026-11-12_03h00m_Thursday.sql.gz", 3}},
		"/b/daily/gone":   {{"daily_gone_2026-07-17_03h00m_Friday.sql.gz", 1}},
	}
	list := func(d string) ([]Entry, error) {
		if e, ok := tree[d]; ok {
			return e, nil
		}
		return nil, errors.New("none")
	}
	s := Gather(run, list, func(string) (string, error) { return `{"marina":["marina.example.com"]}`, nil }, "/b")
	if len(s.DBs) != 2 || s.DBs[0].Name != "marina" || !s.DBs[1].Orphan {
		t.Fatalf("%+v", s.DBs)
	}
	d := s.DBs[0]
	if d.Tables != 329 || len(d.Backups) != 2 || d.Last().Day() != 12 || d.Users[0] != "marina@127.0.0.1" || d.Sites[0] != "marina.example.com" {
		t.Fatalf("%+v", d)
	}
}

func TestLinks(t *testing.T) {
	l := ParseLinks(`{"a":["x.com"]}`)
	l2 := l.Toggled("a", "y.com").Toggled("b", "x.com")
	if len(l["a"]) != 1 {
		t.Fatal("Toggled changed the original")
	}
	if got := l2.SitesOf("x.com"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("SitesOf: %v", got)
	}
	if l3 := l2.Toggled("b", "x.com"); l3["b"] != nil {
		t.Fatal("unlinking the last site should drop the entry")
	}
	if len(ParseLinks("garbage")) != 0 {
		t.Fatal("damaged file should be empty")
	}
}

func TestCreate(t *testing.T) {
	for s, ok := range map[string]bool{"shop": true, "shop_2": true, "a-b": false, "x;drop": false, "": false, "b`q": false} {
		if ValidName(s) != ok {
			t.Errorf("ValidName(%q) = %v", s, !ok)
		}
	}
	if !ValidUser("peter-portfolio") || ValidUser("a'b") {
		t.Error("ValidUser")
	}
	p, q := GenPassword(), GenPassword()
	if len(p) != 24 || p == q {
		t.Fatalf("GenPassword %q %q", p, q)
	}
	sql := CreateSQL("shop", "shop", "PW")
	for _, want := range []string{"CREATE USER 'shop'@'127.0.0.1' IDENTIFIED BY 'PW'", "CREATE DATABASE `shop` CHARACTER SET utf8mb4", "GRANT ALL PRIVILEGES ON `shop`.* TO 'shop'@'127.0.0.1';"} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "GRANT OPTION") {
		t.Error("must not grant GRANT OPTION")
	}
	if s := CreateScript("shop", "shop", "/run/tsa-x.sql"); strings.Contains(s, "PW") || !strings.Contains(s, `mariadb < "$f"`) {
		t.Error("script must read the SQL file, never hold the password")
	}
}

func TestDumpAndDelete(t *testing.T) {
	if b, ok := ParseBackup(Entry{"tsa_shop_2026-11-12_23h05m10.sql.gz", 1}); !ok || b.Period != "tsa" || b.Time.Minute() != 5 {
		t.Fatalf("tsa dump name: %+v %v", b, ok)
	}
	if s := DumpScript("/b", "shop", 100<<20, time.Now()); !strings.Contains(s, "mariadb-dump --single-transaction") || !strings.Contains(s, "/b/tsa/shop") || !strings.Contains(s, "-gt 35840 ]") || !strings.Contains(s, "setfacl --set-file=-") {
		t.Fatalf("dump script:\n%s", s)
	}
	if (DeleteSpec{Name: "a-b"}).Validate() == nil || (DeleteSpec{Name: "x", Users: []string{"u'@h"}}).Validate() == nil {
		t.Fatal("Validate let a bad name through")
	}
	s := DeleteScript("/b", DeleteSpec{Name: "shop", DropDB: true, Users: []string{"shop@127.0.0.1"}, Backups: true, KeepTsa: true})
	for _, want := range []string{"DROP DATABASE `shop`", "DROP USER 'shop'@'127.0.0.1'", "rm -rf -- '/b/daily/shop'", `[ "$n" = 1 ]`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "/b/tsa/shop") {
		t.Error("KeepTsa must keep the fresh dump")
	}
	if o := DeleteScript("/b", DeleteSpec{Name: "gone", Backups: true}); strings.Contains(o, "DROP") || !strings.Contains(o, `[ "$n" = 0 ]`) || !strings.Contains(o, "/b/tsa/gone") {
		t.Errorf("orphan delete:\n%s", o)
	}
}

func TestSweep(t *testing.T) {
	root := t.TempDir()
	dir := root + "/tsa/shop"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.Local)
	for _, n := range []string{"tsa_shop_2026-11-12_11h00m00.sql.gz", "tsa_shop_2026-11-13_09h00m00.sql.gz", "notes.txt"} {
		os.WriteFile(dir+"/"+n, nil, 0o600)
	}
	os.MkdirAll(root+"/daily/shop", 0o700)
	os.WriteFile(root+"/daily/shop/daily_shop_2026-01-01_03h00m_Thursday.sql.gz", nil, 0o600)
	if n := Sweep(root, now); n != 1 {
		t.Fatalf("removed %d, want 1 (the day-old dump)", n)
	}
	for _, keep := range []string{dir + "/tsa_shop_2026-11-13_09h00m00.sql.gz", dir + "/notes.txt", root + "/daily/shop/daily_shop_2026-01-01_03h00m_Thursday.sql.gz"} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s should stay", keep)
		}
	}
}

func TestDownloads(t *testing.T) {
	if _, err := StageScript("/b", "/etc/shadow", "/home/peter", "peter"); err == nil {
		t.Fatal("must only stage backups under the root")
	}
	if _, err := StageScript("/b", "/b/daily/x/a.sql.gz", "/home/peter", "root"); err == nil {
		t.Fatal("root has no staging folder")
	}
	s, err := StageScript("/b", "/b/daily/x/daily_x_2026-11-12_03h00m_Thursday.sql.gz", "/home/peter", "peter")
	if err != nil || !strings.Contains(s, "install -m 600 -o peter") || !strings.Contains(s, "d=/home/peter/tsa-transfer") {
		t.Fatalf("%v\n%s", err, s)
	}
	home := t.TempDir()
	dir := home + "/" + TransferDir
	os.MkdirAll(dir, 0o700)
	old, fresh := dir+"/old.sql.gz", dir+"/new.sql.gz"
	os.WriteFile(old, nil, 0o600)
	os.WriteFile(fresh, nil, 0o600)
	os.WriteFile(dir+"/keep.txt", nil, 0o600)
	now := time.Now()
	os.Chtimes(old, now.Add(-25*time.Hour), now.Add(-25*time.Hour))
	list := home + "/list"
	os.WriteFile(list, []byte(dir+"\n/etc\n"), 0o600)
	if n := SweepDownloads(list, now); n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh copy should stay")
	}
}

func TestImportScript(t *testing.T) {
	if _, err := ImportScript("/b", "shop", "utf8mb4", "/home/peter/x.txt", 1, time.Now()); err == nil {
		t.Fatal("only .sql/.sql.gz")
	}
	if _, err := ImportScript("/b", "shop", "utf8mb4; drop", "/home/peter/x.sql", 1, time.Now()); err == nil {
		t.Fatal("charset must be checked")
	}
	s, err := ImportScript("/b", "shop", "utf8mb4", "/home/peter/tsa-transfer/a.sql.gz", 1<<20, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dump, drop := strings.Index(s, "mariadb-dump"), strings.Index(s, "DROP DATABASE")
	for _, want := range []string{"zcat \"$f\"", "/^(CREATE DATABASE|USE )/d", "CREATE DATABASE `shop` CHARACTER SET utf8mb4", "[ ! -L \"$f\" ]"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if dump < 0 || drop < dump {
		t.Error("the backup must come before the drop")
	}
}

func TestUsedElsewhere(t *testing.T) {
	run := func(grants string, err error) Snapshot {
		return Gather(func(_ string, args ...string) (string, error) {
			switch args[len(args)-1] {
			case qSchemas:
				return "shop\tutf8mb4\t1\t10\n", nil
			case qGrants:
				return grants, err
			}
			return "", nil
		}, func(string) ([]Entry, error) { return nil, nil }, func(string) (string, error) { return "", nil }, "/b")
	}
	s := run("shop\tonly\tlocalhost\nshop\tbackup\tlocalhost\n*\tbackup\tlocalhost\nshop\ttbl\tlocalhost\nblog\ttbl\tlocalhost\n", nil)
	if s.UsedElsewhere("only@localhost", "shop") || !s.UsedElsewhere("backup@localhost", "shop") || !s.UsedElsewhere("tbl@localhost", "shop") {
		t.Errorf("grants: %v", s.Grants)
	}
	if !run("", errors.New("denied")).UsedElsewhere("only@localhost", "shop") {
		t.Error("unreadable grants must keep every user")
	}
}
