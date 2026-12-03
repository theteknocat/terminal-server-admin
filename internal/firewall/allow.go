package firewall

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"tsa/internal/shq"
)

// AllowPath is the fail2ban drop-in tsa owns: one `ignoreip` line plus a comment per address with its date and note.
const AllowPath = "/etc/fail2ban/jail.d/99-tsa-allow.local"

// Allowed is an address or range fail2ban never bans.
// Mine marks an entry as one of the admin's own addresses (it is written as a fourth field and is not editable).
type Allowed struct {
	Addr, Added, Note string
	Mine              bool
}

// BaseIgnore is what jail.local already exempts (loopback by default). The drop-in replaces that value, so it repeats it.
func BaseIgnore(jailLocal string) []string {
	if f := strings.Fields(IniValue(jailLocal, "ignoreip")); len(f) > 0 {
		return f
	}
	return []string{"127.0.0.1/8", "::1"}
}

// ParseAllow reads the entries from the drop-in's "# tsa: addr | added | note [| mine]" lines.
func ParseAllow(s string) []Allowed {
	var l []Allowed
	for _, ln := range strings.Split(s, "\n") {
		if rest, ok := strings.CutPrefix(ln, "# tsa: "); ok {
			p := strings.SplitN(rest, " | ", 4)
			a := Allowed{Addr: strings.TrimSpace(p[0])}
			if len(p) > 1 {
				a.Added = strings.TrimSpace(p[1])
			}
			if len(p) > 2 {
				a.Note = strings.TrimSpace(p[2])
			}
			a.Mine = len(p) > 3 && strings.TrimSpace(p[3]) == "mine"
			if a.Addr != "" {
				l = append(l, a)
			}
		}
	}
	return l
}

// ParseAllowAddr checks an address or range typed for the list and returns it in canonical form.
func ParseAllowAddr(s string) (string, error) {
	p, err := ParseTarget(s)
	if err != nil {
		return "", err
	}
	if p.Addr().Is4() && p.Bits() < 8 || p.Addr().Is6() && p.Bits() < 32 {
		return "", errors.New("that range is far too wide to exempt")
	}
	if p.IsSingleIP() {
		return p.Addr().String(), nil
	}
	return p.String(), nil
}

// AllowFile is the drop-in's text.
func AllowFile(base []string, list []Allowed) string {
	ips := append([]string{}, base...)
	var b strings.Builder
	for _, a := range list {
		ips = append(ips, a.Addr)
		note := strings.NewReplacer("\n", " ", "|", "/").Replace(a.Note)
		mine := ""
		if a.Mine {
			mine = " | mine"
		}
		b.WriteString("# tsa: " + a.Addr + " | " + a.Added + " | " + note + mine + "\n")
	}
	return "# Managed by tsa (Firewall screen): addresses fail2ban never bans.\n[DEFAULT]\nignoreip = " + strings.Join(ips, " ") + "\n" + b.String()
}

// AllowAdd returns list plus a (Added defaults to now); an address already present is replaced.
func AllowAdd(list []Allowed, a Allowed) []Allowed {
	if a.Added == "" {
		a.Added = time.Now().Format("2006-01-02 15:04")
	}
	out := AllowRemove(list, a.Addr)
	return append(out, a)
}

// AllowRemove returns list without addr.
func AllowRemove(list []Allowed, addr string) []Allowed {
	var out []Allowed
	for _, x := range list {
		if x.Addr != addr {
			out = append(out, x)
		}
	}
	return out
}

// AllowScript replaces the drop-in (or removes it when list is empty), has fail2ban test the configuration, puts the old
// file back if the test fails, and only then reloads (never restarts) fail2ban.
func AllowScript(base []string, list []Allowed) string {
	write := "rm -f \"$f\"\n"
	if len(list) > 0 {
		write = "printf %s " + shq.Quote(base64.StdEncoding.EncodeToString([]byte(AllowFile(base, list)))) + " | base64 -d > \"$f.new\"\nmv \"$f.new\" \"$f\"\n"
	}
	return `set -e
f=` + AllowPath + `
bak=$(mktemp)
had=0
if [ -f "$f" ]; then cp -p "$f" "$bak"; had=1; fi
` + write + `if ! fail2ban-client -t; then
  echo "fail2ban rejected the configuration; putting the old file back"
  if [ "$had" = 1 ]; then cp -p "$bak" "$f"; else rm -f "$f"; fi
  rm -f "$bak"
  exit 1
fi
rm -f "$bak"
fail2ban-client reload
echo "fail2ban reloaded"
`
}
