package ui

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/firewall"
	"tsa/internal/logs"
)

type lookupMsg struct {
	ip   netip.Addr
	info firewall.Info
}

type banChoice struct{ label, val string }

// banDlg blocks an address or range. It is opened empty from the Firewall screen and pre-filled from a log entry.
type banDlg struct {
	target, note textinput.Model
	from         string // "manual" or "logs"
	ip           netip.Addr
	looking      bool
	info         *firewall.Info
	choices      []banChoice
	at, btn      int
	wideOK       bool // the wide-range warning was shown and the user pressed Block again
	msg          string
	links        []string   // http(s) links found in the log line (user agent, referer, request)
	seed         netip.Addr // a member address to look up when the field holds a network (the lookup then describes a real host)
	extra        *banChoice // the network the dialog was opened for, offered among the choices
}

const (
	banTarget = iota
	banNote
	banChoice0 // banChoice0+i for choices
)

var banButtons = []string{"Block", "Cancel"}

// stops are the focusable rows: target, note, the lookup choices, buttons.
func (d *banDlg) stops() int { return 3 + len(d.choices) }

func (d *banDlg) isButtons() bool { return d.at == d.stops()-1 }

func (d *banDlg) focus() {
	d.target.Blur()
	d.note.Blur()
	switch d.at {
	case banTarget:
		d.target.Focus()
	case banNote:
		d.note.Focus()
	}
}

func (a *App) openBan(ip, note, from string) tea.Cmd {
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	d := &banDlg{from: from, target: newInput(ip, 36, 60), note: newInput(note, 36, 120)}
	d.focus()
	a.bd = d
	return tea.Batch(a.banLookup(), a.loadFirewallIfMissing())
}

// banLookup starts the owner/range lookup for whatever the address field holds.
func (a *App) banLookup() tea.Cmd {
	d := a.bd
	p, err := firewall.ParseTarget(d.target.Value())
	if err != nil {
		return nil
	}
	ip := p.Addr()
	if d.seed.IsValid() {
		ip, d.seed = d.seed, netip.Addr{}
	}
	if d.ip == ip && (d.looking || d.info != nil) {
		return nil
	}
	d.ip, d.looking, d.info, d.choices = ip, true, nil, nil
	look := a.src.Lookup
	return func() tea.Msg {
		if look == nil {
			return lookupMsg{ip, firewall.Info{Err: "no lookup available"}}
		}
		return lookupMsg{ip, look(ip)}
	}
}

func (a *App) onLookup(m lookupMsg) {
	d := a.bd
	if d == nil || d.ip != m.ip {
		return
	}
	d.looking, d.info = false, &m.info
	single := netip.PrefixFrom(m.ip, m.ip.BitLen())
	d.choices = []banChoice{{"This address only", m.ip.String()}}
	if d.extra != nil && d.extra.val != m.ip.String() {
		d.choices = append(d.choices, *d.extra)
	}
	add := func(label string, p netip.Prefix) {
		if p.IsValid() && p != single && !(len(d.choices) > 1 && d.choices[len(d.choices)-1].val == p.String()) {
			d.choices = append(d.choices, banChoice{label, p.String()})
		}
	}
	add("Registered block", m.info.Registered)
	add("Announced prefix", m.info.Announced)
	if len(d.choices) == 2 && m.info.Registered == m.info.Announced {
		d.choices[1].label = "Registered block / announced prefix"
	}
}

// bdSkipDisabled keeps the focus off the Block button while it is disabled: it lands on Cancel instead.
func (a *App) bdSkipDisabled() {
	if d := a.bd; d.isButtons() {
		if ck, _, _ := a.blockCheck(d.target.Value()); !ck.ready {
			d.btn = 1
		}
	}
}

