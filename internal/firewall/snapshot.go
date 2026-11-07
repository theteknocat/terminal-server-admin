package firewall

import (
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Ban is one blocked address: a fail2ban ban (Jail set) or a manual firewalld rich rule (Jail empty).
type Ban struct {
	IP           string // address or CIDR as shown
	Jail         string // fail2ban jail; "" for the others
	Rule         string // "tsa" for an entry of our ipset, else the text of a hand-made rich rule
	Prefix       netip.Prefix
	Note         Note      // tsa bans only
	Since, Until time.Time // fail2ban bans: when the ban started and ends (server time)
}

// PortRow is one line of the ports table.
type PortRow struct {
	Port   int
	Via    string // firewalld service name, "port" for a directly opened port, "" = not open
	Listen string // "all addresses", "loopback only" or "" for nothing listening
	Procs  []string
}

// Defaults are the fail2ban settings shared by all jails, read from its config files.
type Defaults struct {
	BanAction string // jail.d/00-firewalld.conf
	IgnoreIP  string // jail.local
}

// Finding is something worth a look in the open-vs-listening comparison.
type Finding struct {
	Warn bool
	Text string
}

// Snapshot is everything the Firewall screen shows. Err is set when firewalld could not be read at all.
type Snapshot struct {
	Err       string
	Zone      Zone
	Ports     []PortRow // every tcp port that is open in the firewall or has a listener, by port
	Jails     []Jail
	JailErr   string // fail2ban unreadable; firewalld part still shown
	Bans      []Ban
	Notes     map[string]Note // the notes file as read (tsa bans)
	F2B       Defaults        // fail2ban settings that apply to every jail, from its config files
	Allow     []Allowed       // addresses fail2ban never bans, from tsa's drop-in
	AllowBase []string        // what jail.local already exempts (the drop-in repeats it)
	Findings  []Finding
}

var portRe = regexp.MustCompile(`<port\s+[^>]*>`)

// ParseServiceXML returns the tcp ports of a firewalld service definition ("22/tcp"); ranges are kept as "a-b/tcp".
func ParseServiceXML(x string) []string {
	var ps []string
	for _, tag := range portRe.FindAllString(x, -1) {
		get := func(k string) string {
			m := regexp.MustCompile(k + `="([^"]*)"`).FindStringSubmatch(tag)
			if m == nil {
				return ""
			}
			return m[1]
		}
		if get("protocol") == "tcp" && get("port") != "" {
			ps = append(ps, get("port")+"/tcp")
		}
	}
	return ps
}

var richRe = regexp.MustCompile(`source address="([^"]+)".*\b(drop|reject)\b`)

// ParseRich reads a "source address=... drop|reject" rich rule; ok is false for any other rule.
func ParseRich(rule string) (ip string, ok bool) {
	m := richRe.FindStringSubmatch(rule)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// Gather builds a Snapshot. run executes a command (fixture mode reads canned output), read returns a file's text.
func Gather(run func(name string, args ...string) (string, error), read func(path string) (string, error)) Snapshot {
	var s Snapshot
	out, err := run("firewall-cmd", "--list-all")
	if err != nil {
		s.Err = strings.TrimSpace(err.Error() + " " + out)
		return s
	}
	s.Zone = ParseListAll(out)
	open := map[int]bool{}
	via := map[int]string{}
	addPort := func(p, label string) {
		lo, hi, _ := strings.Cut(strings.TrimSuffix(p, "/tcp"), "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			return
		}
		b := a
		if hi != "" {
			b, _ = strconv.Atoi(hi)
		}
		for n := a; n <= b && n-a < 1000; n++ {
			open[n] = true
		}
		via[a] = label
	}
	for _, sv := range s.Zone.Services {
		var ports []string
		for _, dir := range []string{"/etc/firewalld/services/", "/usr/lib/firewalld/services/"} {
			if x, err := read(dir + sv + ".xml"); err == nil {
				ports = ParseServiceXML(x)
				break
			}
		}
		for _, p := range ports {
			addPort(p, sv)
		}
	}
	for _, p := range s.Zone.Ports {
		if strings.HasSuffix(p, "/tcp") {
			addPort(p, "port")
		}
	}
	if out, err := run("ss", "-tlnp"); err == nil {
		ls := ParseSS(out)
		s.Findings = Findings(open, ls, s.Zone)
		s.Ports = portRows(via, ls)
	}
	for _, r := range s.Zone.RichRules {
		if ip, ok := ParseRich(r); ok {
			s.Bans = append(s.Bans, Ban{IP: ip, Rule: r})
		}
	}
	if t, err := read("/etc/fail2ban/jail.d/00-firewalld.conf"); err == nil {
		s.F2B.BanAction = IniValue(t, "banaction")
	}
	if t, err := read("/etc/fail2ban/jail.local"); err == nil {
		s.F2B.IgnoreIP = IniValue(t, "ignoreip")
		s.AllowBase = BaseIgnore(t)
	} else {
		s.AllowBase = BaseIgnore("")
	}
	if t, err := read(AllowPath); err == nil {
		s.Allow = ParseAllow(t)
	}
	nt, _ := read(NotesPath)
	s.Notes = ParseNotes(nt)
	for _, set := range []string{"tsa-block", "tsa-block6"} {
		eo, err := run("firewall-cmd", "--ipset="+set, "--get-entries")
		if err != nil { // the ipset doesn't exist yet
			continue
		}
		for _, e := range strings.Fields(eo) {
			p, err := ParseTarget(e)
			if err != nil {
				continue
			}
			shown := p.String()
			if p.IsSingleIP() {
				shown = p.Addr().String()
			}
			s.Bans = append(s.Bans, Ban{IP: shown, Rule: "tsa", Prefix: p, Note: s.Notes[p.String()]})
		}
	}
	out, err = run("fail2ban-client", "status")
	if err != nil {
		s.JailErr = strings.TrimSpace(err.Error() + " " + out)
		return s
	}
	for _, name := range ParseJailList(out) {
		jo, err := run("fail2ban-client", "status", name)
		if err != nil {
			s.JailErr = name + ": " + strings.TrimSpace(err.Error()+" "+jo)
			continue
		}
		j := ParseJail(jo)
		if j.Name == "" {
			j.Name = name
		}
		j.readConfig(run, name)
		s.Jails = append(s.Jails, j)
		times := map[string][2]time.Time{}
		if to, err := run("fail2ban-client", "get", name, "banip", "--with-time"); err == nil {
			times = ParseBanTimes(to)
		}
		for _, ip := range j.Banned {
			s.Bans = append(s.Bans, Ban{IP: ip, Jail: j.Name, Since: times[ip][0], Until: times[ip][1]})
		}
	}
	s.Bans = dropJailRules(s.Bans)
	SortBans(s.Bans)
	return s
}

// dropJailRules removes the hand-made-looking rich rules that are really fail2ban's own: its ban action
// (firewallcmd-rich-rules) adds one rich rule per ban, so a rule for an address a jail has banned is that ban, not a second one.
func dropJailRules(bans []Ban) []Ban {
	inJail := map[string]bool{}
	for _, b := range bans {
		if b.Jail != "" {
			inJail[b.IP] = true
		}
	}
	var out []Ban
	for _, b := range bans {
		if b.Jail == "" && b.Rule != "tsa" && inJail[b.IP] {
			continue
		}
		out = append(out, b)
	}
	return out
}

// Findings compares open firewall ports with what listens. UDP is ignored. Docker-published ports bypass firewalld, so a
// loopback-only listener (Umami) is not a finding.
func Findings(open map[int]bool, ls []Listener, z Zone) []Finding {
	var f []Finding
	listen, public := map[int]bool{}, map[int]bool{}
	for _, l := range ls {
		listen[l.Port] = true
		if l.Public() {
			public[l.Port] = true
		}
	}
	seen := map[int]bool{}
	for p := range open {
		switch {
		case !listen[p]:
			f = append(f, Finding{true, "port " + strconv.Itoa(p) + " is open in the firewall but nothing listens on it"})
		case !public[p]:
			f = append(f, Finding{false, "port " + strconv.Itoa(p) + " is open in the firewall but only listens on loopback"})
		}
	}
	for _, l := range ls {
		if l.Public() && !open[l.Port] && !seen[l.Port] {
			seen[l.Port] = true
			f = append(f, Finding{false, "port " + strconv.Itoa(l.Port) + " listens on all addresses but the firewall does not open it (blocked only by the firewall)"})
		}
	}
	sort.Slice(f, func(i, j int) bool { // warnings first, then by text
		if f[i].Warn != f[j].Warn {
			return f[i].Warn
		}
		return f[i].Text < f[j].Text
	})
	return f
}

// portRows merges the firewall's open ports with the listeners, one row per port, in port order.
func portRows(via map[int]string, ls []Listener) []PortRow {
	rows := map[int]*PortRow{}
	get := func(p int) *PortRow {
		if rows[p] == nil {
			rows[p] = &PortRow{Port: p}
		}
		return rows[p]
	}
	for p, v := range via {
		get(p).Via = v
	}
	for _, l := range ls {
		r := get(l.Port)
		if l.Public() {
			r.Listen = "all addresses"
		} else if r.Listen == "" {
			r.Listen = "loopback only"
		}
		for _, n := range l.Procs {
			if !slices.Contains(r.Procs, n) {
				r.Procs = append(r.Procs, n)
			}
		}
	}
	var out []PortRow
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

var banTimeRe = regexp.MustCompile(`^(\S+)\s+(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) \+ \d+ = (\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)`)

// ParseBanTimes reads `fail2ban-client get <jail> banip --with-time`: "IP<TAB>start + seconds = end", server local time.
func ParseBanTimes(out string) map[string][2]time.Time {
	m := map[string][2]time.Time{}
	for _, ln := range strings.Split(out, "\n") {
		f := banTimeRe.FindStringSubmatch(strings.TrimSpace(ln))
		if f == nil {
			continue
		}
		a, e1 := time.ParseInLocation("2006-01-02 15:04:05", f[2], time.Local)
		b, e2 := time.ParseInLocation("2006-01-02 15:04:05", f[3], time.Local)
		if e1 == nil && e2 == nil {
			m[f[1]] = [2]time.Time{a, b}
		}
	}
	return m
}

// Network24 is the /24 network of a single IPv4 address (not of a CIDR entry).
func Network24(ip string) (netip.Prefix, bool) {
	if strings.Contains(ip, "/") {
		return netip.Prefix{}, false
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(a, 24).Masked(), true
}

// SortBans orders bans by address, so bans from one network sit next to each other.
func SortBans(bans []Ban) {
	base := func(b Ban) netip.Addr {
		a, err := netip.ParseAddr(strings.SplitN(b.IP, "/", 2)[0])
		if err != nil {
			return netip.Addr{}
		}
		return a
	}
	sort.SliceStable(bans, func(i, j int) bool {
		if c := base(bans[i]).Compare(base(bans[j])); c != 0 {
			return c < 0
		}
		return bans[i].IP < bans[j].IP
	})
}

// Group kinds for Groups.
const (
	GroupNone = iota
	GroupStart
	GroupMid
	GroupEnd
)

// Groups marks, for each ban, whether it is part of a run of at least min neighbouring single IPv4 bans in one /24
// (bans must already be sorted): the first, a middle one or the last of the run.
func Groups(bans []Ban, min int) []int {
	kinds := make([]int, len(bans))
	for i := 0; i < len(bans); {
		n, ok := Network24(bans[i].IP)
		j := i + 1
		for ok && j < len(bans) {
			if m, ok2 := Network24(bans[j].IP); !ok2 || m != n {
				break
			}
			j++
		}
		if ok && j-i >= min {
			kinds[i], kinds[j-1] = GroupStart, GroupEnd
			for k := i + 1; k < j-1; k++ {
				kinds[k] = GroupMid
			}
		}
		i = j
	}
	return kinds
}

// readConfig asks fail2ban for a jail's settings. Anything it can't answer is left out (HasCfg stays false if nothing came back).
func (j *Jail) readConfig(run func(name string, args ...string) (string, error), name string) {
	get := func(opt string) string {
		out, err := run("fail2ban-client", "get", name, opt)
		if err != nil {
			return ""
		}
		return out
	}
	bt, ok1 := ParseNum(get("bantime"))
	ft, ok2 := ParseNum(get("findtime"))
	mr, ok3 := ParseNum(get("maxretry"))
	j.BanTime, j.FindTime, j.MaxRetry = bt, ft, mr
	j.HasCfg = ok1 && ok2 && ok3
	j.Paths = ParseList(get("logpath"))
	j.Actions = ParseList(get("actions"))
	j.Ignore = ParseList(get("ignoreip"))
}
