package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/sample"
)

func daysColor(d int) lipgloss.Color {
	switch {
	case d < 14:
		return cRed
	case d < 30:
		return cAmber
	}
	return cGreen
}

func daysBar(d int) string {
	n := min(5, max(0, (d*5+89)/90))
	return fg(daysColor(d)).Render(strings.Repeat("■", n)) + fg(cTrack).Render(strings.Repeat("■", 5-n)) + fg(daysColor(d)).Render(fmt.Sprintf(" %dd", d))
}

func (a *App) mark(i, cur int) string {
	if i == cur && (a.focus == focusContent) {
		return fg(cAccent).Render("▌") + " "
	}
	if i == cur {
		return fg(cMute).Render("▏") + " "
	}
	return "  "
}

func (a *App) selRow(line string, i, cur, w int) string {
	if i == cur && a.focus == focusContent {
		return tag(i) + onBg(line, w, cSelBg)
	}
	return tag(i) + line
}

// ---- Overview ----------------------------------------------------------------------------

// overviewLines is the Overview, scrolled when the cards are taller than the pane.
func (a *App) overviewLines(w, h int) []string {
	l := a.overviewAll(w, h)
	if over := len(l) - h; over > 0 {
		a.ovScroll = min(a.ovScroll, over)
		return l[a.ovScroll : a.ovScroll+h]
	}
	a.ovScroll = 0
	return l
}

func (a *App) overviewAll(w, h int) []string {
	cardW := w
	wide := w >= 96
	if wide {
		cardW = (w - 1) / 2
	}
	health, usage := a.healthCard(cardW-4), a.usageCard(cardW-4)
	info, sites := a.infoCard(cardW-4), a.sitesCard(cardW-4)
	if !wide {
		var out []string
		for _, c := range []struct {
			t string
			l []string
		}{{"Health", health}, {"Usage", usage}, {"System information", info}, {"Sites & certificates", sites}} {
			out = append(out, strings.Split(frame(c.t, c.l, w, len(c.l)+2, cMute, cText), "\n")...)
		}
		return out
	}
	r1 := max(len(health), len(usage)) + 2
	r2 := max(len(info), len(sites)) + 2
	if extra := h - r1 - r2; extra > 0 { // use the spare vertical space
		r1 += extra / 2
		r2 += extra - extra/2
	}
	rw := w - cardW - 1
	zip := func(lt string, ll []string, rt string, rl []string, hh int) []string {
		l := strings.Split(frame(lt, ll, cardW, hh, cMute, cText), "\n")
		r := strings.Split(frame(rt, rl, rw, hh, cMute, cText), "\n")
		out := make([]string, len(l))
		for i := range l {
			out[i] = l[i] + " " + r[i]
		}
		return out
	}
	return append(zip("Health", health, "Usage", usage, r1), zip("System information", info, "Sites & certificates", sites, r2)...)
}