func (a *App) bdKey(msg tea.KeyMsg) tea.Cmd {
	d := a.bd
	k := msg.String()
	d.msg = ""
	switch k {
	case "esc":
		a.bd = nil
		return nil
	case "up", "shift+tab":
		d.at = (d.at + d.stops() - 1) % d.stops()
		d.focus()
		a.bdSkipDisabled()
		return nil
	case "down", "tab":
		d.at = (d.at + 1) % d.stops()
		d.focus()
		a.bdSkipDisabled()
		return nil
	}
	switch {
	case d.at == banTarget:
		if k == "enter" {
			if _, err := firewall.ParseTarget(d.target.Value()); err != nil {
				d.msg = err.Error()
				return nil
			}
			return a.banLookup()
		}
		before := d.target.Value()
		var cmd tea.Cmd
		d.target, cmd = d.target.Update(msg)
		if d.target.Value() != before {
			d.wideOK = false
		}
		return cmd
	case d.at == banNote:
		if k == "enter" {
			d.at++
			d.focus()
			return nil
		}
		var cmd tea.Cmd
		d.note, cmd = d.note.Update(msg)
		return cmd
	case d.isButtons():
		switch k {
		case "left", "h", "right", "l":
			if ck, _, _ := a.blockCheck(d.target.Value()); ck.ready { // Block is disabled until the check passes: Cancel is the only stop
				d.btn = (d.btn + 1) % 2
			}
		case "enter", " ":
			if d.btn == 1 {
				a.bd = nil
				return nil
			}
			return a.bdRun()
		}
	default: // a lookup choice: copy it into the address field
		if k == "enter" || k == " " {
			d.target.SetValue(d.choices[d.at-banChoice0].val)
			d.wideOK = false
		}
	}
	return nil
}

// sessionIP is the address this admin is logged in from, so a ban can't lock them out. Invalid when unknown.
func sessionIP() netip.Addr {
	for _, v := range []string{os.Getenv("SSH_CONNECTION"), os.Getenv("SSH_CLIENT")} {
		if f := strings.Fields(v); len(f) > 0 {
			if a, err := netip.ParseAddr(f[0]); err == nil {
				return a
			}
		}
	}
	// sudo drops SSH_CONNECTION; `who am i` still names the host the tty came from: "peter pts/0 2026-11-05 10:00 (203.0.113.7)"
	if out, err := exec.Command("who", "am", "i").Output(); err == nil {
		s := string(out)
		if i, j := strings.LastIndex(s, "("), strings.LastIndex(s, ")"); i >= 0 && j > i {
			if a, err := netip.ParseAddr(s[i+1 : j]); err == nil {
				return a
			}
		}
	}
	// no login record for this tty (tmux, screen): sudo's own environment still has the original SSH_CONNECTION
	for pid, n := os.Getppid(), 0; pid > 1 && n < 8; n++ {
		if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid)); err == nil {
			for _, kv := range strings.Split(string(b), "\x00") {
				if v, ok := strings.CutPrefix(kv, "SSH_CONNECTION="); ok {
					if f := strings.Fields(v); len(f) > 0 {
						if a, err := netip.ParseAddr(f[0]); err == nil {
							return a
						}
					}
				}
			}
		}
		pid = parentPID(pid)
	}
	// last resort: the one address the login user is connected from
	if u := os.Getenv("SUDO_USER"); u != "" {
		if out, err := exec.Command("who").Output(); err == nil {
			var found netip.Addr
			for _, ln := range strings.Split(string(out), "\n") {
				f := strings.Fields(ln)
				i, j := strings.LastIndex(ln, "("), strings.LastIndex(ln, ")")
				if len(f) == 0 || f[0] != u || i < 0 || j <= i {
					continue
				}
				a, err := netip.ParseAddr(ln[i+1 : j])
				if err != nil || (found.IsValid() && found != a) {
					return netip.Addr{} // several different addresses: don't guess
				}
				found = a
			}
			return found
		}
	}
	return netip.Addr{}
}

// parentPID reads a process's parent from /proc/<pid>/stat (the field after the ")" that closes the command name); 0 if unknown.
func parentPID(pid int) int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndex(s, ")")+1:])
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

