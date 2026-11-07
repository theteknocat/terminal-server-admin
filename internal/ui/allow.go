package ui

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

// ckResult is the live verdict on what a dialog's address field holds: lines to show under the field, whether they are a
// problem (bad), and whether the action may be taken yet (ready). Until the firewall data has loaded and the field holds
// a complete address, nothing is ready.
type ckResult struct {
	lines []string
	bad   bool
	ready bool
}

// fwCorner is the little indicator in a dialog's corner: a spinner while the firewall data loads, "!" when it can't be read.
func (a *App) fwCorner() string {
	switch {
	case a.fw == nil:
		return fg(cAccent).Render(a.spinner())
	case a.fw.Err != "":
		return fg(cRed).Bold(true).Render("!")
	}
	return ""
}

func (a *App) fwUnreadable() *ckResult {
	if a.fw != nil && a.fw.Err != "" {
		return &ckResult{lines: []string{"Firewall state can't be read: " + a.fw.Err}, bad: true}
	}
	return nil
}

// allowCheck judges an address typed for the Allow list.
func (a *App) allowCheck(text string) (ckResult, string, firewall.Overlap) {
	if a.fw == nil {
		return ckResult{}, "", firewall.Overlap{}
	}
	if r := a.fwUnreadable(); r != nil {
		return *r, "", firewall.Overlap{}
	}
	text = strings.TrimSpace(text)
	if _, err := firewall.ParseTarget(text); err != nil { // still being typed
		return ckResult{}, "", firewall.Overlap{}
	}
	addr, err := firewall.ParseAllowAddr(text)
	if err != nil {
		return ckResult{lines: []string{err.Error()}, bad: true}, "", firewall.Overlap{}
	}
	for _, x := range a.fw.Allow {
		if x.Addr == addr {
			return ckResult{lines: []string{addr + " is already in the list"}, bad: true}, addr, firewall.Overlap{}
		}
	}
	p, _ := firewall.ParseTarget(addr)
	ov := firewall.AllowOverlap(p, a.fw)
	if ov.Blocker != "" {
		return ckResult{lines: []string{ov.Blocker}, bad: true}, addr, ov
	}
	var l []string
	for _, b := range ov.Lift {
		l = append(l, "Also lifts the ban on "+b.IP)
	}
	return ckResult{lines: l, ready: true}, addr, ov
}

// blockCheck judges an address or range typed for the Block dialog.
func (a *App) blockCheck(text string) (ckResult, netip.Prefix, firewall.Overlap) {
	if a.fw == nil {
		return ckResult{}, netip.Prefix{}, firewall.Overlap{}
	}
	if r := a.fwUnreadable(); r != nil {
		return *r, netip.Prefix{}, firewall.Overlap{}
	}
	p, err := firewall.ParseTarget(text)
	if err != nil {
		return ckResult{}, netip.Prefix{}, firewall.Overlap{}
	}
	ov := firewall.BlockOverlap(p, a.fw)
	if ov.Blocker != "" {
		return ckResult{lines: []string{ov.Blocker}, bad: true}, p, ov
	}
	var l []string
	for _, x := range ov.Drop {
		l = append(l, "Also removes "+x.Addr+" from the Allow list")
	}
	return ckResult{lines: l, ready: true}, p, ov
}

// removeAllowed is the list without the dropped entries.
func removeAllowed(list, drop []firewall.Allowed) []firewall.Allowed {
	for _, d := range drop {
		list = firewall.AllowRemove(list, d.Addr)
	}
	return list
}

// liftScript lifts bans (fail2ban unbanip, or a tsa block with its note) and returns the notes left afterwards.
func liftScript(bans []firewall.Ban, notes map[string]firewall.Note) string {
	var b strings.Builder
	for _, x := range bans {
		switch {
		case x.Jail != "":
			fmt.Fprintf(&b, "fail2ban-client set %s unbanip %s\n", x.Jail, x.IP)
		case x.Rule == "tsa":
			notes = firewall.Without(notes, x.Prefix)
			b.WriteString(firewall.UnbanScript(x.Prefix, notes))
		}
	}
	return b.String()
}

