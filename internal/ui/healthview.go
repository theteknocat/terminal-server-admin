package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tsa/internal/sample"
)

// The health view: the Health card's big sibling. Wide, tall braille graphs of the recorded samples over a window that
// zooms (1 h to 30 d), a cursor that reads the values off every graph, and the notable events of the window.

type hWin struct {
	label string
	d     time.Duration
}

var hWins = []hWin{{"1 h", time.Hour}, {"6 h", 6 * time.Hour}, {"24 h", 24 * time.Hour}, {"7 d", 7 * 24 * time.Hour}, {"30 d", 30 * 24 * time.Hour}}

type healthView struct {
	win       int
	rows      []sample.Row
	since, to time.Time
	at        time.Time // the cursor
	snaps     []sample.Snap
	sar       []sample.SarPoint // sysstat: I/O wait, CPU steal, swap activity
	sarOK     bool              // sysstat is installed and has data
	ev        []sample.Event    // notable events of the window, newest first
}

type hSeries struct {
	label string
	col   lipgloss.Color
	pick  func(sample.Row) (float64, bool)
	sar   func(sample.SarPoint) float64 // set instead of pick for the series that come from sysstat
	agg   func(a, b float64) float64
	top   float64 // 0 = the largest value shown
	val   func(v float64) string
}

func (a *App) openHealth() tea.Cmd {
	if a.src.Samples == nil {
		return nil
	}
	a.hv = &healthView{win: 2}
	a.hv.load(a, true)
	if len(a.hv.ev) > 0 { // land on the newest thing that happened, not on an empty "now"
		a.hv.at = a.hv.ev[0].At
	}
	return nil
}

// load reads the window ending now. ponytail: synchronous, 30 d is ~43k small rows (tens of ms); move to a Cmd if it ever hurts.
func (hv *healthView) load(a *App, toEnd bool) {
	hv.to = time.Now()
	hv.since = hv.to.Add(-hWins[hv.win].d)
	hv.rows = a.src.Samples(hv.since)
	hv.snaps = nil
	if a.src.Snapshots != nil {
		hv.snaps = a.src.Snapshots(hv.since)
	}
	hv.sar, hv.sarOK = nil, false
	if a.src.Sar != nil {
		hv.sarOK = a.src.SarOK()
		hv.sar = a.src.Sar(hv.since, hv.to)
	}
	hv.ev = append(sample.Notable(hv.rows, a.histMax, a.metrics.CPUs), sample.SarNotable(hv.sar)...)
	sort.Slice(hv.ev, func(i, j int) bool { return hv.ev[i].At.After(hv.ev[j].At) })
	if toEnd || hv.at.Before(hv.since) || hv.at.After(hv.to) {
		hv.at = hv.to
	}
}

func (a *App) hSeries() []hSeries { return a.hSeriesFor(a.hv) }

