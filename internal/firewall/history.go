package firewall

import (
	"encoding/json"
	"net/netip"
	"time"

	"tsa/internal/clean"
)

// Record is one past ban of an address, from fail2ban's database.
type Record struct {
	Jail    string
	When    time.Time
	Length  time.Duration
	Count   int      // how many times the address had been banned when this one was made
	Matches []string // the log lines that triggered it
}

// historyScript reads fail2ban's database read-only (the sqlite3 command isn't installed here, Python's module is).
const historyScript = `import sqlite3,json,sys
c=sqlite3.connect('file:/var/lib/fail2ban/fail2ban.sqlite3?mode=ro',uri=True)
out=[]
for jail,t,bt,bc,d in c.execute('select jail,timeofban,bantime,bancount,data from bans where ip=? order by timeofban desc limit 20',(sys.argv[1],)):
    try: m=json.loads(d if isinstance(d,str) else d.decode()).get('matches',[])
    except Exception: m=[]
    out.append({'jail':jail,'time':t,'bantime':bt,'count':bc,'matches':[''.join(x) if isinstance(x,list) else str(x) for x in m][:12]})
print(json.dumps(out))`

// History returns the past bans of ip, newest first. run executes a command (python3 reads the database).
func History(run func(name string, args ...string) (string, error), ip string) []Record {
	if _, err := netip.ParseAddr(ip); err != nil {
		return nil
	}
	out, err := run("python3", "-I", "-c", historyScript, ip)
	if err != nil {
		return nil
	}
	return ParseHistory(out)
}

// ParseHistory reads historyScript's JSON.
func ParseHistory(s string) []Record {
	var raw []struct {
		Jail    string   `json:"jail"`
		Time    int64    `json:"time"`
		Bantime int64    `json:"bantime"`
		Count   int      `json:"count"`
		Matches []string `json:"matches"`
	}
	if json.Unmarshal([]byte(s), &raw) != nil {
		return nil
	}
	var r []Record
	for _, x := range raw {
		for i, m := range x.Matches { // log lines as fail2ban stored them
			x.Matches[i] = clean.Text(m)
		}
		r = append(r, Record{x.Jail, time.Unix(x.Time, 0), time.Duration(x.Bantime) * time.Second, x.Count, x.Matches})
	}
	return r
}
