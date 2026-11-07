package ui

import (
	"github.com/charmbracelet/bubbles/textinput"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

// allowJob runs the new list through the drop-in script; in demo mode it only swaps the list.
func (a *App) allowJob(title, okMsg string, list []firewall.Allowed) tea.Cmd {
	first := len(a.fw.Allow) == 0
	return a.run(jobSpec{title: title, okMsg: okMsg, target: "fw:allow",
		script: firewall.AllowScript(a.fw.AllowBase, list),
		show:   "write " + firewall.AllowPath + ", fail2ban-client -t, fail2ban-client reload",
		onOK: func() tea.Cmd {
			if first && len(list) > 0 { // the first entry takes the keyboard; later additions leave the selection alone
				a.cfocus, a.allowCur = stopAllow, 0
			}
			if a.opts.Demo {
				a.fw.Allow, a.allowPend = list, nil
				return nil
			}
			return a.loadFirewall()
		}})
}

// openAllow asks for an address or range fail2ban should never ban; the field starts with the address this session uses.
func (a *App) openAllow() tea.Cmd {
	if a.fw == nil {
		return nil
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	me := ""
	if a.me.IsValid() {
		me = a.me.String()
	}
	m := &modal{title: "Never ban an address", buttons: []string{"Allow", "Cancel"}, labels: []string{"Address", "Note"},
		body:   []string{"fail2ban will never ban this address or range.", "It starts as the address you are logged in from."},
		inputs: []textinput.Model{newInput(me, 36, 64), newInput("", 36, 60)}}
	m.focusInput(0)
	m.check = func() string {
		addr, err := firewall.ParseAllowAddr(m.inputs[0].Value())
		if err != nil {
			return err.Error()
		}
		for _, x := range a.fw.Allow {
			if x.Addr == addr {
				return addr + " is already in the list"
			}
		}
		return ""
	}
	m.pick = func(i int) tea.Cmd {
		if i != 0 {
			return nil
		}
		addr, _ := firewall.ParseAllowAddr(m.inputs[0].Value())
		list := firewall.AllowAdd(a.fw.Allow, firewall.Allowed{Addr: addr, Note: strings.TrimSpace(m.inputs[1].Value())})
		a.allowPend = &firewall.Allowed{Addr: addr, Note: strings.TrimSpace(m.inputs[1].Value())}
		return a.allowJob("Never ban "+addr, addr+" is never banned", list)
	}
	a.modal = m
	return nil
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
			return a.allowJob("Remove "+x.Addr, x.Addr+" can be banned again", firewall.AllowRemove(a.fw.Allow, x.Addr))
		}}
	return nil
}