// hSeriesFor lists the graphs the readings of hv hold: the web and server series from the samples, the kernel ones from
// sysstat, the database ones when MariaDB answered.
func (a *App) hSeriesFor(hv *healthView) []hSeries {
	sum := func(x, y float64) float64 { return x + y }
	f := func(format string) func(float64) string {
		return func(v float64) string { return fmt.Sprintf(format, v) }
	}
	all := func(g func(sample.Row) float64) func(sample.Row) (float64, bool) {
		return func(r sample.Row) (float64, bool) { return g(r), true }
	}
	workers := f("%.0f")
	if a.histMax > 0 {
		workers = func(v float64) string { return fmt.Sprintf("%.0f/%d", v, a.histMax) }
	}
	var s []hSeries
	if len(hv.rows) > 0 {
		s = append(s,
			hSeries{label: "Requests", col: cAccent, pick: all(func(r sample.Row) float64 { return float64(r.Reqs) }), agg: sum, val: f("%.0f")},
			hSeries{label: "5xx", col: cRed, pick: all(func(r sample.Row) float64 { return float64(r.E5xx) }), agg: sum, val: f("%.0f")})
		for _, r := range hv.rows {
			if r.Slow > 0 { // timings are in the log: a graph of slow requests
				s = append(s, hSeries{label: "Slow", col: cAmber, pick: all(func(r sample.Row) float64 { return float64(r.Slow) }), agg: sum, val: f("%.0f")})
				break
			}
		}
		s = append(s,
			hSeries{label: "Workers", col: cAccent, pick: all(func(r sample.Row) float64 { return float64(r.FPM) }), agg: math.Max, top: float64(a.histMax), val: workers},
			hSeries{label: "Mem free", col: cAccent, pick: all(func(r sample.Row) float64 { return float64(r.Mem) }), agg: math.Min, val: f("%.0f MB")},
			hSeries{label: "Swap", col: cAccent, pick: all(func(r sample.Row) float64 { return float64(r.Swap) }), agg: math.Max, val: f("%.0f MB")},
			hSeries{label: "Load", col: cAccent, pick: all(func(r sample.Row) float64 { return r.Load }), agg: math.Max, val: f("%.2f")})
	}
	if len(hv.sar) > 0 { // from sysstat: what the kernel saw
		s = append(s,
			hSeries{label: "I/O wait", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.IOWait }, agg: math.Max, val: f("%.1f %%")},
			hSeries{label: "CPU steal", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.Steal }, agg: math.Max, val: f("%.1f %%")},
			hSeries{label: "Swap I/O", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.Swap }, agg: math.Max, val: f("%.0f pg/s")})
	}
	for _, r := range hv.rows {
		if r.DB != 0 {
			db := func(g func(sample.Row) float64) func(sample.Row) (float64, bool) {
				return func(r sample.Row) (float64, bool) { return g(r), r.DB == 1 }
			}
			return append(s,
				hSeries{label: "DB threads", col: cAccent, pick: db(func(r sample.Row) float64 { return float64(r.DBRun) }), agg: math.Max, val: f("%.0f running")},
				hSeries{label: "DB locks", col: cAmber, pick: db(func(r sample.Row) float64 { return float64(r.DBLck) }), agg: math.Max, val: f("%.0f waiting")})
		}
	}
	return s
}

// buckets sorts the rows into nb equal slices of the window; has[k] says the slice saw any row.
func (hv *healthView) buckets(s hSeries, nb int) (vals []float64, has []bool) {
	vals, has = make([]float64, nb), make([]bool, nb)
	span := float64(hv.to.Sub(hv.since))
	ts, vs := hv.pairs(s)
	for i, t := range ts {
		v := vs[i]
		k := int(float64(time.Unix(t, 0).Sub(hv.since)) / span * float64(nb))
		if k < 0 || k >= nb {
			continue
		}
		if !has[k] {
			vals[k], has[k] = v, true
		} else {
			vals[k] = s.agg(vals[k], v)
		}
	}
	return
}

// pairs is a series' readings in the window: when, and what.
func (hv *healthView) pairs(s hSeries) (ts []int64, vs []float64) {
	if s.sar != nil {
		for _, p := range hv.sar {
			ts, vs = append(ts, p.T), append(vs, s.sar(p))
		}
		return
	}
	for _, r := range hv.rows {
		if v, ok := s.pick(r); ok {
			ts, vs = append(ts, r.T), append(vs, v)
		}
	}
	return
}

// bigSpark draws a graph h text rows tall and one cell per two buckets (braille: 4 dot levels per row).
// A bucket with data always shows at least its bottom dot; a bucket without shows nothing. The cell at cur is highlighted.
func bigSpark(vals []float64, has []bool, top float64, cells, h, cur int, col lipgloss.Color) []string {
	left, right := [4]rune{0x40, 0x04, 0x02, 0x01}, [4]rune{0x80, 0x20, 0x10, 0x08}
	level := func(k int) int {
		if k >= len(vals) || !has[k] {
			return 0
		}
		return max(1, min(4*h, int(math.Round(vals[k]/top*float64(4*h)))))
	}
	out := make([]string, h)
	for t := 0; t < h; t++ {
		base := 4 * (h - 1 - t) // dot levels below this text row
		var b strings.Builder
		for c := 0; c < cells; c++ {
			r := rune(0x2800)
			for side, k := range []int{2 * c, 2*c + 1} {
				for d := 0; d < min(4, max(0, level(k)-base)); d++ {
					if side == 0 {
						r |= left[d]
					} else {
						r |= right[d]
					}
				}
			}
			ch := string(r)
			if r == 0x2800 {
				ch = " "
			}
			if c == cur {
				b.WriteString(fg(cAmber).Bold(true).Render(ch))
			} else {
				b.WriteString(fg(col).Render(ch))
			}
		}
		out[t] = b.String()
	}
	return out
}

