package ui

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

// realLookup asks the registries; fixture mode (--root) has no network.
func realLookup(root string) func(netip.Addr) firewall.Info {
	if root != "" {
		return func(netip.Addr) firewall.Info { return firewall.Info{Err: "no lookups in fixture mode"} }
	}
	return func(ip netip.Addr) firewall.Info { return firewall.Lookup(context.Background(), ip) }
}

func readText(p string) (string, error) { b, err := os.ReadFile(p); return string(b), err }

// realFirewall runs the commands directly (the app is root). In fixture mode (--root) the outputs are read from
// <root>/firewall/*.txt instead.
func realFirewall(root string) func() firewall.Snapshot {
	run := func(name string, args ...string) (string, error) {
		b, err := exec.Command(name, args...).CombinedOutput()
		return string(b), err
	}
	read := func(p string) (string, error) { return readText(filepath.Join(root, p)) }
	if root != "" {
		canned := map[string]string{"firewall-cmd --list-all": "fw-list-all", "ss -tlnp": "ss-tln", "fail2ban-client status": "f2b-status", "fail2ban-client status sshd": "f2b-sshd"}
		run = func(name string, args ...string) (string, error) {
			return readText(filepath.Join(root, "firewall", canned[name+" "+strings.Join(args, " ")]+".txt"))
		}
	}
	return func() firewall.Snapshot { return firewall.Gather(run, read) }
}

type fwMsg struct{ s firewall.Snapshot }

// loadFirewall reads the state off the UI thread; the screen shows a spinner until fwMsg arrives.
func (a *App) loadFirewall() tea.Cmd {
	if a.fwLoading || a.src.Firewall == nil {
		return nil
	}
	a.fwLoading = true
	f := a.src.Firewall
	return func() tea.Msg { return fwMsg{f()} }
}

// ensureFirewall starts the first load when the Firewall section comes on screen, and again after a change dropped the data.
func (a *App) ensureFirewall() tea.Cmd {
	if a.section == secFirewall && a.fw == nil {
		return a.loadFirewall()
	}
	return nil
}

func (a *App) fwLines(w, h int) []string {
	if a.fw == nil {
		return []string{"", "  " + fg(cAccent).Render(a.spinner()) + " " + fg(cMute).Render("Reading firewall state…")}
	}
	s := a.fw
	if s.Err != "" {
		return a.fwScrolled(layoutCards(w, []card{{"firewalld", true, func(int) []string {
			return []string{fg(cRed).Render("not readable: " + s.Err)}
		}}}), h)
	}
	a.fwCur = min(a.fwCur, max(0, len(s.Bans)-1))
	cs := []card{
		{"Ports · zone " + s.Zone.Name, false, func(in int) []string {
			l := []string{fg(cFaint).Render(pad("PORT", 7) + pad("FIREWALL", 11) + pad("LISTENING", 15) + "USED BY")}
			for _, r := range s.Ports {
				fwc, via := cText, r.Via
				if via == "" {
					fwc, via = cMute, "not open"
				}
				lc, listen := cText, r.Listen
				switch {
				case listen == "":
					lc, listen = cMute, "nothing"
					if r.Via != "" {
						lc = cAmber
					}
				case listen == "loopback only":
					lc = cMute
				}
				used := strings.Join(r.Procs, ", ")
				if used == "" {
					used = "–"
				}
				l = append(l, fg(cText).Render(pad(fmt.Sprint(r.Port), 7))+fg(fwc).Render(pad(via, 11))+fg(lc).Render(pad(listen, 15))+fg(cMute).Render(trunc(used, max(4, in-33))))
			}
			if n := len(s.Zone.RichRules); n > 0 {
				l = append(l, fg(cFaint).Render(fmt.Sprintf("%d hand-made rich rule(s)", n)))
			}
			return l
		}},
		{"Open vs listening", false, func(in int) []string {
			if len(s.Findings) == 0 {
				return []string{fg(cGreen).Render("every open tcp port has a public listener, and no public listener is unopened")}
			}
			var l []string
			for _, f := range s.Findings {
				mark, c := "•", cMute
				if f.Warn {
					mark, c = "▲", cAmber
				}
				for i, p := range wrap(f.Text, in-2) {
					lead := "  "
					if i == 0 {
						lead = mark + " "
					}
					l = append(l, fg(c).Render(lead+p))
				}
			}
			return l
		}},
		{"fail2ban", true, func(in int) []string {
			var l []string
			if s.JailErr != "" {
				l = append(l, fg(cRed).Render("not readable: "+s.JailErr))
			}
			for _, j := range s.Jails {
				l = append(l, fg(cText).Render(pad(j.Name, 14))+fg(cMute).Render(fmt.Sprintf("banned %d now / %d total   failed %d now / %d total", j.CurBanned, j.TotalBanned, j.CurFailed, j.TotalFailed)))
			}
			return l
		}},
		{fmt.Sprintf("Bans (%d)", len(s.Bans)), true, func(in int) []string {
			if len(s.Bans) == 0 {
				return []string{fg(cMute).Render("none   (b blocks an address or range)")}
			}
			var l []string
			for i, b := range s.Bans {
				src := "manual rule"
				switch {
				case b.Jail != "":
					src = "fail2ban " + b.Jail
				case b.Rule == "tsa":
					src = "blocked"
					if b.Note.From != "" {
						src += " (" + b.Note.From + ")"
					}
				}
				extra := strings.TrimSpace(b.Note.Added + "  " + b.Note.Note)
				if b.Note.Owner != "" {
					extra += "  · " + b.Note.Owner
				}
				txt := fg(cText).Render(pad(b.IP, 24)) + fg(cMute).Render(pad(src, 20)+extra)
				if i == a.fwCur && a.focus == focusContent {
					l = append(l, tag(i)+onBg(fg(cAccent).Render("▌ ")+txt, in, cSelBg))
				} else {
					l = append(l, tag(i)+"  "+txt)
				}
			}
			return l
		}},
	}
	l := layoutCards(w, cs)
	if a.fwFollow { // keep the selected ban on screen
		a.fwFollow = false
		for i, ln := range l {
			if strings.HasPrefix(ln, tag(a.fwCur)) {
				if i < a.fwScroll {
					a.fwScroll = i
				} else if i >= a.fwScroll+h {
					a.fwScroll = i - h + 1
				}
			}
		}
	}
	return a.fwScrolled(l, h)
}