func (a *App) healthCard(w int) []string {
	var l []string
	if len(a.hist) == 0 {
		if a.setup.Timer == "missing" || a.setup.Timer == "off" {
			return append(l, fg(cMute).Render("Health recording isn't set up."), fg(cMute).Render("Press S in the menu to set it up."))
		}
		return append(l, fg(cMute).Render("No health samples yet."), fg(cMute).Render("The sampler records once a minute."))
	}
	// 24 h graphs: a cell holds two buckets
	lw := 9
	n := max(8, w-lw-11)
	l = append(l, fg(cMute).Render("Last 24 hours")+fg(cMute).Render(recordingFor(a.histFirst, time.Now())))
	now := time.Now()
	hv := &healthView{rows: a.hist, sar: a.histSar, to: now, since: now.Add(-24 * time.Hour)}
	byLabel := map[string]hSeries{}
	for _, s := range a.hSeriesFor(hv) {
		byLabel[s.label] = s
	}
	// at most five graphs, those with data: the web side first, then what the kernel saw, then slow requests
	for _, name := range []string{"5xx", "Workers", "Mem free", "I/O wait", "Slow"} {
		s, ok := byLabel[name]
		if !ok {
			continue
		}
		vals, has := hv.buckets(s, 2*n)
		top := s.top
		for k := range vals {
			if !has[k] && k > 0 && (name == "Workers" || name == "Mem free") {
				vals[k] = vals[k-1] // a hole in the data keeps the last value instead of looking like a crash
			}
			if s.top <= 0 {
				top = max(top, vals[k])
			}
		}
		_, vs := hv.pairs(s)
		lo, hi, tot := math.MaxFloat64, 0.0, 0.0
		for _, v := range vs {
			lo, hi, tot = math.Min(lo, v), math.Max(hi, v), tot+v
		}
		var sum string
		switch name {
		case "5xx", "Slow":
			sum = fmt.Sprintf("%.0f total", tot)
		case "Workers":
			sum = fmt.Sprintf("peak %.0f", hi)
			if a.histMax > 0 {
				sum += fmt.Sprintf("/%d", a.histMax)
			}
		case "Mem free":
			sum = fmt.Sprintf("low %.0f MB", lo)
		default:
			sum = fmt.Sprintf("peak %.0f %%", hi)
		}
		l = append(l, fg(cMute).Render(pad(name, lw))+spark(vals, max(top, 1), n)+" "+sum)
	}

	ev := append(sample.Notable(a.hist, a.histMax, a.metrics.CPUs), sample.SarNotable(a.histSar)...)
	sort.Slice(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
	if len(ev) == 0 {
		return append(l, "", fg(cGreen).Render("✔ ")+"Nothing unusual recorded")
	}
	l = append(l, "")
	for i, e := range ev {
		if i == 4 {
			l = append(l, fg(cMute).Render(fmt.Sprintf("  … and %d more", len(ev)-4)))
			break
		}
		when := e.At.Format("15:04")
		if e.At.YearDay() != now.YearDay() {
			when = e.At.Format("Jan 2 15:04")
		}
		mark, col := "⚠ ", cAmber
		if !e.Warn {
			mark, col = "ℹ ", cMute
		}
		for k, part := range strings.Split(ansi.Wordwrap(when+" "+e.Text, w-2, ""), "\n") {
			lead := "  "
			if k == 0 {
				lead = fg(col).Render(mark)
			}
			l = append(l, lead+fg(cMute).Render(part))
		}
	}
	return l
}

func (a *App) usageCard(w int) []string {
	m := a.metrics
	frac := func(u, t uint64) float64 {
		if t == 0 {
			return 0
		}
		return float64(u) / float64(t)
	}
	vals := []string{fmt.Sprintf("%.2f / %s", m.Load[0], cpuNote(m.CPUs)), humanBytes(m.MemUsed) + " / " + humanBytes(m.MemTotal),
		humanBytes(m.SwapUsed) + " / " + humanBytes(m.SwapTotal), humanBytes(m.DiskUsed) + " / " + humanBytes(m.DiskTotal)}
	vw := 0
	for _, v := range vals {
		vw = max(vw, lipgloss.Width(v))
	}
	bw := max(6, w-9-vw-1) // the same bar width on every row, whatever the numbers say
	line := func(label string, f float64, val string) string {
		return fg(cMute).Render(pad(label, 8)) + " " + segBar(f, bw) + " " + pad(val, vw)
	}
	sw := max(8, w-2)
	return []string{
		line("Load", m.Load[0]/float64(max(1, m.CPUs)), vals[0]),
		"",
		line("Memory", frac(m.MemUsed, m.MemTotal), vals[1]),
		"",
		line("Swap", frac(m.SwapUsed, m.SwapTotal), vals[2]),
		"",
		line("Disk /", frac(m.DiskUsed, m.DiskTotal), vals[3]),
		"",
		fg(cMute).Render("Load history"),
		spark(a.loadH, max(1, float64(m.CPUs)), sw),
		fg(cMute).Render("Memory history"),
		spark(a.memH, 1, sw),
	}
}

func (a *App) infoCard(w int) []string {
	var l []string
	for _, kvp := range a.info {
		l = append(l, kv(kvp[0], kvp[1], 11))
	}
	l = append(l, kv("CPUs", fmt.Sprint(a.metrics.CPUs), 11), kv("Uptime", humanDur(a.metrics.Uptime), 11))
	return l
}

func (a *App) sitesCard(w int) []string {
	var l []string
	en, types := 0, map[string]int{}
	for _, r := range a.rows {
		if r.Enabled {
			en++
		}
		types[r.Type]++
	}
	l = append(l, kv("Sites", fmt.Sprintf("%d total · %d enabled · %d disabled", len(a.rows), en, len(a.rows)-en), 7))
	l = append(l, kv("", fmt.Sprintf("%s %d php  %s %d static  %s %d proxy", typeGlyph("php", a.nerd), types["php"], typeGlyph("static", a.nerd), types["static"], typeGlyph("proxy", a.nerd), types["proxy"]), 7), "")
	l = append(l, a.siteStatusList(w)...)
	return l
}

// ---- Sites -------------------------------------------------------------------------------

func typeIcon(t string) string {
	return map[string]string{"static": "▣", "php": "λ", "proxy": "⇄", "redirect": "↪"}[t]
}

// nerdTypeIcons: HTML5 for static, the PHP logo, exchange arrows for a proxy, a share arrow for a redirect.
var nerdTypeIcons = map[string]string{"static": "\uf13b", "php": "\ue73d", "proxy": "\uf0ec", "redirect": "\uf064"}

// typeGlyph is a site type's icon: the Nerd Font one when those are enabled.
func typeGlyph(t string, nerd bool) string {
	if n, ok := nerdTypeIcons[t]; ok && nerd {
		return n
	}
	return typeIcon(t)
}

func typeCell(t string, nerd bool) string {
	icon := typeGlyph(t, nerd)
	if icon == "" {
		icon = "?"
	}
	c := map[string]lipgloss.Color{"static": cAccent, "php": cPurple, "proxy": cCyan, "redirect": cAmber}[t]
	if c == "" {
		c = cMute
	}
	return fg(c).Render(icon + " " + t)
}

func webrootCell(r row, n int) string {
	switch {
	case r.Err != nil:
		return fg(cRed).Render("✖ " + trunc(r.Err.Error(), n-2))
	case r.Webroot == "":
		return fg(cMute).Render("-")
	case !r.rootOK:
		return fg(cAmber).Render("⚠ " + trunc(r.Webroot, n-2))
	}
	return fg(cMute).Render(trunc(r.Webroot, n))
}

func (a *App) sitesLines(w int) []string {
	if !a.rowsReady {
		return []string{"", fg(cMute).Render("  loading…")}
	}
	if a.rowsErr != nil {
		return []string{"", fg(cRed).Render("  " + a.rowsErr.Error())}
	}
	const fixed = 2 + 2 + 10 + 11 + 14 + 4
	flex := max(20, w-fixed)
	cd, cw := flex/2, flex-flex/2
	l := []string{fg(cMute).Bold(true).Render(fmt.Sprintf("  %-2s%-*s %-10s %-11s %-14s %s", "", cd, "DOMAIN", "STATE", "TYPE", "CERT", "WEBROOT"))}
	for i, r := range a.rows {
		state, dom := fg(cGreen).Render(pad("● enabled", 10)), fg(cText).Bold(true)
		cert := fg(cMute).Render("-")
		if !r.Enabled {
			state, dom = fg(cMute).Render(pad("○ disabled", 10)), fg(cMute)
		} else if r.CertName != "" {
			cert = fg(cMute).Render("? n/a")
			if r.certErr == nil {
				cert = daysBar(r.days)
			}
		}
		line := a.mark(i, a.siteCur) + statIcon(a, "site:"+r.Domain) + dom.Render(pad(trunc(r.Domain, cd), cd)) + " " + state + " " + pad(typeCell(r.Type, a.nerd), 11) + " " + pad(cert, 14) + " " + webrootCell(r, cw)
		l = append(l, a.selRow(line, i, a.siteCur, w))
	}
	if len(a.rows) == 0 {
		return l
	}
	r := a.rows[a.siteCur]
	l = append(l, "", fg(cDim).Render(strings.Repeat("─", w)), fg(cAccent).Bold(true).Render(" "+r.Domain), "")
	l = append(l, kv(" Names", strings.Join(r.Names, "  "), 14), kv(" Config file", r.File, 14), kv(" Type", r.Type, 14), kv(" Webroot", orDash(r.Webroot), 14))
	if st := a.status["site:"+r.Domain]; st.kind != statNone {
		l = append(l, kv(" Last action", statText(a, st, w), 14))
	}
	if r.CertName != "" {
		l = append(l, kv(" Certificate", fmt.Sprintf("%s (%dd left)", r.CertName, r.days), 14))
	}
	return append(l, a.siteDBLine(r.Domain))
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// ---- Certificates ------------------------------------------------------------------------

func (a *App) certsLines(w int) []string {
	if !a.certsReady {
		return []string{"", fg(cMute).Render("  loading…")}
	}
	if a.certsErr != nil {
		return []string{"", fg(cRed).Render("  certbot certificates: " + a.certsErr.Error())}
	}
	const fixed = 2 + 2 + 12 + 8 + 14 + 5
	flex := max(20, w-fixed)
	cn, cd := flex*2/5, flex-flex*2/5
	l := []string{fg(cMute).Bold(true).Render(fmt.Sprintf("  %-2s%-*s %-12s %-8s %-14s %s", "", cn, "NAME", "EXPIRES", "KEY", "LEFT", "DOMAINS"))}
	for i, c := range a.certs {
		icon := "  "
		switch st := a.status[c.Name]; st.kind {
		case statRunning:
			icon = fg(cAccent).Render(a.spinner()) + " "
		case statOK:
			icon = fg(cGreen).Render("✔") + " "
		case statFail:
			icon = fg(cRed).Render("✖") + " "
		}
		left := daysBar(c.Days)
		if !c.Valid {
			left = fg(cRed).Render("expired")
		}
		line := a.mark(i, a.certCur) + icon + fg(cText).Bold(true).Render(pad(trunc(c.Name, cn), cn)) + " " + fg(cMute).Render(pad(c.Expiry, 12)) + " " +
			fg(cMute).Render(pad(c.KeyType, 8)) + " " + pad(left, 14) + " " + fg(cMute).Render(trunc(strings.Join(c.Domains, " "), cd))
		l = append(l, a.selRow(line, i, a.certCur, w))
	}
	if len(a.certs) == 0 {
		return append(l, "", "  No certificates found.")
	}
	c := a.certs[a.certCur]
	l = append(l, "", fg(cDim).Render(strings.Repeat("─", w)), fg(cAccent).Bold(true).Render(" "+c.Name), "")
	l = append(l, kv(" Domains", strings.Join(c.Domains, "  "), 14), kv(" Expires", fmt.Sprintf("%s (%dd)", c.Expiry, c.Days), 14), kv(" Key type", c.KeyType, 14))
	switch st := a.status[c.Name]; st.kind {
	case statRunning:
		l = append(l, kv(" Last action", fg(cAccent).Render(a.spinner()+" Renewing… (o to watch)"), 14))
	case statOK:
		l = append(l, kv(" Last action", fg(cGreen).Render("✔ "+st.msg), 14))
	case statFail:
		l = append(l, kv(" Last action", fg(cRed).Render("✖ Failed: "+trunc(st.msg, max(10, w-20))+"  (o for output)"), 14))
	}
	return l
}

func statIcon(a *App, key string) string {
	switch a.status[key].kind {
	case statRunning:
		return fg(cAccent).Render(a.spinner()) + " "
	case statOK:
		return fg(cGreen).Render("✔") + " "
	case statFail:
		return fg(cRed).Render("✖") + " "
	}
	return "  "
}

func statText(a *App, st rowStat, w int) string {
	switch st.kind {
	case statRunning:
		return fg(cAccent).Render(a.spinner() + " Working… (o to watch)")
	case statOK:
		return fg(cGreen).Render("✔ " + st.msg)
	}
	return fg(cRed).Render("✖ Failed: " + trunc(st.msg, max(10, w-20)) + "  (o for output)")
}

// siteIssues lists what is wrong with an enabled site (most severe first) and how bad the worst of it is:
// 2 = red (error, a certificate near or past its end), 1 = amber, 0 = fine.
func siteIssues(r row) (level int, msgs []string) {
	add := func(lv int, m string) {
		level = max(level, lv)
		msgs = append(msgs, m)
	}
	if r.Err != nil {
		add(2, r.Err.Error())
	}
	if r.Enabled && r.CertName != "" {
		switch {
		case r.certErr != nil:
			add(2, "certificate check failed")
		case r.days < 0:
			add(2, "certificate expired")
		case r.days < 14:
			add(2, "certificate about to expire")
		case r.days < 30:
			add(1, "certificate renewal is due")
		}
	}
	if r.Enabled && r.Webroot != "" && !r.rootOK {
		add(1, "webroot missing")
	}
	return
}

// siteStatusList is one row per site: a check, exclamation or cross, the name and the certificate bar; a site with a problem
// gets its message on a line of its own below. Sites with problems come first, disabled ones last (dim, no message).
func (a *App) siteStatusList(w int) []string {
	rows := append([]row(nil), a.rows...)
	sev := func(r row) int {
		if !r.Enabled {
			return -1
		}
		lv, _ := siteIssues(r)
		return lv
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if si, sj := sev(rows[i]), sev(rows[j]); si != sj {
			return si > sj
		}
		return rows[i].days < rows[j].days
	})
	const certW = 10
	nameW := max(10, w-2-1-certW)
	l := []string{fg(cMute).Bold(true).Render("  " + pad("SITE", nameW) + " " + pad("CERT", certW))}
	for _, r := range rows {
		lv, msgs := siteIssues(r)
		mark, col := fg(cGreen).Render("✔"), cGreen
		switch {
		case !r.Enabled:
			mark = fg(cMute).Render("○")
		case lv == 2:
			mark, col = fg(cRed).Render("✖"), cRed
		case lv == 1:
			mark, col = fg(cAmber).Render("⚠"), cAmber
		}
		name, cert := fg(cText), fg(cMute).Render("-")
		if !r.Enabled {
			name, cert = fg(cMute), ""
		} else if r.CertName != "" && r.certErr == nil {
			cert = daysBar(r.days)
		}
		l = append(l, mark+" "+name.Render(pad(trunc(r.Domain, nameW), nameW))+" "+pad(cert, certW))
		if r.Enabled && len(msgs) > 0 {
			l = append(l, "  "+fg(col).Render(trunc(strings.Join(msgs, " · "), w-2)))
		}
	}
	return l
}

// recordingFor says how long the sampler has been recording, from its oldest kept sample ("" when unknown).
// Older samples are pruned after sample.Keep days, so past that it can only say "30+ days".
func recordingFor(first, now time.Time) string {
	if first.IsZero() {
		return ""
	}
	d := now.Sub(first)
	switch {
	case d >= sample.Keep*24*time.Hour-time.Hour: // the oldest file has started being pruned
		return fmt.Sprintf(" · recording %d+ days", sample.Keep)
	case d >= 48*time.Hour:
		return fmt.Sprintf(" · recording %d days", int(d.Hours()/24))
	case d >= 2*time.Hour:
		return fmt.Sprintf(" · recording %d h", int(d.Hours()))
	}
	return " · recording since " + first.Format("15:04")
}