func (a *App) bdRun() tea.Cmd {
	d := a.bd
	p, err := firewall.ParseTarget(d.target.Value())
	if err == nil {
		err = firewall.Refuse(p, a.me)
	}
	if err != nil {
		d.msg = err.Error()
		return nil
	}
	ck, _, ov := a.blockCheck(d.target.Value())
	if !ck.ready { // still loading, or the address collides with the Allow list: the button does nothing
		return nil
	}
	if firewall.Wide(p) && !d.wideOK {
		d.wideOK = true
		d.msg = fmt.Sprintf("/%d is a wide range: choose Block again to confirm", p.Bits())
		return nil
	}
	n := firewall.Note{Note: strings.TrimSpace(d.note.Value()), From: d.from}
	if d.info != nil && d.ip == p.Addr() {
		n.Owner = d.info.Owner
		if n.Owner == "" {
			n.Owner = d.info.ASName
		}
	}
	var cur map[string]firewall.Note
	if a.fw != nil {
		cur = a.fw.Notes
	}
	notes := firewall.WithNote(cur, p, n)
	a.bd = nil
	script := firewall.BanScript(p, notes)
	if len(ov.Drop) > 0 { // the block first, then the allowed entries it replaces
		script += firewall.AllowScript(a.fw.AllowBase, removeAllowed(a.fw.Allow, ov.Drop))
	}
	script += liftScript(ov.Replace, nil) // then fail2ban's own bans for it: the permanent block replaces them
	return a.run(jobSpec{title: "Block " + p.String(), target: "fw:" + p.String(), okMsg: "Blocked " + p.String(), script: script,
		show: "firewall-cmd --permanent --ipset=" + firewall.SetName(p) + " --add-entry=" + p.String() + " (+ runtime), note saved to " + firewall.NotesPath + map[bool]string{true: ", lift " + fmt.Sprint(len(ov.Replace)) + " fail2ban ban(s)"}[len(ov.Replace) > 0],
		onOK: func() tea.Cmd {
			if a.opts.Demo && a.fw != nil {
				shown := p.String()
				if p.IsSingleIP() {
					shown = p.Addr().String()
				}
				a.fw.Notes = notes
				a.fw.Allow = removeAllowed(a.fw.Allow, ov.Drop)
				var keep []firewall.Ban
				for _, b := range a.fw.Bans {
					lifted := false
					for _, l := range ov.Replace {
						lifted = lifted || (l.IP == b.IP && l.Jail == b.Jail)
					}
					if !lifted {
						keep = append(keep, b)
					}
				}
				a.fw.Bans = keep
				a.fw.Bans = append(a.fw.Bans, firewall.Ban{IP: shown, Rule: "tsa", Prefix: p, Note: notes[p.String()]})
				return nil
			}
			return a.loadFirewall()
		}})
}

