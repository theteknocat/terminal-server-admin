package firewall

import (
	"fmt"
	"net/netip"
)

// Overlap is how a new entry relates to the opposing list. Blocker is set when it cannot be added at all; otherwise
// Lift (bans) or Drop (allowed entries) are the exact or narrower entries that go in the same step.
type Overlap struct {
	Blocker string
	Lift    []Ban     // adding to the Allow list: these bans are lifted
	Drop    []Allowed // adding a block: these allowed entries are removed
	Replace []Ban     // adding a block: the fail2ban bans inside it, lifted because the permanent block replaces them
}

// inside reports whether q lies within p (equal counts).
func inside(q, p netip.Prefix) bool { return p.Contains(q.Addr()) && q.Bits() >= p.Bits() }

// AllowOverlap checks an address or range about to be allowed against the bans. A wider ban (or any hand-made rule, which
// tsa can't remove) that touches it is a blocker: allowing the address would not stop the firewall dropping it.
func AllowOverlap(p netip.Prefix, s *Snapshot) Overlap {
	var o Overlap
	for _, b := range s.Bans {
		bp, err := ParseTarget(b.IP)
		if err != nil {
			continue
		}
		removable := b.Jail != "" || b.Rule == "tsa"
		switch {
		case !removable && (inside(bp, p) || inside(p, bp)):
			o.Blocker = fmt.Sprintf("%s is a hand-made firewall rule that covers this; remove it first", b.IP)
		case inside(bp, p):
			o.Lift = append(o.Lift, b)
		case inside(p, bp):
			o.Blocker = fmt.Sprintf("Inside %s, which is blocked, so it would stay blocked", b.IP)
		}
		if o.Blocker != "" {
			return Overlap{Blocker: o.Blocker}
		}
	}
	return o
}

// BlockOverlap checks an address or range about to be blocked against the Allow list (and what jail.local exempts).
func BlockOverlap(p netip.Prefix, s *Snapshot) Overlap {
	for _, t := range s.AllowBase {
		if bp, err := ParseTarget(t); err == nil && (inside(bp, p) || inside(p, bp)) {
			return Overlap{Blocker: fmt.Sprintf("Overlaps %s, which jail.local already exempts from bans", t)}
		}
	}
	var o Overlap
	for _, x := range s.Allow {
		xp, err := ParseTarget(x.Addr)
		if err != nil {
			continue
		}
		switch {
		case inside(xp, p):
			o.Drop = append(o.Drop, x)
		case inside(p, xp):
			return Overlap{Blocker: fmt.Sprintf("Inside %s, which is on the Allow list; remove or narrow that first", x.Addr)}
		}
	}
	for _, b := range s.Bans {
		if bp, err := ParseTarget(b.IP); err == nil && b.Jail != "" && inside(bp, p) {
			o.Replace = append(o.Replace, b)
		}
	}
	return o
}
