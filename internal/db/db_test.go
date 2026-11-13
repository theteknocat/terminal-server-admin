package db

import (
	"errors"
	"testing"
)

func TestParseBackup(t *testing.T) {
	b, ok := ParseBackup(Entry{"daily_mementopoodles_2026-11-12_03h00m_Thursday.sql.gz", 5})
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
			return "information_schema\tutf8\t80\t1\nmementopoodles\tutf8mb4\t329\t72000000\nmysql\tlatin1\t31\t9\n", nil
		}
		return "mementopoodles\tmementopoodles\t127.0.0.1\n", nil
	}
	tree := map[string][]Entry{
		"/b/daily":                {{"mementopoodles", 0}, {"gone", 0}, {"mysql", 0}},
		"/b/daily/mementopoodles": {{"daily_mementopoodles_2026-11-11_03h00m_Wednesday.sql.gz", 2}, {"daily_mementopoodles_2026-11-12_03h00m_Thursday.sql.gz", 3}},
		"/b/daily/gone":           {{"daily_gone_2026-07-17_03h00m_Friday.sql.gz", 1}},
	}
	list := func(d string) ([]Entry, error) {
		if e, ok := tree[d]; ok {
			return e, nil
		}
		return nil, errors.New("none")
	}
	s := Gather(run, list, func(string) (string, error) { return `{"mementopoodles":["mementopoodles.ca"]}`, nil }, "/b")
	if len(s.DBs) != 2 || s.DBs[0].Name != "mementopoodles" || !s.DBs[1].Orphan {
		t.Fatalf("%+v", s.DBs)
	}
	d := s.DBs[0]
	if d.Tables != 329 || len(d.Backups) != 2 || d.Last().Day() != 12 || d.Users[0] != "mementopoodles@127.0.0.1" || d.Sites[0] != "mementopoodles.ca" {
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