func (hv *healthView) cell(t time.Time, cells int) int {
	c := int(float64(t.Sub(hv.since)) / float64(hv.to.Sub(hv.since)) * float64(cells))
	return min(cells-1, max(0, c))
}

func (hv *healthView) stamp(t time.Time) string {
	switch {
	case hWins[hv.win].d <= 24*time.Hour:
		return t.Format("15:04")
	case hWins[hv.win].d <= 7*24*time.Hour:
		return t.Format("Jan 2 15:04")
	}
	return t.Format("Jan 2")
}

func (a *App) healthViewRender() string {
	hv := a.hv
	ow, oh := a.w-8, a.h-chrome
	iw := ow - 4
	lw, vw := 11, 13
	cells := max(10, iw-lw-vw-1)
	inner := oh - 2
	cur := hv.cell(hv.at, cells)
	cellDur := hv.to.Sub(hv.since) / time.Duration(cells)
	c0 := hv.since.Add(cellDur * time.Duration(cur))
	ev := hv.ev

	var lines []string
	sel := fg(cMute).Render("Window  ")
	for i, w := range hWins {
		if i == hv.win {
			sel += fg(cAccent).Bold(true).Render("[" + w.label + "]")
		} else {
			sel += fg(cMute).Render(" " + w.label + " ")
		}
		sel += " "
	}
	lines = append(lines, sel+fg(cMute).Render(fmt.Sprintf("  %s → %s", hv.stamp(hv.since), hv.stamp(hv.to))))

	if len(hv.rows) == 0 && len(hv.sar) == 0 {
		lines = append(lines, "", fg(cMute).Render("No samples in this window. The sampler records once a minute (tsa --install-sample)."))
	} else {
		series := a.hSeries()
		evRows := min(6, max(2, len(ev)+1))
		note := 0
		if !hv.sarOK && a.src.Sar != nil {
			note = 1
		}
		avail := inner - 1 - 4 - evRows - 1 - note // window line, marker + axis + info + events header, events, footer, the sysstat note
		per := max(1, min(4, avail/len(series)))
		if avail < len(series) {
			series = series[:max(1, avail)]
		}
		for _, s := range series {
			vals, has := hv.buckets(s, 2*cells)
			top := s.top
			if top <= 0 {
				for _, v := range vals {
					top = math.Max(top, v)
				}
			}
			top = math.Max(top, 1e-9)
			gr := bigSpark(vals, has, top, cells, per, cur, s.col)
			// the value under the cursor: the cell's two buckets together
			val := fg(cMute).Render("–")
			i0, i1 := 2*cur, 2*cur+1
			switch {
			case has[i0] && has[i1]:
				val = fg(cText).Render(s.val(s.agg(vals[i0], vals[i1])))
			case has[i0]:
				val = fg(cText).Render(s.val(vals[i0]))
			case has[i1]:
				val = fg(cText).Render(s.val(vals[i1]))
			}
			for t, g := range gr {
				label := ""
				if t == 0 {
					label = s.label
				}
				v := ""
				if t == 0 {
					v = " " + val
				}
				lines = append(lines, fg(cMute).Render(pad(label, lw))+g+v)
			}
		}
		// cursor marker and time axis
		mk := make([]string, cells)
		for i := range mk {
			mk[i] = " "
		}
		for _, s := range hv.snaps {
			mk[hv.cell(s.T, cells)] = fg(cCyan).Render("◆")
		}
		mk[cur] = fg(cAmber).Render("▲")
		lines = append(lines, strings.Repeat(" ", lw)+strings.Join(mk, ""))
		lines = append(lines, strings.Repeat(" ", lw)+fg(cMute).Render(hv.axis(cells)))
		info := fg(cAmber).Render(hv.stamp(c0)+" – "+hv.stamp(c0.Add(cellDur))) + "  "
		for _, e := range ev {
			if !e.At.After(c0.Add(cellDur)) && e.At.Add(e.Dur).After(c0) {
				info += fg(cMute).Render("▶ " + e.Text)
				break
			}
		}
		if s := hv.snapNear(hv.at, 2*cellDur); s != nil {
			info += "  " + fg(cCyan).Render("◆ snapshot (s opens it): "+s.Why)
		}
		lines = append(lines, strings.Repeat(" ", lw)+info)
		if note > 0 {
			lines = append(lines, fg(cMute).Render("sysstat isn't installed: disk I/O wait, CPU steal and swap activity need it (dnf install sysstat, then enable sysstat-collect.timer)."))
		}
		if len(ev) == 0 {
			lines = append(lines, "", fg(cGreen).Render("✔ ")+"Nothing unusual in this window")
		} else {
			lines = append(lines, fg(cMute).Render("Events (e/E jump)"))
			for i, e := range ev {
				if i == evRows-1 && len(ev) > evRows {
					lines = append(lines, fg(cMute).Render(fmt.Sprintf("  … and %d more", len(ev)-i)))
					break
				}
				mark, col := "⚠ ", cAmber
				if !e.Warn {
					mark, col = "ℹ ", cMute
				}
				snap := ""
				if hv.snapFor(e) != nil {
					snap = " " + fg(cCyan).Render("◆")
				}
				lines = append(lines, fg(col).Render(mark)+fg(cMute).Render(hv.stamp(e.At))+" "+e.Text+snap)
			}
		}
	}
	for len(lines) < inner-1 {
		lines = append(lines, "")
	}
	hints := hs("1:←/→ move", "2:alt+←/→ ×10", "1:+/- zoom", "2:e/E events", "2:s snapshot", "3:home/end")
	lines = append(lines[:min(len(lines), inner-1)], footerRow(iw, hints, buttonRow([]string{"Text", "Close"}, nil, 1, nil, nil)))
	for i, l := range lines {
		lines[i] = fitW(l, iw)
	}
	return frame("Health · "+a.host, lines, ow, oh, cAccent, cAccent)
}

