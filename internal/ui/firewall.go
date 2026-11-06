package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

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

func (a *App) fwLines(w, h int) []string {
	if a.fw == nil {
		s := firewall.Snapshot{Err: "no data source"}
		if a.src.Firewall != nil {
			s = a.src.Firewall()
		}
		a.fw = &s
	}
	s := a.fw
	head := func(t string) string { return "  " + fg(cAccent).Bold(true).Render(t) }
	l := []string{""}
	if s.Err != "" {
		l = append(l, "  "+fg(cRed).Render("firewalld not readable: "+s.Err))
		return a.fwScrolled(l, h)
	}
	l = append(l, head("firewalld")+fg(cMute).Render("   zone "+s.Zone.Name))
	l = append(l, "", "    "+fg(cFaint).Render(pad("PORT", 7)+pad("FIREWALL", 12)+pad("LISTENING", 16)+"USED BY"))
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
		l = append(l, "    "+fg(cText).Render(pad(fmt.Sprint(r.Port), 7))+fg(fwc).Render(pad(via, 12))+fg(lc).Render(pad(listen, 16))+fg(cMute).Render(used))
	}
	if len(s.Zone.RichRules) > 0 {
		l = append(l, "    "+fg(cFaint).Render(pad("rich rules", 14))+fg(cText).Render(fmt.Sprint(len(s.Zone.RichRules))))
	}
	l = append(l, "", head("Open vs listening"))
	if len(s.Findings) == 0 {
		l = append(l, "    "+fg(cGreen).Render("every open tcp port has a public listener, and no public listener is unopened"))
	}
	for _, f := range s.Findings {
		mark, c := "•", cMute
		if f.Warn {
			mark, c = "▲", cAmber
		}
		l = append(l, "    "+fg(c).Render(mark+" "+f.Text))
	}
	l = append(l, "", head("fail2ban"))
	if s.JailErr != "" {
		l = append(l, "    "+fg(cRed).Render("not readable: "+s.JailErr))
	}
	for _, j := range s.Jails {
		l = append(l, "    "+fg(cText).Render(pad(j.Name, 14))+fg(cMute).Render(fmt.Sprintf("banned %d now / %d total   failed %d now / %d total", j.CurBanned, j.TotalBanned, j.CurFailed, j.TotalFailed)))
	}
	l = append(l, "", head(fmt.Sprintf("Bans (%d)", len(s.Bans))))
	if len(s.Bans) == 0 {
		l = append(l, "    "+fg(cMute).Render("none"))
	}
	for _, b := range s.Bans {
		src := "manual rule"
		if b.Jail != "" {
			src = "fail2ban " + b.Jail
		}
		l = append(l, "    "+fg(cText).Render(pad(b.IP, 40))+fg(cMute).Render(src))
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
	switch k {
	case "up", "k":
		a.fwScroll = max(0, a.fwScroll-1)
	case "down", "j":
		a.fwScroll++
	case "pgup", "alt+up":
		a.fwScroll = max(0, a.fwScroll-10)
	case "pgdown", "alt+down":
		a.fwScroll += 10
	case "home", "g", "alt+left":
		a.fwScroll = 0
	case "end", "G", "alt+right":
		a.fwScroll = 100000
	case "r":
		a.fw = nil
	}
	return nil
}
