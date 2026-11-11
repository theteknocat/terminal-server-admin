package ui

import (
	"context"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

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
func execRun(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).CombinedOutput()
	return string(b), err
}

// realHistory reads fail2ban's database through python3; fixture mode has none.
func realHistory(root string) func(string) []firewall.Record {
	if root != "" {
		return func(string) []firewall.Record { return nil }
	}
	return func(ip string) []firewall.Record { return firewall.History(execRun, ip) }
}

func realFirewall(root string) func() firewall.Snapshot {
	run := execRun
	read := func(p string) (string, error) { return readText(filepath.Join(root, p)) }
	if root != "" {
		canned := map[string]string{"firewall-cmd --list-all": "fw-list-all", "ss -tlnp": "ss-tln", "fail2ban-client status": "f2b-status", "fail2ban-client status sshd": "f2b-sshd"}
		run = func(name string, args ...string) (string, error) {
			return readText(filepath.Join(root, "firewall", canned[name+" "+strings.Join(args, " ")]+".txt"))
		}
	}
	return func() firewall.Snapshot { return firewall.Gather(run, read) }
}

type fwMsg struct {
	s     firewall.Snapshot
	quiet bool // an automatic refresh: a failed read keeps what is on screen
}

// fwEvery is how old the firewall data may get while it is being looked at (the Firewall screen or a dialog that checks against it).
const fwEvery = 30 * time.Second

// fwStale is true when the data is on screen (or being checked against) and older than fwEvery.
func (a *App) fwStale() bool {
	watching := a.section == secFirewall || a.bd != nil || (a.modal != nil && a.modal.live != nil)
	return watching && !a.opts.Demo && a.fw != nil && !a.fwLoading && !a.busy() && !a.fwAt.IsZero() && time.Since(a.fwAt) >= fwEvery
}

// loadFirewallQuiet refreshes in the background; the screen keeps the old data, with no spinner.
func (a *App) loadFirewallQuiet() tea.Cmd {
	if a.fwLoading || a.src.Firewall == nil {
		return nil
	}
	a.fwLoading = true
	f := a.src.Firewall
	return func() tea.Msg { return fwMsg{f(), true} }
}

// loadFirewallIfMissing loads the data for a dialog that opens before the Firewall screen ever did.
func (a *App) loadFirewallIfMissing() tea.Cmd {
	if a.fw == nil {
		return a.loadFirewall()
	}
	return nil
}

// fwStore takes in new data. The selected ban and allowed address stay selected by identity, since the lists can change under the cursor.
func (a *App) fwStore(m fwMsg) {
	a.fwLoading, a.fwAt = false, time.Now()
	if m.quiet && m.s.Err != "" && a.fw != nil && a.fw.Err == "" {
		return
	}
	old, oldVis := a.fw, a.visBans()
	a.fw, a.allowPend, a.allowDel, a.banDel = &m.s, nil, "", ""
	if old != nil && a.fwCur < len(oldVis) {
		sel := oldVis[a.fwCur]
		for i, b := range a.visBans() {
			if b.IP == sel.IP && b.Jail == sel.Jail {
				a.fwCur = i
			}
		}
	}
	if old != nil && a.allowCur < len(old.Allow) {
		for i, x := range m.s.Allow {
			if x.Addr == old.Allow[a.allowCur].Addr {
				a.allowCur = i
			}
		}
	}
	a.fwCur = min(a.fwCur, max(0, len(a.visBans())-1))
}