// snapNear is the snapshot closest to t, within the given distance.
func (hv *healthView) snapNear(t time.Time, within time.Duration) *sample.Snap {
	var best *sample.Snap
	for i := range hv.snaps {
		d := hv.snaps[i].T.Sub(t).Abs()
		if d <= within && (best == nil || d < best.T.Sub(t).Abs()) {
			best = &hv.snaps[i]
		}
	}
	return best
}

// snapFor is the snapshot taken for an event: one that falls within the event, give or take two minutes.
func (hv *healthView) snapFor(e sample.Event) *sample.Snap {
	for i := range hv.snaps {
		if t := hv.snaps[i].T; !t.Before(e.At.Add(-2*time.Minute)) && !t.After(e.At.Add(e.Dur+2*time.Minute)) {
			return &hv.snaps[i]
		}
	}
	return nil
}

// axis labels the time scale under the graphs: start, end and evenly between.
func (hv *healthView) axis(cells int) string {
	n := 5
	if cells < 70 {
		n = 3
	}
	b := []rune(strings.Repeat(" ", cells))
	for i := 0; i < n; i++ {
		lbl := []rune(hv.stamp(hv.since.Add(hv.to.Sub(hv.since) * time.Duration(i) / time.Duration(n-1))))
		pos := i * (cells - len(lbl)) / (n - 1)
		copy(b[pos:], lbl)
	}
	return string(b)
}