func (a *App) bdView() string {
	d := a.bd
	tight := a.h < 30 // a short terminal: drop the spacing and hints so the buttons stay on screen
	w := min(a.w-8, 84)
	for i, u := range d.links { // wide enough for the longest link on one line, as far as the screen allows
		if i < 3 {
			w = max(w, min(a.w-4, len([]rune(u))+6))
		}
	}
	iw := w - 4
	gap := func(l []string) []string {
		if tight {
			return l
		}
		return append(l, "")
	}
	field := func(stop int, label string, in textinput.Model) string {
		txt := fg(cFaint).Render(pad(label, 17)) + "[" + pad(in.View(), in.Width) + "]"
		if d.at == stop {
			return tag(stop) + onBg(fg(cAccent).Render("▌ ")+txt, iw, cSelBg)
		}
		return tag(stop) + "  " + txt
	}
	l := []string{}
	if !tight {
		l = append(l, "")
	}
	head := "  " + fg(cAccent).Bold(true).Render("Block an address or range")
	if c := a.fwCorner(); c != "" { // top right: loading, or the firewall state can't be read
		head += strings.Repeat(" ", max(1, iw+1-lipgloss.Width(head)-lipgloss.Width(c))) + c
	}
	l = append(l, head)
	l = gap(l)
	l = append(l, field(banTarget, "Address / range", d.target), field(banNote, "Note", d.note))
	ck, _, _ := a.blockCheck(d.target.Value())
	for _, ln := range ck.lines {
		c := cAmber
		if ck.bad {
			c = cRed
		}
		for _, w := range wrap(ln, iw-4) {
			l = append(l, "  "+fg(c).Render(w))
		}
	}
	l = gap(l)
	switch {
	case d.looking:
		l = append(l, "  "+fg(cAccent).Render(a.spinner())+" "+fg(cMute).Render("Looking up the owner…"))
	case d.info != nil && d.info.Err != "":
		l = append(l, "  "+fg(cAmber).Render(trunc(d.info.Err, iw-4)))
		if !tight {
			l = append(l, "  "+k("↵")+fg(cMute).Render(" in the address field retries; the address itself can still be blocked."))
		}
	case d.info != nil:
		var parts []string
		for _, s := range []string{d.info.Owner, d.info.Country, strings.TrimSpace(orAS(d.info))} {
			if s != "" {
				parts = append(parts, s)
			}
		}
		ow := wrapRunes(strings.Join(parts, " · "), iw-9)
		if len(ow) > 2 {
			ow = append(ow[:1], trunc(strings.Join(ow[1:], " "), iw-9))
		}
		for i, s := range ow {
			lead := strings.Repeat(" ", 7)
			if i == 0 {
				lead = fg(cFaint).Render("Owner  ")
			}
			l = append(l, "  "+lead+fg(cText).Render(s))
		}
		if !tight {
			l = append(l, "  "+fg(cMute).Render("Pick a range to copy it into the address field:"))
		}
		for i, c := range d.choices {
			on := strings.TrimSpace(d.target.Value()) == c.val
			mark := "○"
			if on {
				mark = "●"
			}
			txt := mark + " " + pad(c.label, 36) + c.val
			if d.at == banChoice0+i {
				l = append(l, tag(banChoice0+i)+onBg(fg(cAccent).Render("▌ ")+fg(cText).Render(txt), iw, cSelBg))
			} else {
				l = append(l, tag(banChoice0+i)+"  "+fg(cText).Render(txt))
			}
		}
	default:
		l = append(l, "  "+k("↵")+fg(cMute).Render(" in the address field looks up its owner and ranges."))
	}
	if len(d.links) > 0 {
		l = gap(l)
		l = append(l, "  "+fg(cFaint).Render("Link in log line:"))
		for i, u := range d.links {
			if i == 3 || (tight && i == 1) {
				break
			}
			// a link longer than the dialog wraps over several lines, each one a hyperlink to the whole URL
			// (OSC 8), so ctrl+click opens it from any part
			for _, part := range wrapRunes(u, iw-2) {
				l = append(l, "  "+hyperlink(u, fg(cCyan).Render(part)))
			}
		}
	}
	if !tight && (a.fw == nil || len(tsaBans(a.fw)) == 0) {
		l = append(l, "", "  "+fg(cMute).Render("The first ban creates the tsa-block ipset and reloads firewalld once."))
	}
	var btns []string
	for i, b := range banButtons {
		s := lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Padding(0, 2)
		if i == 0 && !ck.ready { // not usable yet: the firewall data is loading, or the address collides with the Allow list
			s = lipgloss.NewStyle().Background(cSelBg).Foreground(cFaint).Padding(0, 2)
		} else if d.isButtons() && i == d.btn {
			s = lipgloss.NewStyle().Background(cRed).Foreground(cDark).Bold(true).Padding(0, 2)
			if i == 1 {
				s = lipgloss.NewStyle().Background(cAccent).Foreground(cDark).Bold(true).Padding(0, 2)
			}
		}
		btns = append(btns, s.Render(b))
	}
	brow := strings.Join(btns, "  ")
	msg := ""
	if d.msg != "" {
		m := trunc(d.msg, iw-4)
		msg = strings.Repeat(" ", max(0, (iw-lipgloss.Width(m))/2)) + fg(cAmber).Bold(true).Render(m)
	}
	l = gap(l)
	l = append(l, strings.Repeat(" ", max(0, (iw-lipgloss.Width(brow))/2))+brow, msg)
	l = append(l, hintLines(hs("1:↑/↓ move", "1:enter pick/lookup", "0:esc cancel"), iw, "  ")...)
	l, a.dz = harvest(l)
	return frame("Block", l, w, len(l)+2, cRed, cRed)
}

