package firewall

import "strings"

// MatchBan reports whether a ban answers a search. An address or range finds every ban that contains it or lies inside it
// (so a single address finds the range that blocks it); anything else is matched as text against the address, jail, note
// and owner, ignoring case.
func MatchBan(b Ban, q string) bool {
	q = strings.TrimSpace(q)
	if q == "" {
		return true
	}
	if p, err := ParseTarget(q); err == nil {
		if bp, err := ParseTarget(b.IP); err == nil && (inside(bp, p) || inside(p, bp)) {
			return true
		}
	}
	q = strings.ToLower(q)
	for _, f := range []string{b.IP, b.Jail, b.Rule, b.Note.Note, b.Note.Owner, b.Note.From} {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}
