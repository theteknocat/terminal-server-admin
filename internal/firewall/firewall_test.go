package firewall

import (
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func fx(t *testing.T, n string) string {
	b, err := os.ReadFile("../../testdata/firewall/" + n)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParse(t *testing.T) {
	z := ParseListAll(fx(t, "fw-list-all.txt"))
	if z.Name != "public" || !reflect.DeepEqual(z.Services, []string{"cockpit", "dhcpv6-client", "http", "https", "ssh"}) ||
		!reflect.DeepEqual(z.Ports, []string{"2222/tcp", "8891/tcp"}) || len(z.RichRules) != 0 {
		t.Errorf("zone: %+v", z)
	}
	z = ParseListAll("public (active)\n  services: ssh\n  rich rules: \n\trule family=\"ipv4\" source address=\"1.2.3.4\" drop\n")
	if len(z.RichRules) != 1 {
		t.Errorf("rich: %+v", z)
	}
	if got := ParseJailList(fx(t, "f2b-status.txt")); !reflect.DeepEqual(got, []string{"sshd"}) {
		t.Errorf("jails: %v", got)
	}
	j := ParseJail(fx(t, "f2b-sshd.txt"))
	if j.Name != "sshd" || j.TotalFailed != 2 || j.CurBanned != 0 || len(j.Banned) != 0 {
		t.Errorf("jail: %+v", j)
	}
	j = ParseJail("Status for the jail: sshd\n|- Actions\n   |- Currently banned: 2\n   `- Banned IP list:\t1.2.3.4 5.6.7.8\n")
	if j.CurBanned != 2 || !reflect.DeepEqual(j.Banned, []string{"1.2.3.4", "5.6.7.8"}) {
		t.Errorf("jail banned: %+v", j)
	}
	ls := ParseSS(fx(t, "ss-tln.txt"))
	if len(ls) != 12 || ls[1].Addr != "0.0.0.0" || ls[1].Port != 2222 || ls[8].Public() || !ls[2].Public() {
		t.Errorf("ss: %+v", ls)
	}
}

func TestGatherFixture(t *testing.T) {
	run := func(name string, args ...string) (string, error) {
		switch name + " " + strings.Join(args, " ") {
		case "firewall-cmd --list-all":
			return fx(t, "fw-list-all.txt"), nil
		case "ss -tlnp":
			return fx(t, "ss-tln.txt"), nil
		case "fail2ban-client status":
			return fx(t, "f2b-status.txt"), nil
		case "fail2ban-client status sshd":
			return fx(t, "f2b-sshd.txt"), nil
		}
		return "", os.ErrNotExist
	}
	read := func(p string) (string, error) {
		b, err := os.ReadFile("../../testdata" + p)
		return string(b), err
	}
	s := Gather(run, read)
	if s.Err != "" || s.JailErr != "" || len(s.Jails) != 1 || len(s.Bans) != 0 {
		t.Fatalf("%+v", s)
	}
	var txt []string
	for _, f := range s.Findings {
		txt = append(txt, f.Text)
	}
	all := strings.Join(txt, "|")
	for _, want := range []string{"port 22 is open", "port 9090 is open", "port 8891 is open in the firewall but only listens on loopback", "port 3306 listens"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing finding %q in %v", want, txt)
		}
	}
	if len(s.Findings) != 4 || !s.Findings[0].Warn {
		t.Errorf("findings: %v", txt)
	}
	if ip, ok := ParseRich(`rule family="ipv4" source address="1.2.3.4/32" drop`); !ok || ip != "1.2.3.4/32" {
		t.Error("rich")
	}
}

func TestSSProcs(t *testing.T) {
	ls := ParseSS("State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\nLISTEN 0 128 0.0.0.0:2222 0.0.0.0:* users:((\"sshd\",pid=812,fd=3))\nLISTEN 0 128 [::]:2222 [::]:* users:((\"sshd\",pid=812,fd=4),(\"sshd\",pid=9,fd=5))\n")
	if len(ls) != 2 || !reflect.DeepEqual(ls[0].Procs, []string{"sshd"}) || !reflect.DeepEqual(ls[1].Procs, []string{"sshd"}) {
		t.Errorf("%+v", ls)
	}
}

func TestBanTargets(t *testing.T) {
	me := netip.MustParseAddr("203.0.113.7")
	for in, want := range map[string]string{"1.2.3.4": "1.2.3.4/32", "1.2.3.77/24": "1.2.3.0/24", "::ffff:1.2.3.4": "1.2.3.4/32", "2001:db8::5": "2001:db8::5/128"} {
		p, err := ParseTarget(in)
		if err != nil || p.String() != want {
			t.Errorf("%s -> %v %v, want %s", in, p, err, want)
		}
	}
	if _, err := ParseTarget("nope"); err == nil {
		t.Error("garbage accepted")
	}
	for _, bad := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.0/16", "0.0.0.0/4", "203.0.113.0/24", "2001:db8::/16", "fe80::1"} {
		p, _ := ParseTarget(bad)
		if Refuse(p, me) == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
	for _, ok := range []string{"8.8.8.8", "8.8.0.0/16", "2a00:1450::/32"} {
		p, _ := ParseTarget(ok)
		if err := Refuse(p, me); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	if p, _ := ParseTarget("8.8.0.0/16"); !Wide(p) {
		t.Error("/16 should be wide")
	}
	if p, _ := ParseTarget("8.8.8.0/24"); Wide(p) {
		t.Error("/24 should not be wide")
	}
}

func TestBanScripts(t *testing.T) {
	p, _ := ParseTarget("8.8.8.0/24")
	notes := WithNote(nil, p, Note{Note: "it's a bot", From: "logs"})
	b := BanScript(p, notes)
	for _, want := range []string{"--new-ipset=tsa-block --type=hash:net", `rule source ipset="tsa-block" drop`, "--add-entry='8.8.8.0/24'", "base64 -d > /etc/tsa/bans.json.new"} {
		if !strings.Contains(b, want) {
			t.Errorf("ban script lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(b, "it's a bot") { // the note travels base64-encoded, never raw in the shell
		t.Error("note leaked into the script")
	}
	p6, _ := ParseTarget("2a00:1450::/32")
	if b := BanScript(p6, nil); !strings.Contains(b, "tsa-block6") || !strings.Contains(b, "family=inet6") {
		t.Error("v6 script")
	}
	u := UnbanScript(p, Without(notes, p))
	if !strings.Contains(u, "--remove-entry='8.8.8.0/24'") || len(ParseNotes("{}")) != 0 {
		t.Error("unban script")
	}
}

func TestLookupParsers(t *testing.T) {
	var in Info
	ip := netip.MustParseAddr("8.8.8.8")
	rd := `{"name":"GOGL","country":"US","cidr0_cidrs":[{"v4prefix":"8.8.8.0","length":24},{"v4prefix":"9.9.9.0","length":24}],
	 "entities":[{"roles":["registrant"],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","Google LLC"]]]}]}`
	if err := parseRDAP([]byte(rd), ip, &in); err != nil || in.Registered.String() != "8.8.8.0/24" || in.Owner != "Google LLC (GOGL)" {
		t.Errorf("rdap: %+v %v", in, err)
	}
	if err := parseCymru("15169 | 8.8.8.0/24 | US | arin | 2023-12-28", &in); err != nil || in.ASN != "15169" || in.Announced.String() != "8.8.8.0/24" {
		t.Errorf("cymru: %+v", in)
	}
	if n := parseCymruAS("15169 | US | arin | 2000-03-30 | GOOGLE, US"); n != "GOOGLE, US" {
		t.Errorf("as name %q", n)
	}
	if got := cymruName(ip); got != "8.8.8.8.origin.asn.cymru.com" {
		t.Error(got)
	}
	if got := cymruName(netip.MustParseAddr("2001:db8::1")); !strings.HasPrefix(got, "1.0.0.0.") || !strings.HasSuffix(got, ".origin6.asn.cymru.com") {
		t.Error(got)
	}
}

func TestJailRichRulesAreNotListedTwice(t *testing.T) {
	bans := []Ban{{IP: "74.248.37.250", Rule: `rule family="ipv4" source address="74.248.37.250" reject`}, {IP: "192.0.2.7", Rule: "rule ..."},
		{IP: "74.248.37.250", Jail: "tsa-probes"}, {IP: "216.25.88.0/21", Rule: "tsa"}}
	got := dropJailRules(bans)
	if len(got) != 3 || got[0].IP != "192.0.2.7" || got[1].Jail != "tsa-probes" {
		t.Errorf("%+v", got)
	}
}

func TestBanTimesClustersHistory(t *testing.T) {
	m := ParseBanTimes("74.248.37.250\t2026-11-05 23:59:46 + 86400 = 2026-11-06 23:59:46\n167.172.201.114\t2026-11-06 00:25:40 + 86400 = 2026-11-07 00:25:40\n")
	if b := m["74.248.37.250"]; b[1].Sub(b[0]) != 24*time.Hour || b[0].Hour() != 23 {
		t.Errorf("%v", m)
	}
	bans := []Ban{{IP: "195.178.110.1"}, {IP: "195.178.110.9"}, {IP: "195.178.110.31"}, {IP: "45.148.10.5"}, {IP: "216.25.88.0/21"}, {IP: "45.148.10.6"}}
	SortBans(bans)
	if got := Groups(bans, 3); !reflect.DeepEqual(got, []int{GroupNone, GroupNone, GroupStart, GroupMid, GroupEnd, GroupNone}) {
		t.Errorf("%v %v", got, bans)
	}
	r := ParseHistory(`[{"jail":"tsa-probes","time":1794010019,"bantime":86400,"count":2,"matches":["1.2.3.4 - - [x] \"GET /wp-json/ HTTP/1.1\" 444 0"]}]`)
	if len(r) != 1 || r[0].Count != 2 || r[0].Length != 24*time.Hour || len(r[0].Matches) != 1 {
		t.Errorf("%+v", r)
	}
	if History(func(string, ...string) (string, error) { return "", nil }, "not an ip") != nil {
		t.Error("an invalid address must not reach the command")
	}
}

func TestNewBlocksRecordTheTime(t *testing.T) {
	p, _ := ParseTarget("8.8.8.8")
	n := WithNote(nil, p, Note{})[p.String()]
	if _, err := time.Parse("2006-01-02 15:04", n.Added); err != nil {
		t.Errorf("Added %q should be date and time", n.Added)
	}
}

func TestJailConfigParsing(t *testing.T) {
	if n, ok := ParseNum("86400\n"); !ok || n != 86400 {
		t.Error("num")
	}
	if _, ok := ParseNum("ERROR: nope"); ok {
		t.Error("garbage must not parse")
	}
	got := ParseList("|- Current monitored log file(s):\n`- /var/log/nginx/access.log\n   /var/log/nginx/*.access.log\n")
	if !reflect.DeepEqual(got, []string{"/var/log/nginx/access.log", "/var/log/nginx/*.access.log"}) {
		t.Errorf("%v", got)
	}
	if got := ParseList("127.0.0.1/8 ::1"); len(got) != 2 {
		t.Errorf("%v", got)
	}
	if v := IniValue("[DEFAULT]\n# banaction = no\nbanaction = firewallcmd-rich-rules\n", "banaction"); v != "firewallcmd-rich-rules" {
		t.Errorf("%q", v)
	}
	run := func(name string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "status":
			return "Status\n`- Jail list:   tsa-probes\n", nil
		case "status tsa-probes":
			return "Status for the jail: tsa-probes\n", nil
		case "get tsa-probes bantime":
			return "86400\n", nil
		case "get tsa-probes findtime":
			return "600\n", nil
		case "get tsa-probes maxretry":
			return "2\n", nil
		case "get tsa-probes logpath":
			return "|- Current monitored log file(s):\n`- /var/log/nginx/access.log\n", nil
		case "--list-all":
			return "public (active)\n  services: ssh\n", nil
		}
		return "", os.ErrNotExist
	}
	s := Gather(run, func(string) (string, error) { return "", os.ErrNotExist })
	if len(s.Jails) != 1 || !s.Jails[0].HasCfg || s.Jails[0].MaxRetry != 2 || s.Jails[0].BanTime != 86400 || len(s.Jails[0].Paths) != 1 {
		t.Errorf("%+v", s.Jails)
	}
}

func TestParseRealLogpathOutput(t *testing.T) { // captured from the server, 2026-11-06
	out := "Current monitored log file(s):\n|- /var/log/nginx/access.log\n|- /var/log/nginx/marina.example.com.access.log\n|- /var/log/nginx/peter-epp.dev.access.log\n|- /var/log/nginx/ai-for-dummies.info.access.log\n|- /var/log/nginx/misc.peter-epp.dev.access.log\n`- /var/log/nginx/stats.peter-epp.dev.access.log\n"
	if got := ParseList(out); len(got) != 6 || got[5] != "/var/log/nginx/stats.peter-epp.dev.access.log" {
		t.Errorf("%v", got)
	}
}

func TestAllowFileRoundTrip(t *testing.T) {
	base := BaseIgnore("[DEFAULT]\nbantime = 1\n")
	l := AllowAdd(nil, Allowed{Addr: "203.0.113.7", Added: "2026-11-06 10:00", Note: "home | cabin"})
	f := AllowFile(base, l)
	if !strings.Contains(f, "ignoreip = 127.0.0.1/8 ::1 203.0.113.7\n") {
		t.Fatalf("ignoreip line wrong:\n%s", f)
	}
	got := ParseAllow(f)
	if len(got) != 1 || got[0].Addr != "203.0.113.7" || got[0].Added != "2026-11-06 10:00" || got[0].Note != "home / cabin" {
		t.Fatalf("round trip: %+v", got)
	}
	if len(AllowRemove(l, "203.0.113.7")) != 0 {
		t.Fatal("remove")
	}
	s := AllowScript(base, nil)
	if !strings.Contains(s, `rm -f "$f"`) || !strings.Contains(s, "fail2ban-client -t") || strings.Contains(s, "restart") || !strings.Contains(s, "fail2ban-client reload") {
		t.Fatalf("script:\n%s", s)
	}
	if _, err := ParseAllowAddr("0.0.0.0/2"); err == nil {
		t.Fatal("too-wide range must be refused")
	}
	if a, err := ParseAllowAddr("203.0.113.0/24"); err != nil || a != "203.0.113.0/24" {
		t.Fatal(a, err)
	}
}

func TestMatchBan(t *testing.T) {
	r := Ban{IP: "192.0.2.0/24", Rule: "tsa", Note: Note{Note: "Palo Alto scanner", Owner: "Example Net"}}
	j := Ban{IP: "203.0.113.9", Jail: "sshd"}
	for _, c := range []struct {
		b    Ban
		q    string
		want bool
	}{{r, "", true}, {r, "192.0.2.77", true}, {j, "192.0.2.77", false}, {r, "192.0.0.0/16", true}, {r, "palo", true}, {r, "EXAMPLE", true}, {j, "sshd", true}, {j, "palo", false}, {j, "203.0.113.9", true}} {
		if got := MatchBan(c.b, c.q); got != c.want {
			t.Errorf("MatchBan(%s, %q) = %v", c.b.IP, c.q, got)
		}
	}
}

func TestBlockOverlapReplacesFail2banBans(t *testing.T) {
	s := &Snapshot{Bans: []Ban{
		{IP: "203.0.113.7", Jail: "sshd"},
		{IP: "203.0.113.200", Jail: "tsa-probes"},
		{IP: "198.51.100.1", Jail: "sshd"},
		{IP: "203.0.113.7", Rule: "tsa"},
	}}
	single, _ := ParseTarget("203.0.113.7")
	if r := BlockOverlap(single, s).Replace; len(r) != 1 || r[0].Jail != "sshd" {
		t.Fatalf("single address: %+v", r)
	}
	wide, _ := ParseTarget("203.0.113.0/24")
	if r := BlockOverlap(wide, s).Replace; len(r) != 2 {
		t.Fatalf("/24 should replace both fail2ban bans inside it, got %+v", r)
	}
}

func TestAllowMineRoundTrip(t *testing.T) {
	list := []Allowed{{Addr: "203.0.113.7", Added: "2026-11-11 10:00", Note: "home", Mine: true}, {Addr: "198.51.100.0/24", Added: "2026-11-11 10:05", Note: "office"}}
	got := ParseAllow(AllowFile([]string{"127.0.0.1/8"}, list))
	if !reflect.DeepEqual(got, list) {
		t.Fatalf("round trip: %+v", got)
	}
	// an old three-field line is not marked
	if old := ParseAllow("# tsa: 203.0.113.7 | 2026-11-01 09:00 | home\n"); len(old) != 1 || old[0].Mine {
		t.Fatalf("old line: %+v", old)
	}
}
