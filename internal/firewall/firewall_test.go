package firewall

import (
	"os"
	"reflect"
	"strings"
	"testing"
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
		!reflect.DeepEqual(z.Ports, []string{"2232/tcp", "8891/tcp"}) || len(z.RichRules) != 0 {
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
	if len(ls) != 12 || ls[1].Addr != "0.0.0.0" || ls[1].Port != 2232 || ls[8].Public() || !ls[2].Public() {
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
	ls := ParseSS("State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\nLISTEN 0 128 0.0.0.0:2232 0.0.0.0:* users:((\"sshd\",pid=812,fd=3))\nLISTEN 0 128 [::]:2232 [::]:* users:((\"sshd\",pid=812,fd=4),(\"sshd\",pid=9,fd=5))\n")
	if len(ls) != 2 || !reflect.DeepEqual(ls[0].Procs, []string{"sshd"}) || !reflect.DeepEqual(ls[1].Procs, []string{"sshd"}) {
		t.Errorf("%+v", ls)
	}
}