func orAS(i *firewall.Info) string {
	switch {
	case i.ASN != "" && i.ASName != "":
		return "AS" + i.ASN + " " + i.ASName
	case i.ASN != "":
		return "AS" + i.ASN
	}
	return ""
}

func tsaBans(s *firewall.Snapshot) []firewall.Ban {
	var r []firewall.Ban
	for _, b := range s.Bans {
		if b.Rule == "tsa" {
			r = append(r, b)
		}
	}
	return r
}

// banFromLog opens the block dialog for the client of a log entry. The note starts empty: the owner is recorded on its own.
func (a *App) banFromLog(e logs.Entry) tea.Cmd {
	ip := strings.Trim(strings.TrimSpace(e.Client), "[]")
	if _, err := netip.ParseAddr(ip); err != nil {
		a.note("This entry has no client address")
		return nil
	}
	cmd := a.openBan(ip, "", "logs")
	if a.bd != nil {
		a.bd.links = logLinks(e.Agent, e.Referer, e.Path)
	}
	return cmd
}

var linkRe = regexp.MustCompile(`https?://[^\s"'<>)\];,]+`)

// logLinks returns the distinct http(s) links in the given log fields (bots often name an info page in their user agent).
func logLinks(fields ...string) []string {
	var out []string
	for _, f := range fields {
		for _, m := range linkRe.FindAllString(f, -1) {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// bdMouse: a click on a field or choice moves there (a choice also copies its range into the address field); the buttons act.
func (a *App) bdMouse(wheel, lx, ly int, inDlg bool) tea.Cmd {
	d, dl := a.bd, a.dlg
	if wheel != 0 || !inDlg || ly < 1 {
		return nil
	}
	if i := labelAt(dl.lines[ly], lx, banButtons); i >= 0 && strings.Contains(dl.lines[ly], banButtons[0]) {
		d.btn = i
		d.at = d.stops() - 1
		d.focus()
		return a.bdKey(enterKey)
	}
	if id, ok := dl.zones[ly-1]; ok && id < d.stops()-1 {
		d.at = id
		d.focus()
		if id >= banChoice0 {
			return a.bdKey(enterKey)
		}
	}
	return nil
}

// hyperlink makes text a terminal hyperlink (OSC 8) to url, so ctrl+click opens the whole link even when the text is cut short.
func hyperlink(url, text string) string {
	return "\x1b]8;;" + url + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

// banNetwork (B on a ban in the list) opens the Block dialog for the selected ban's whole /24 network, with the lookup
// describing that ban's address.
func (a *App) banNetwork() tea.Cmd {
	vis := a.visBans()
	if len(vis) == 0 {
		return nil
	}
	b := vis[min(a.fwCur, len(vis)-1)]
	ip := strings.SplitN(b.IP, "/", 2)[0]
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return nil
	}
	net, ok := firewall.Network24(b.IP)
	if !ok { // IPv6 or a range already: nothing to widen, block it as it is
		return a.openBan(b.IP, "", "manual")
	}
	if !a.canWrite() {
		a.note("Writes are disabled in --dry-run / fixture mode")
		return nil
	}
	d := &banDlg{from: "manual", target: newInput(net.String(), 36, 60), note: newInput("", 36, 120), seed: addr,
		extra: &banChoice{"This /24 network", net.String()}}
	d.focus()
	a.bd = d
	return a.banLookup()
}