// loadFirewall reads the state off the UI thread; the screen shows a spinner until fwMsg arrives.
func (a *App) loadFirewall() tea.Cmd {
	if a.fwLoading || a.src.Firewall == nil {
		return nil
	}
	a.fwLoading = true
	f := a.src.Firewall
	return func() tea.Msg { return fwMsg{s: f()} }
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
		return a.fwScrolled(a.layoutBoxes(w, []card{{"firewalld", true, func(int) []string {
			return []string{fg(cRed).Render("not readable: " + s.Err)}
		}}}), h)
	}
	vis := a.visBans()
	a.fwCur = min(a.fwCur, max(0, len(vis)-1))
	a.allowCur = min(a.allowCur, max(0, len(s.Allow)-1))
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
			if len(s.Jails) == 0 {
				return l
			}
			nw := jailNameW(s.Jails)
			l = append(l, fg(cFaint).Render(pad("JAIL", nw)+pad("BANNED now / total", 22)+pad("FAILED now / total", 22)+"BAN RULE"))
			for _, j := range s.Jails {
				rule := "–"
				if j.HasCfg {
					rule = fmt.Sprintf("%d in %s → %s", j.MaxRetry, secs(j.FindTime), banFor(j.BanTime))
				}
				l = append(l, fg(cText).Render(pad(j.Name, nw))+fg(cMute).Render(pad(fmt.Sprintf("%d / %d", j.CurBanned, j.TotalBanned), 22)+pad(fmt.Sprintf("%d / %d", j.CurFailed, j.TotalFailed), 22)+rule))
			}
			return l
		}},
		{"fail2ban · what each jail watches", true, func(in int) []string {
			nw := jailNameW(s.Jails)
			var l []string
			for _, j := range s.Jails {
				for i, p := range wrap(watches(j), max(10, in-nw)) {
					lead := strings.Repeat(" ", nw)
					if i == 0 {
						lead = pad(j.Name, nw)
					}
					l = append(l, fg(cText).Render(pad(lead, nw))+fg(cMute).Render(p))
				}
			}
			if len(l) > 0 {
				l = append(l, "")
			}
			if ba := s.F2B.BanAction; ba != "" {
				l = append(l, kvWrap("Ban action", banActionWords(ba), in)...)
			}
			return l
		}},
		{fmt.Sprintf("Allow list (%d)", len(s.Allow)), true, func(in int) []string {
			l := []string{}
			aw := len("ADDRESS") + 2
			for _, x := range s.Allow {
				aw = max(aw, len([]rune(x.Addr))+2)
			}
			if p := a.allowPend; p != nil {
				aw = max(aw, len([]rune(p.Addr))+2)
			}
			base := strings.Join(s.AllowBase, " ")
			aw = max(aw, min(len([]rune(base))+2, 24))
			const ww = 9 // the "● you" / "○ yours" marker column
			l = append(l, "  "+fg(cFaint).Render(pad("ADDRESS", aw)+pad("ADDED", 18)+pad("", ww)+"NOTE"))
			l = append(l, "  "+fg(cMute).Render(pad(trunc(base, aw-2), aw)+pad("built in", 18)+pad("", ww)+"jail.local"))
			for i, x := range s.Allow {
				txt := fg(cText).Render(pad(x.Addr, aw)) + fg(cMute).Render(pad(x.Added, 18)) + pad(a.allowWho(x), ww) + fg(cMute).Render(x.Note)
				if x.Addr == a.allowDel { // being removed: faded, with a spinner where the date goes
					l = append(l, tag(allowTag+i)+"  "+fg(cFaint).Render(pad(x.Addr, aw)+pad(a.spinner()+" removing…", 18)+pad("", ww)+x.Note))
					continue
				}
				if i == a.allowCur && a.focus == focusContent && a.cfocus == stopAllow {
					l = append(l, tag(allowTag+i)+onBg(fg(cAccent).Render("▌")+" "+txt, in, cSelBg))
				} else {
					l = append(l, tag(allowTag+i)+"  "+txt)
				}
			}
			if p := a.allowPend; p != nil { // being saved: faded, with a spinner where the date goes
				l = append(l, "  "+fg(cFaint).Render(pad(p.Addr, aw)+pad(a.spinner()+" saving…", 18)+pad("", ww)+p.Note))
			}
			return l
		}},
		{a.bansTitle(len(vis), len(s.Bans)), true, func(in int) []string {
			bar := a.fwSearchBar(in)
			if len(vis) == 0 {
				if a.fwQuery != "" {
					return append(bar, "  "+fg(cMute).Render("no ban matches"))
				}
				return append(bar, "  "+fg(cMute).Render("none   (")+k("b")+fg(cMute).Render(" blocks an address or range)"))
			}
			type brow struct {
				addr, src, started, expires, note string
				del                               bool // being unblocked
			}
			var rows []brow
			aw, sw, dw, ew := len("ADDRESS")+2, len("SOURCE")+2, len("STARTED")+2, len("EXPIRES")+2 // columns grow to fit their longest value
			for _, b := range vis {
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
				note := b.Note.Note
				if b.Note.Owner != "" {
					if note != "" {
						note += "  · "
					}
					note += b.Note.Owner
				}
				started, expires := b.Note.Added, "–"
				switch {
				case b.Rule == "tsa":
					expires = "never"
				case !b.Since.IsZero():
					started, expires = b.Since.Format("2006-01-02 15:04"), until(b.Until)
				}
				del := a.banDel == b.IP+"|"+b.Jail
				if del {
					started = a.spinner() + " unblocking…"
				}
				rows = append(rows, brow{b.IP, src, started, expires, note, del})
				aw, sw, dw, ew = max(aw, len([]rune(b.IP))+2), max(sw, len([]rune(src))+2), max(dw, len([]rune(started))+2), max(ew, len([]rune(expires))+2)
			}
			kinds := firewall.Groups(vis, 3)
			l := bar
			grouped := false
			for _, k := range kinds {
				grouped = grouped || k != firewall.GroupNone
			}
			if grouped { // a hint above the list, only when there is a group to explain
				for _, p := range wrap("Bans bracketed together share a network: press B on one to block the whole network.", max(10, in-2)) {
					l = append(l, "  "+mutedKeys(p, "B"))
				}
				l = append(l, "")
			}
			l = append(l, "  "+fg(cFaint).Render(pad("ADDRESS", aw)+pad("SOURCE", sw)+pad("STARTED", dw)+pad("EXPIRES", ew)+"NOTE"))
			for i, r := range rows {
				// the bracket takes the second column of the two the list reserves for the selection marker, so nothing shifts
				br := fg(cAmber).Render(map[int]string{firewall.GroupNone: " ", firewall.GroupStart: "╭", firewall.GroupMid: "│", firewall.GroupEnd: "╰"}[kinds[i]])
				txt := fg(cText).Render(pad(r.addr, aw)) + fg(cMute).Render(pad(r.src, sw)+pad(r.started, dw)+pad(r.expires, ew)+r.note)
				if r.del { // being unblocked: faded, no selection bar
					l = append(l, tag(i)+" "+br+fg(cFaint).Render(pad(r.addr, aw)+pad(r.src, sw)+pad(r.started, dw)+pad(r.expires, ew)+r.note))
					continue
				}
				if i == a.fwCur && a.focus == focusContent && a.cfocus == stopBans { // same marker as the other screens; the other boxes are indented to line up with it
					l = append(l, tag(i)+onBg(fg(cAccent).Render("▌")+br+txt, in, cSelBg))
				} else {
					l = append(l, tag(i)+" "+br+txt)
				}
			}
			return l
		}},
	}
	for i := range cs {
		if !strings.HasPrefix(cs[i].title, "Bans") && !strings.HasPrefix(cs[i].title, "Allow list") { // the Bans rows carry the selection marker's two columns themselves
			cs[i].body = indented(cs[i].body)
		}
	}
	l := a.layoutBoxes(w, cs)
	if a.fwFollow { // keep the selected ban on screen
		a.fwFollow = false
		want := tag(a.fwCur)
		if a.cfocus == stopAllow {
			want = tag(allowTag + a.allowCur)
		}
		if a.fwTop { // the search line: bring the top of the Bans box into view, whether or not any row matches
			a.fwTop = false
			for i, ln := range l {
				if strings.Contains(ansi.Strip(ln), "╭─ Bans") {
					if i < a.fwScroll || i+3 >= a.fwScroll+h {
						a.fwScroll = i
					}
					break
				}
			}
			want = "no row to follow" // matches no line
		}
		for i, ln := range l {
			if strings.HasPrefix(ln, want) {
				top, bottom := i, i
				if a.cfocus == stopBans && a.fwCur == 0 {
					for top = i; top > 0 && !strings.Contains(ansi.Strip(l[top]), "╭─ Bans"); top-- { // back up to the box's title line
					}
				}
				if a.cfocus == stopBans && a.fwCur == len(vis)-1 {
					for j := i + 1; j < len(l); j++ { // down to the box's bottom border (the cluster hint can sit in between)
						if bottom = j; strings.Contains(ansi.Strip(l[j]), "╰") {
							break
						}
					}
				}
				if top < a.fwScroll {
					a.fwScroll = max(0, top)
				} else if bottom >= a.fwScroll+h {
					a.fwScroll = bottom - h + 1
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
	n := len(a.visBans())
	if a.cfocus == stopAllow {
		switch k {
		case "up", "k":
			if a.allowCur > 0 {
				a.allowCur--
				a.fwFollow = true
			} else {
				a.fwScroll = max(0, a.fwScroll-1)
			}
			return nil
		case "down", "j":
			if a.fw != nil && a.allowCur < len(a.fw.Allow)-1 {
				a.allowCur++
				a.fwFollow = true
			} else if n > 0 { // past the last entry: on to the first ban
				a.cfocus, a.fwCur, a.fwFollow = stopBans, 0, true
			} else {
				a.fwScroll++
			}
			return nil
		case "u", "d", "delete", "enter":
			return a.askAllowRemove()
		}
	}
	if a.cfocus != stopBans && a.cfocus != stopAllow { // the keyboard is on a collapsible box: enter/space open and close it, the arrows scroll the page
		switch k {
		case "enter", " ":
			a.toggleFold(a.cfocus)
			return nil
		case "up", "k":
			a.fwScroll = max(0, a.fwScroll-1)
			return nil
		case "down", "j":
			a.fwScroll++
			return nil
		}
	}
	switch k {
	case "enter":
		return a.openBanDetail()
	case "up", "k": // moves the selection; at the first ban it carries on scrolling the page, so the top boxes can be reached
		if n > 0 && a.fwCur > 0 {
			a.fwCur, a.fwFollow = a.fwCur-1, true
		} else if a.fw != nil && len(a.fw.Allow) > 0 { // above the first ban: back to the last allowed address
			a.cfocus, a.allowCur, a.fwFollow = stopAllow, len(a.fw.Allow)-1, true
		} else {
			a.fwScroll = max(0, a.fwScroll-1)
		}
	case "down", "j": // likewise at the last ban: the page scrolls on to the bottom
		if n > 0 && a.fwCur < n-1 {
			a.fwCur, a.fwFollow = a.fwCur+1, true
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
	case "B": // block the whole /24 network of the selected ban
		if a.cfocus == stopBans {
			return a.banNetwork()
		}
	case "r":
		return a.loadFirewall() // the old data stays on screen until the new arrives
	case "b":
		return a.openBan("", "", "manual")
	case "a":
		return a.openAllow()
	case "/":
		if a.cfocus == stopBans {
			return a.startFwSearch()
		}
	case "u":
		if a.cfocus == stopBans {
			return a.askUnban()
		}
	}
	return nil
}

// askUnban confirms and removes the selected ban: a fail2ban ban or one of our own blocks.
func (a *App) askUnban() tea.Cmd {
	vis := a.visBans()
	if len(vis) == 0 {
		return nil
	}
	b := vis[min(a.fwCur, len(vis)-1)]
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
			a.fw.Bans, a.banDel = keep, ""
			return nil
		}
		return a.loadFirewall()
	}
	a.modal = &modal{title: "Unblock " + b.IP + "?", buttons: []string{"Unblock", "Allow always", "Cancel"}, body: []string{b.IP + " (" + map[bool]string{true: "fail2ban " + b.Jail, false: "blocked by tsa"}[b.Jail != ""] + ")", "will be able to reach the server again.", "", fg(cMute).Render("Allow always: unblock and never ban it again")},
		pick: func(i int) tea.Cmd {
			switch i {
			case 0:
				a.banDel = b.IP + "|" + b.Jail
				return a.run(spec)
			case 1:
				ck, addr, ov := a.allowCheck(b.IP)
				if !ck.ready { // already allowed, covered by a hand-made rule, ...
					a.note("Can't allow " + b.IP + ": " + strings.Join(ck.lines, "; "))
					return nil
				}
				e := firewall.Allowed{Addr: addr, Note: "from the Bans list", Mine: a.isMe(addr)}
				list := firewall.AllowAdd(a.fw.Allow, e)
				a.allowPend = &e
				return a.allowJob("Allow "+addr, addr+" unblocked and added to the allow list", list, ov.Lift)
			}
			return nil
		}}
	return nil
}

// indented gives a box's lines the two-column indent the selectable rows use for their marker.
func indented(f func(int) []string) func(int) []string {
	return func(in int) []string {
		l := f(in - 2)
		for i := range l {
			l[i] = "  " + l[i]
		}
		return l
	}
}

// until words the time left of a ban: "in 5h 12m", "in 25m", or "due" once it has passed.
func until(t time.Time) string {
	d := time.Until(t)
	switch {
	case t.IsZero():
		return "–"
	case d <= 0:
		return "due"
	case d >= 24*time.Hour:
		return fmt.Sprintf("in %dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	case d >= time.Hour:
		return fmt.Sprintf("in %dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("in %dm", max(1, int(d.Minutes())))
}

func jailNameW(js []firewall.Jail) int {
	w := 6
	for _, j := range js {
		w = max(w, len([]rune(j.Name))+2)
	}
	return w
}

// secs words a number of seconds: "10m", "1h", "1d", "1w", else seconds.
func secs(n int) string {
	switch {
	case n > 0 && n%604800 == 0:
		return fmt.Sprintf("%dw", n/604800)
	case n > 0 && n%86400 == 0:
		return fmt.Sprintf("%dd", n/86400)
	case n > 0 && n%3600 == 0:
		return fmt.Sprintf("%dh", n/3600)
	case n > 0 && n%60 == 0:
		return fmt.Sprintf("%dm", n/60)
	}
	return fmt.Sprintf("%ds", n)
}

func banFor(n int) string {
	if n < 0 {
		return "banned for good"
	}
	return secs(n) + " ban"
}

// watches names what a jail reads: its log files by site ("access.log" is the main one), or the journal when it has none.
func watches(j firewall.Jail) string {
	var names []string
	seen := map[string]bool{}
	for _, p := range j.Paths {
		n := p[strings.LastIndex(p, "/")+1:]
		switch {
		case n == "access.log":
			n = "main log"
		case strings.HasSuffix(n, ".access.log"):
			n = strings.TrimSuffix(n, ".access.log")
		}
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "systemd journal"
	}
	return strings.Join(names, ", ")
}

// banActionWords says in plain words what the configured ban action does.
func banActionWords(a string) string {
	switch {
	case strings.Contains(a, "rich-rules"):
		return a + " (a firewalld rich rule per ban, kept until it expires)"
	case strings.Contains(a, "ipset"):
		return a + " (an entry in a firewalld ipset)"
	}
	return a
}

// kvWrap is a label and a value that wraps under itself when the box is narrow.
func kvWrap(k, v string, in int) []string {
	var l []string
	for i, p := range wrap(v, max(10, in-14)) {
		lead := strings.Repeat(" ", 14)
		if i == 0 {
			lead = pad(k, 14)
		}
		l = append(l, fg(cFaint).Render(lead)+fg(cMute).Render(p))
	}
	return l
}

// toggleFold opens or closes a collapsible box.
func (a *App) toggleFold(id int) {
	var d stopDef
	for _, x := range stopDefs {
		if x.id == id {
			d = x
		}
	}
	if a.folds.open == nil {
		a.folds.open = map[int]bool{}
	}
	a.folds.open[id] = !a.folds.isOpen(d)
}
