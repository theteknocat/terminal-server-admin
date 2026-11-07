package ui

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/firewall"
)

type banHistMsg struct {
	ip   string
	recs []firewall.Record
}

type banOwnerMsg struct {
	ip   string
	info firewall.Info
}

// banDetail is the state behind the ban detail pager: the pieces arrive one by one and the pager is redrawn as they do.
type banDetail struct {
	ban      firewall.Ban
	idx      int
	recs     []firewall.Record
	recsDone bool
	info     *firewall.Info
}

// openBanDetail (enter on a ban): what is known at once is shown now, the database history and the owner fill in behind it.
func (a *App) openBanDetail() tea.Cmd {
	if a.fw == nil || len(a.fw.Bans) == 0 {
		return nil
	}
	i := min(a.fwCur, len(a.fw.Bans)-1)
	d := &banDetail{ban: a.fw.Bans[i], idx: i}
	a.bdet = d
	a.pager = &pager{title: "Ban · " + d.ban.IP, raw: true, more: []string{"1:B block address/range", "1:u unblock"}}
	a.pager.extra = map[string]func() tea.Cmd{
		"B": func() tea.Cmd { return a.openBan(strings.SplitN(d.ban.IP, "/", 2)[0], "", "manual") },
		"u": func() tea.Cmd { a.fwCur = d.idx; return a.askUnban() },
	}
	a.pager.lines = a.banDetailLines()
	ip := strings.SplitN(d.ban.IP, "/", 2)[0]
	hist, look := a.src.History, a.src.Lookup
	var cmds []tea.Cmd
	if hist != nil && d.ban.Jail != "" { // only fail2ban's own bans are in its database
		cmds = append(cmds, func() tea.Msg { return banHistMsg{d.ban.IP, hist(ip)} })
	} else {
		d.recsDone = true
	}
	if addr, err := netip.ParseAddr(ip); err == nil && look != nil {
		cmds = append(cmds, func() tea.Msg { return banOwnerMsg{d.ban.IP, look(addr)} })
	}
	a.pager.lines = a.banDetailLines()
	return tea.Batch(cmds...)
}

func (a *App) onBanDetail(ip string, f func(d *banDetail)) {
	if a.bdet == nil || a.bdet.ban.IP != ip {
		return
	}
	f(a.bdet)
	if a.pager != nil && a.pager.raw && strings.HasPrefix(a.pager.title, "Ban · ") {
		a.pager.lines = a.banDetailLines()
	}
}

func (a *App) banDetailLines() []string {
	d := a.bdet
	b := d.ban
	w := max(30, a.w-16)
	row := func(k, v string) string { return "  " + fg(cFaint).Render(pad(k, 18)) + fg(cText).Render(v) }
	head := func(t string) string { return "  " + fg(cAccent).Bold(true).Render(t) }
	src := "manual rule"
	switch {
	case b.Jail != "":
		src = "fail2ban jail " + b.Jail
	case b.Rule == "tsa":
		src = "blocked from this app"
	}
	l := []string{"", row("Address", b.IP), row("Source", src)}
	if !b.Since.IsZero() {
		l = append(l, row("Started", b.Since.Format("2006-01-02 15:04:05")), row("Expires", b.Until.Format("2006-01-02 15:04:05")+"  ("+until(b.Until)+")"))
	}
	if n := b.Note; b.Rule == "tsa" {
		l = append(l, row("Added", n.Added+" ("+orDash(n.From)+")"))
		if n.Note != "" {
			l = append(l, row("Note", n.Note))
		}
	}
	switch {
	case d.info == nil:
		l = append(l, row("Owner", a.spinner()+" looking up…"))
	case d.info.Err != "":
		l = append(l, row("Owner", d.info.Err))
	default:
		i := d.info
		l = append(l, row("Owner", strings.TrimSpace(strings.Join([]string{i.Owner, i.Country, orAS(i)}, "  "))))
		if i.Registered.IsValid() {
			l = append(l, row("Registered block", i.Registered.String()))
		}
		if i.Announced.IsValid() {
			l = append(l, row("Announced prefix", i.Announced.String()))
		}
	}
	if b.Jail == "" { // our own blocks and hand-made rules are not in fail2ban's database
		return l
	}
	l = append(l, "")
	if !d.recsDone {
		return append(l, "  "+fg(cMute).Render("reading fail2ban's database…"))
	}
	if len(d.recs) == 0 {
		return append(l, "  "+fg(cMute).Render("fail2ban's database has no record of this address."))
	}
	count := 0
	for _, r := range d.recs {
		count = max(count, r.Count)
	}
	l = append(l, row("Times banned", fmt.Sprint(count)))
	var trig *firewall.Record
	for i := range d.recs { // this jail's latest ban if it has the lines, else the newest that does
		if len(d.recs[i].Matches) > 0 && (trig == nil || d.recs[i].Jail == b.Jail) {
			trig = &d.recs[i]
			if trig.Jail == b.Jail {
				break
			}
		}
	}
	if trig != nil {
		l = append(l, "", head("What triggered the latest ban ("+trig.Jail+")"))
		for _, m := range trig.Matches {
			for i, p := range wrapRunes(strings.TrimSpace(m), w) {
				pre := "  "
				if i > 0 {
					pre = "      "
				}
				l = append(l, pre+fg(cFaint).Render(p))
			}
		}
	}
	l = append(l, "", head("Bans of this address"))
	for _, r := range d.recs {
		l = append(l, "  "+fg(cText).Render(pad(r.When.Format("2006-01-02 15:04"), 18))+fg(cMute).Render(pad(r.Jail, 20)+fmt.Sprintf("%s  (ban #%d)", banLen(r.Length), r.Count)))
	}
	return l
}

// banLen writes a ban length as "1d", "1h", "90m" (no seconds).
func banLen(d time.Duration) string {
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", int(d.Hours())/24)
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
