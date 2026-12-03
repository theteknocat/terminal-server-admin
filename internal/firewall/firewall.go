// Package firewall parses the output of firewall-cmd, fail2ban-client and ss.
package firewall

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Zone is what `firewall-cmd --list-all` reports for the active zone.
type Zone struct {
	Name      string
	Services  []string
	Ports     []string // "2222/tcp"
	RichRules []string
}

func ParseListAll(out string) Zone {
	var z Zone
	rich := false
	for _, ln := range strings.Split(out, "\n") {
		t := strings.TrimSpace(ln)
		if rich && (strings.HasPrefix(ln, "\t") || strings.HasPrefix(ln, "    ")) && t != "" { // rule lines are indented deeper than keys (tab or 4 spaces; format not seen live yet, no rules exist)
			z.RichRules = append(z.RichRules, t)
			continue
		}
		rich = false
		k, v, ok := strings.Cut(t, ":")
		switch {
		case !ok && strings.HasSuffix(t, "(active)"):
			z.Name = strings.TrimSpace(strings.TrimSuffix(t, "(active)"))
		case !ok && t != "" && z.Name == "" && !strings.HasPrefix(ln, " "):
			z.Name = t
		case k == "services":
			z.Services = strings.Fields(v)
		case k == "ports":
			z.Ports = strings.Fields(v)
		case k == "rich rules":
			rich = true
		}
	}
	return z
}

// Jail is one fail2ban jail.
type Jail struct {
	Name                   string
	CurFailed, TotalFailed int
	CurBanned, TotalBanned int
	Banned                 []string

	// settings as fail2ban reports them (`get <jail> ...`); HasCfg is false when they could not be read
	HasCfg                      bool
	BanTime, FindTime, MaxRetry int // seconds, seconds, failures; BanTime -1 = permanent
	Paths, Actions, Ignore      []string
}

// ParseJailList reads `fail2ban-client status`.
func ParseJailList(out string) []string {
	for _, ln := range strings.Split(out, "\n") {
		if _, v, ok := strings.Cut(ln, "Jail list:"); ok {
			var names []string
			for _, n := range strings.Split(v, ",") {
				if n = strings.TrimSpace(n); n != "" {
					names = append(names, n)
				}
			}
			return names
		}
	}
	return nil
}

// ParseJail reads `fail2ban-client status <jail>`.
func ParseJail(out string) Jail {
	var j Jail
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimLeft(ln, "|` -")
		k, v, ok := strings.Cut(ln, ":")
		v = strings.TrimSpace(v)
		n, _ := strconv.Atoi(v)
		switch {
		case !ok:
		case strings.HasPrefix(k, "Status for the jail"):
			j.Name = v
		case k == "Currently failed":
			j.CurFailed = n
		case k == "Total failed":
			j.TotalFailed = n
		case k == "Currently banned":
			j.CurBanned = n
		case k == "Total banned":
			j.TotalBanned = n
		case k == "Banned IP list":
			j.Banned = strings.Fields(v)
		}
	}
	return j
}

// Listener is a TCP socket in LISTEN state.
type Listener struct {
	Addr  string // as printed: 0.0.0.0, 127.0.0.1, [::1], [::]
	Port  int
	Procs []string // owning process names; only with `ss -tlnp` run as root
}

// Public reports whether the socket accepts connections from other hosts.
func (l Listener) Public() bool {
	return l.Addr != "127.0.0.1" && l.Addr != "[::1]" && !strings.HasPrefix(l.Addr, "127.")
}

var procRe = regexp.MustCompile(`\("([^"]+)",pid=`)

// ParseSS reads `ss -tln` or `ss -tlnp`.
func ParseSS(out string) []Listener {
	var ls []Listener
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) < 5 || f[0] != "LISTEN" {
			continue
		}
		i := strings.LastIndex(f[3], ":")
		p, err := strconv.Atoi(f[3][i+1:])
		if i < 0 || err != nil {
			continue
		}
		l := Listener{Addr: f[3][:i], Port: p}
		if len(f) > 5 {
			for _, m := range procRe.FindAllStringSubmatch(f[5], -1) {
				if !slices.Contains(l.Procs, m[1]) {
					l.Procs = append(l.Procs, m[1])
				}
			}
		}
		ls = append(ls, l)
	}
	return ls
}

// ParseNum reads the single number `fail2ban-client get <jail> bantime|findtime|maxretry` prints.
func ParseNum(out string) (int, bool) {
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(f[0])
	return n, err == nil
}

// ParseList reads a list answer (`get <jail> logpath|actions|ignoreip`): tree drawing characters and "...:" header lines are dropped.
func ParseList(out string) []string {
	var r []string
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ln), "|`- "))
		if ln == "" || strings.HasSuffix(ln, ":") || strings.HasPrefix(ln, "No ") {
			continue
		}
		r = append(r, strings.Fields(strings.ReplaceAll(ln, ",", " "))...)
	}
	return r
}

// IniValue returns the first "key = value" in text (comments and section names skipped), with any continuation lines
// (indented further than the key's line) joined on with spaces; "" if absent.
func IniValue(text, key string) string {
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }
	var val []string
	at := -1 // the key line's indent, once found
	for _, raw := range strings.Split(text, "\n") {
		ln := strings.TrimSpace(raw)
		skip := ln == "" || strings.HasPrefix(ln, "#") || strings.HasPrefix(ln, ";")
		switch {
		case at < 0:
			if k, v, ok := strings.Cut(ln, "="); ok && !skip && strings.TrimSpace(k) == key {
				at, val = indent(raw), strings.Fields(v)
			}
		case skip: // blank and comment lines don't end a value
		case indent(raw) > at:
			val = append(val, strings.Fields(ln)...)
		default:
			return strings.Join(val, " ")
		}
	}
	return strings.Join(val, " ")
}