func (a *App) fwScrolled(l []string, h int) []string {
	if over := len(l) - h; over > 0 {
		a.fwScroll = min(a.fwScroll, over)
		return l[a.fwScroll : a.fwScroll+h]
	}
	a.fwScroll = 0
	return l
}

func (a *App) fwKey(k string) tea.Cmd {
	n := 0
	if a.fw != nil {
		n = len(a.fw.Bans)
	}
	switch k {
	case "up", "k":
		if n > 0 {
			a.fwCur, a.fwFollow = max(0, a.fwCur-1), true
		} else {
			a.fwScroll = max(0, a.fwScroll-1)
		}
	case "down", "j":
		if n > 0 {
			a.fwCur, a.fwFollow = min(n-1, a.fwCur+1), true
		} else {
			a.fwScroll++
		}
	case "pgup", "alt+up":
		a.fwScroll = max(0, a.fwScroll-10)
	case "pgdown", "alt+down":
		a.fwScroll += 10
	case "home", "g", "alt+left":
		a.fwScroll, a.fwCur = 0, 0
	case "end", "G", "alt+right":
		a.fwScroll, a.fwCur = 100000, max(0, n-1)
	case "r":
		return a.loadFirewall() // the old data stays on screen until the new arrives
	case "b":
		return a.openBan("", "", "manual")
	case "u":
		return a.askUnban()
	}
	return nil
}

// askUnban confirms and removes the selected ban: a fail2ban ban or one of our own blocks.
func (a *App) askUnban() tea.Cmd {
	if a.fw == nil || len(a.fw.Bans) == 0 {
		return nil
	}
	b := a.fw.Bans[min(a.fwCur, len(a.fw.Bans)-1)]
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	var spec jobSpec
	switch {
	case b.Jail != "":
		spec = jobSpec{script: "set -e\nfail2ban-client set " + b.Jail + " unbanip " + b.IP + "\n", show: "fail2ban-client set " + b.Jail + " unbanip " + b.IP}
	case b.Rule == "tsa":
		spec = jobSpec{script: firewall.UnbanScript(b.Prefix, firewall.Without(a.fw.Notes, b.Prefix)), show: "firewall-cmd --permanent --ipset=" + firewall.SetName(b.Prefix) + " --remove-entry=" + b.Prefix.String() + " (+ runtime)"}
	default:
		a.note("A hand-made rich rule: remove it with firewall-cmd --permanent --remove-rich-rule, then --reload")
		return nil
	}
	spec.title, spec.okMsg, spec.target = "Unblock "+b.IP, "Unblocked "+b.IP, "fw:"+b.IP // a job needs a target for its onOK to run
	spec.onOK = func() tea.Cmd {
		if a.opts.Demo && a.fw != nil {
			var keep []firewall.Ban
			for _, o := range a.fw.Bans {
				if o.IP != b.IP || o.Jail != b.Jail {
					keep = append(keep, o)
				}
			}
			a.fw.Bans = keep
			return nil
		}
		return a.loadFirewall()
	}
	a.modal = &modal{title: "Unblock " + b.IP + "?", buttons: []string{"Unblock", "Cancel"}, body: []string{b.IP + " (" + map[bool]string{true: "fail2ban " + b.Jail, false: "blocked by tsa"}[b.Jail != ""] + ")", "will be able to reach the server again."},
		pick: func(i int) tea.Cmd {
			if i == 0 {
				return a.run(spec)
			}
			return nil
		}}
	return nil
}