// allowJob saves the new Allow list; lift are bans that go with it (after the list is written, so a failed write changes nothing).
func (a *App) allowJob(title, okMsg string, list []firewall.Allowed, lift []firewall.Ban) tea.Cmd {
	first := len(a.fw.Allow) == 0
	return a.run(jobSpec{title: title, okMsg: okMsg, target: "fw:allow",
		script: firewall.AllowScript(a.fw.AllowBase, list) + liftScript(lift, a.fw.Notes),
		show:   "write " + firewall.AllowPath + ", fail2ban-client -t, fail2ban-client reload" + map[bool]string{true: ", lift " + fmt.Sprint(len(lift)) + " ban(s)"}[len(lift) > 0],
		onOK: func() tea.Cmd {
			if first && len(list) > 0 { // the first entry takes the keyboard; later additions leave the selection alone
				a.cfocus, a.allowCur = stopAllow, 0
			}
			if a.opts.Demo {
				a.fw.Allow, a.allowPend, a.allowDel = list, nil, ""
				var keep []firewall.Ban
				for _, b := range a.fw.Bans {
					lifted := false
					for _, l := range lift {
						lifted = lifted || (l.IP == b.IP && l.Jail == b.Jail)
					}
					if !lifted {
						keep = append(keep, b)
					}
				}
				a.fw.Bans = keep
				return nil
			}
			return a.loadFirewall()
		}})
}

// openAllow asks for an address or range fail2ban should never ban; the field starts with the address this session uses.
// The firewall data is needed to check it against the bans, so it is loaded now if it hasn't been.
func (a *App) openAllow() tea.Cmd {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	me := ""
	if a.me.IsValid() {
		me = a.me.String()
	}
	m := &modal{title: "Add to allow list", buttons: []string{"Allow", "Cancel"}, labels: []string{"Address", "Note"},
		body:   []string{"fail2ban will never ban this address or range.", "It starts as the address you are logged in from."},
		inputs: []textinput.Model{newInput(me, 36, 64), newInput("", 36, 60)}}
	m.focusInput(0)
	m.corner = a.fwCorner
	m.live = func() ckResult { r, _, _ := a.allowCheck(m.inputs[0].Value()); return r }
	m.pick = func(i int) tea.Cmd {
		if i != 0 {
			return nil
		}
		_, addr, ov := a.allowCheck(m.inputs[0].Value())
		list := firewall.AllowAdd(a.fw.Allow, firewall.Allowed{Addr: addr, Note: strings.TrimSpace(m.inputs[1].Value())})
		a.allowPend = &firewall.Allowed{Addr: addr, Note: strings.TrimSpace(m.inputs[1].Value())}
		return a.allowJob("Allow "+addr, addr+" added to the allow list", list, ov.Lift)
	}
	a.modal = m
	return a.loadFirewallIfMissing()
}

// askAllowRemove confirms taking the selected address off the list.
func (a *App) askAllowRemove() tea.Cmd {
	if a.fw == nil || len(a.fw.Allow) == 0 {
		return nil
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	x := a.fw.Allow[min(a.allowCur, len(a.fw.Allow)-1)]
	a.modal = &modal{title: "Remove " + x.Addr + "?", buttons: []string{"Remove", "Cancel"}, sel: 1,
		body: []string{x.Addr, "fail2ban will be able to ban it again."},
		pick: func(i int) tea.Cmd {
			if i != 0 {
				return nil
			}
			a.allowDel = x.Addr
			return a.allowJob("Remove "+x.Addr, x.Addr+" can be banned again", firewall.AllowRemove(a.fw.Allow, x.Addr), nil)
		}}
	return nil
}