func (a *App) healthKey(k string) tea.Cmd {
	hv := a.hv
	step := hv.to.Sub(hv.since) / time.Duration(max(10, a.w-8-4-11-13-1)) // one cell, as drawn
	move := func(d time.Duration) {
		hv.at = hv.at.Add(d)
		hv.at = time.Unix(min(hv.to.Unix(), max(hv.since.Unix(), hv.at.Unix())), 0)
	}
	jump := func(next bool) {
		ev := hv.ev
		var best *sample.Event
		for i := range ev {
			e := &ev[i]
			if next && e.At.After(hv.at.Add(step/2)) && (best == nil || e.At.Before(best.At)) ||
				!next && e.At.Before(hv.at.Add(-step/2)) && (best == nil || e.At.After(best.At)) {
				best = e
			}
		}
		if best == nil {
			a.note("No more events that way in this window")
			return
		}
		hv.at = best.At
	}
	switch k {
	case "esc", "q", "enter", "c":
		a.hv = nil
	case "left", "h":
		move(-step)
	case "right", "l":
		move(step)
	case "alt+left", "pgup":
		move(-10 * step)
	case "alt+right", "pgdown":
		move(10 * step)
	case "home", "g":
		hv.at = hv.since
	case "end", "G":
		hv.at = hv.to
	case "+", "=", "i":
		if hv.win > 0 {
			hv.win--
			hv.load(a, false)
		}
	case "-", "_", "o":
		if hv.win < len(hWins)-1 {
			hv.win++
			hv.load(a, false)
		}
	case "e":
		jump(true)
	case "E":
		jump(false)
	case "s":
		if sn := hv.snapNear(hv.at, max(2*step, 5*time.Minute)); sn != nil {
			a.pager = &pager{title: "Snapshot · " + sn.T.Format("Jan 2 15:04:05"), lines: a.src.ReadSnapshot(sn.Path)}
		} else {
			a.note("No snapshot near the cursor (◆ marks where they are)")
		}
	case "t":
		a.pager = &pager{title: "Health · " + hWins[hv.win].label + " · plain text", lines: a.healthText()}
	}
	return nil
}

// healthText is the window as plain text, to read or to select and hand to someone else.
func (a *App) healthText() []string {
	hv := a.hv
	l := []string{fmt.Sprintf("Server health on %s, %s to %s (%s window, one sample a minute)", a.host,
		hv.since.Format("2006-01-02 15:04"), hv.to.Format("2006-01-02 15:04"), hWins[hv.win].label), ""}
	if len(hv.rows) == 0 && len(hv.sar) == 0 {
		return append(l, "No samples in this window.")
	}
	l = append(l, "Summary")
	for _, s := range a.hSeries() {
		var lo, hi, tot, n float64
		lo = math.MaxFloat64
		var hiAt time.Time
		ts, vs := hv.pairs(s)
		for i, v := range vs {
			if v > hi {
				hi, hiAt = v, time.Unix(ts[i], 0)
			}
			lo = math.Min(lo, v)
			tot, n = tot+v, n+1
		}
		if n == 0 {
			continue
		}
		l = append(l, fmt.Sprintf("  %-10s low %s, average %s, peak %s at %s", s.label, s.val(lo), s.val(tot/n), s.val(hi), hiAt.Format("Jan 2 15:04")))
	}
	l = append(l, "", "Events")
	ev := hv.ev
	if len(ev) == 0 {
		l = append(l, "  none")
	}
	for _, e := range ev {
		note := ""
		if hv.snapFor(e) != nil {
			note = "  (snapshot below)"
		}
		l = append(l, fmt.Sprintf("  %s  %s%s", e.At.Format("Jan 2 15:04"), e.Text, note))
	}
	for i := len(hv.snaps) - 1; i >= 0 && i >= len(hv.snaps)-3; i-- { // the latest three, in full
		l = append(l, "", "---- snapshot "+hv.snaps[i].T.Format("Jan 2 15:04:05")+" ----")
		l = append(l, a.src.ReadSnapshot(hv.snaps[i].Path)...)
	}
	return l
}
