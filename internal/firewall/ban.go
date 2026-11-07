package firewall

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// NotesPath holds the note, date and origin of each tsa ban (firewalld ipsets can't carry comments).
const NotesPath = "/etc/tsa/bans.json"

// Note is what we remember about one banned address or range.
type Note struct {
	Note  string `json:"note,omitempty"`
	Added string `json:"added"`           // YYYY-MM-DD HH:MM (blocks made before 2026-11-06 have the date only)
	From  string `json:"from,omitempty"`  // "logs" or "manual"
	Owner string `json:"owner,omitempty"` // from the lookup, if one ran
}

// SetName is the firewalld ipset that holds the bans of one address family.
func SetName(p netip.Prefix) string {
	if p.Addr().Is6() {
		return "tsa-block6"
	}
	return "tsa-block"
}

// ParseTarget reads an address or CIDR and returns the masked prefix (a bare address becomes /32 or /128).
func ParseTarget(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, errors.New("not an address or CIDR range")
		}
		return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-unmapBits(p)).Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, errors.New("not an address or CIDR range")
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func unmapBits(p netip.Prefix) int { // ::ffff:1.2.3.0/120 is 1.2.3.0/24
	if p.Addr().Is4In6() {
		return 96
	}
	return 0
}

// Refuse says why a ban must not be made at all; me is this session's own address (invalid when unknown).
func Refuse(p netip.Prefix, me netip.Addr) error {
	a := p.Addr()
	switch {
	case !p.IsValid():
		return errors.New("not an address or CIDR range")
	case a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified():
		return errors.New(a.String() + " is a local or private address")
	case a.Is4() && p.Bits() < 8, a.Is6() && p.Bits() < 32:
		return fmt.Errorf("/%d covers far too much to ban", p.Bits())
	case me.IsValid() && p.Contains(me.Unmap()):
		return errors.New("that range contains the address you are logged in from (" + me.String() + ")")
	}
	return nil
}

// Wide reports whether a ban deserves an extra confirmation.
func Wide(p netip.Prefix) bool {
	return p.Addr().Is4() && p.Bits() <= 16 || p.Addr().Is6() && p.Bits() <= 48
}

func sq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// notesWrite is the script fragment that replaces the notes file.
func notesWrite(notes map[string]Note) string {
	b, _ := json.MarshalIndent(notes, "", "  ")
	return "mkdir -p -m 755 /etc/tsa\nprintf %s " + sq(base64.StdEncoding.EncodeToString(b)) + " | base64 -d > " + NotesPath + ".new && mv " + NotesPath + ".new " + NotesPath + "\n"
}

// BanScript adds p to its ipset (creating the ipset and its drop rule the first time) and records the note.
// notes is the complete new notes map.
func BanScript(p netip.Prefix, notes map[string]Note) string {
	set, c := SetName(p), p.String()
	opt := ""
	if p.Addr().Is6() {
		opt = " --option=family=inet6"
	}
	var b strings.Builder
	b.WriteString("set -e\n")
	fmt.Fprintf(&b, `if ! firewall-cmd --permanent --get-ipsets | tr ' ' '\n' | grep -qx %[1]s; then
  firewall-cmd --permanent --new-ipset=%[1]s --type=hash:net%[2]s
  firewall-cmd --permanent --add-rich-rule='rule source ipset="%[1]s" drop'
  echo "Created ipset %[1]s with a drop rule; reloading firewalld once so it exists"
  firewall-cmd --reload
fi
firewall-cmd --permanent --ipset=%[1]s --query-entry=%[3]s >/dev/null || firewall-cmd --permanent --ipset=%[1]s --add-entry=%[3]s
firewall-cmd --ipset=%[1]s --query-entry=%[3]s >/dev/null || firewall-cmd --ipset=%[1]s --add-entry=%[3]s
echo "Blocked %[4]s"
`, set, opt, sq(c), c)
	b.WriteString(notesWrite(notes))
	return b.String()
}

// UnbanScript removes p from its ipset and from the notes. notes is the complete new notes map.
func UnbanScript(p netip.Prefix, notes map[string]Note) string {
	set, c := SetName(p), p.String()
	return fmt.Sprintf("set -e\nfirewall-cmd --permanent --ipset=%[1]s --remove-entry=%[2]s\nfirewall-cmd --ipset=%[1]s --remove-entry=%[2]s || true\necho \"Unblocked %[3]s\"\n", set, sq(c), c) + notesWrite(notes)
}

// ParseNotes reads the notes file; a missing or damaged file is an empty map.
func ParseNotes(s string) map[string]Note {
	m := map[string]Note{}
	_ = json.Unmarshal([]byte(s), &m)
	if m == nil {
		m = map[string]Note{}
	}
	return m
}

// WithNote returns a copy of notes with p added (n.Added defaults to today).
func WithNote(notes map[string]Note, p netip.Prefix, n Note) map[string]Note {
	m := map[string]Note{}
	for k, v := range notes {
		m[k] = v
	}
	if n.Added == "" {
		n.Added = time.Now().Format("2006-01-02 15:04")
	}
	m[p.String()] = n
	return m
}

// Without returns a copy of notes minus p.
func Without(notes map[string]Note, p netip.Prefix) map[string]Note {
	m := map[string]Note{}
	for k, v := range notes {
		if k != p.String() {
			m[k] = v
		}
	}
	return m
}
