package ui

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tsa/internal/logs"
	"tsa/internal/sample"
)

// The health view: the Health card's big sibling. Wide, tall braille graphs of the recorded samples over a window that
// zooms (6 h to 30 d) and scrolls back through the recorded history, a cursor that reads the values off every graph, the
// notable events of the window, and Enter for the log lines (5xx, errors, slow requests) at the cursor.

type hWin struct {
	label string
	d     time.Duration
}

var hWins = []hWin{{"6 h", 6 * time.Hour}, {"12 h", 12 * time.Hour}, {"24 h", 24 * time.Hour}, {"7 d", 7 * 24 * time.Hour}, {"30 d", 30 * 24 * time.Hour}}

type healthView struct {
	loading   bool // the history is still being read for the first time
	fetching  bool // a read is under way (first or refresh)
	win       int
	rows      []sample.Row
	since, to time.Time
	at        time.Time // the cursor
	snaps     []sample.Snap
	sar       []sample.SarPoint  // sysstat: I/O wait, CPU steal, swap activity
	sarOK     bool               // sysstat is installed and has data
	ev        []sample.Event     // notable events of the window, newest first
	end       time.Time          // where a scrolled-back window ends; zero = live (ends now and follows the clock)
	oldest    time.Time          // the first recorded sample: scrolling back stops there
	axisRow   int                // line (inside the frame) of the cursor marker row; it, the axis and the info row pan on the wheel
	all       []sample.Row       // every recorded row (30 d at most), oldest first; rows is the window's slice of it
	sarAll    []sample.SarPoint  // every sysstat point kept, for the graph scales
	tops      map[string]float64 // graph scales over the whole history, per series label
	topsKey   string             // what tops was computed for (window size, buckets, data); a change recomputes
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
	a.hv = &healthView{win: 2, oldest: time.Now(), loading: true}
	return a.hv.fetch(a.src)
}

// healthData is one read of the history, made off the UI thread: sadf alone takes seconds over a month of files.
type healthData struct {
	hv    *healthView // the view that asked: a closed or reopened one ignores it
	rows  []sample.Row
	sar   []sample.SarPoint // every sysstat point kept
	sarOK bool
}

// fetch reads the rows recorded since the last read and the sysstat history (day files are cached by mtime, so a refresh
// only rereads today's).
// ponytail: the whole history (~43k small rows, a few MB) is held, so zooming and scrolling never touch the files; read
// per window if memory ever matters more than key-repeat speed
func (hv *healthView) fetch(src Source) tea.Cmd {
	if hv.fetching {
		return nil
	}
	hv.fetching = true
	month := time.Now().Add(-31 * 24 * time.Hour)
	from := month
	if n := len(hv.all); n > 0 {
		from = time.Unix(hv.all[n-1].T+1, 0)
	}
	return func() tea.Msg {
		d := healthData{hv: hv, rows: src.Samples(from)}
		if src.Sar != nil {
			d.sarOK, d.sar = src.SarOK(), src.Sar(month, time.Now())
		}
		return d
	}
}

// onHealthData takes a read into the open view and recuts its window.
func (a *App) onHealthData(d healthData) {
	hv := a.hv
	if hv == nil || hv != d.hv {
		return
	}
	first := hv.loading
	hv.loading, hv.fetching = false, false
	hv.all = append(hv.all, d.rows...)
	hv.sarAll, hv.sarOK = d.sar, d.sarOK
	if first && len(hv.all) > 0 {
		hv.oldest = time.Unix(hv.all[0].T, 0)
	}
	hv.load(a, first)
	if first && len(hv.ev) > 0 { // land on the newest thing that happened, not on an empty "now"
		hv.at = hv.ev[0].At
	}
}

// scaleTop is a series' largest bucket over the whole history, at the window's bucket width, so a graph keeps its scale
// while scrolling. It changes on zoom (wider buckets hold bigger sums).
// ponytail: buckets are phased from the window start only when recomputed, so a sum can rarely beat it by a little;
// the caller takes the window's own max too.
func (hv *healthView) scaleTop(s hSeries, nb int) float64 {
	key := fmt.Sprint(hv.win, nb, len(hv.all), len(hv.sarAll))
	if key != hv.topsKey {
		hv.tops, hv.topsKey = map[string]float64{}, key
	}
	if t, ok := hv.tops[s.label]; ok {
		return t
	}
	width := int64(hWins[hv.win].d/time.Second) / int64(nb)
	width = max(width, 1)
	base := hv.since.Unix()
	top, cur, has := 0.0, 0.0, false
	var k int64
	add := func(t int64, v float64) {
		b := (t - base) / width
		if t < base {
			b = (t - base - width + 1) / width // floor for times before the window
		}
		if has && b == k {
			cur = s.agg(cur, v)
			return
		}
		if has {
			top = math.Max(top, cur)
		}
		k, cur, has = b, v, true
	}
	if s.sar != nil {
		for _, p := range hv.sarAll {
			add(p.T, s.sar(p))
		}
	} else {
		for _, r := range hv.all {
			if v, ok := s.pick(r); ok {
				add(r.T, v)
			}
		}
	}
	if has {
		top = math.Max(top, cur)
	}
	hv.tops[s.label] = top
	return top
}

// load cuts the window (ending now when live) out of the history and reads its snapshots.
func (hv *healthView) load(a *App, toEnd bool) {
	hv.to = time.Now()
	if !hv.end.IsZero() {
		hv.to = hv.end
	}
	hv.since = hv.to.Add(-hWins[hv.win].d)
	i := sort.Search(len(hv.all), func(i int) bool { return hv.all[i].T >= hv.since.Unix() })
	j := sort.Search(len(hv.all), func(j int) bool { return hv.all[j].T > hv.to.Unix() })
	hv.rows = hv.all[i:max(i, j)]
	hv.snaps = nil
	if a.src.Snapshots != nil {
		hv.snaps = a.src.Snapshots(hv.since)
	}
	k := sort.Search(len(hv.sarAll), func(k int) bool { return hv.sarAll[k].T >= hv.since.Unix() })
	l := sort.Search(len(hv.sarAll), func(l int) bool { return hv.sarAll[l].T > hv.to.Unix() })
	hv.sar = hv.sarAll[k:max(k, l)]
	hv.ev = append(sample.Notable(hv.rows, a.histMax, a.metrics.CPUs), sample.SarNotable(hv.sar)...)
	sort.Slice(hv.ev, func(i, j int) bool { return hv.ev[i].At.After(hv.ev[j].At) })
	if toEnd || hv.at.Before(hv.since) || hv.at.After(hv.to) {
		hv.at = hv.to
	}
}

func (hv *healthView) live() bool { return hv.end.IsZero() }

// setEnd moves the window to end at t: never before the first sample's window, and live again once it reaches now.
func (hv *healthView) setEnd(t time.Time) {
	now := time.Now()
	if lo := hv.oldest.Add(hWins[hv.win].d); t.Before(lo) {
		t = lo
	}
	if t.Before(now) {
		hv.end = t
	} else {
		hv.end = time.Time{}
	}
}

// cells is how many columns the graphs get at the current screen width (as healthViewRender draws them).
func (a *App) hCells() int { return max(10, a.w-8-4-11-13-1) }

// span is the stretch of time Enter reads the logs for: the cursor's cell, widened to an event that covers it.
func (hv *healthView) span(cells int) (from, to time.Time) {
	cellDur := hv.to.Sub(hv.since) / time.Duration(cells)
	from = hv.since.Add(cellDur * time.Duration(hv.cell(hv.at, cells)))
	to = from.Add(cellDur)
	for _, e := range hv.ev {
		if e.Warn && !e.At.After(to) && e.At.Add(e.Dur).After(from) && e.Dur <= 3*time.Hour {
			from, to = minT(from, e.At), maxT(to, e.At.Add(e.Dur))
			break
		}
	}
	return from, to
}

func minT(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxT(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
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
	// which graphs to show is decided by the whole history (the view) so their heights don't jump while scrolling
	hist := hv.all
	if len(hist) == 0 {
		hist = hv.rows
	}
	var s []hSeries
	if len(hist) > 0 {
		s = append(s,
			hSeries{label: "Requests", col: cAccent, pick: all(func(r sample.Row) float64 { return float64(r.Reqs) }), agg: sum, val: f("%.0f")},
			hSeries{label: "5xx", col: cRed, pick: all(func(r sample.Row) float64 { return float64(r.E5xx) }), agg: sum, val: f("%.0f")})
		for _, r := range hist {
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
	if len(hv.sar) > 0 || hv.sarOK { // from sysstat: what the kernel saw
		s = append(s,
			hSeries{label: "I/O wait", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.IOWait }, agg: math.Max, val: f("%.1f %%")},
			hSeries{label: "CPU steal", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.Steal }, agg: math.Max, val: f("%.1f %%")},
			hSeries{label: "Swap I/O", col: cAccent, sar: func(p sample.SarPoint) float64 { return p.Swap }, agg: math.Max, val: f("%.0f pg/s")})
	}
	for _, r := range hist {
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
		// plain runes first, styled once per run: one Render per cell made wide screens lag when the cursor moved
		row := make([]string, cells)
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
			row[c] = string(r)
			if r == 0x2800 {
				row[c] = " "
			}
		}
		st := fg(col)
		if cur < 0 || cur >= cells {
			out[t] = st.Render(strings.Join(row, ""))
			continue
		}
		out[t] = st.Render(strings.Join(row[:cur], "")) + fg(cAmber).Bold(true).Render(row[cur]) + st.Render(strings.Join(row[cur+1:], ""))
	}
	return out
}

func (hv *healthView) cell(t time.Time, cells int) int {
	c := int(float64(t.Sub(hv.since)) / float64(hv.to.Sub(hv.since)) * float64(cells))
	return min(cells-1, max(0, c))
}

func (hv *healthView) stamp(t time.Time) string {
	switch {
	case hWins[hv.win].d <= 24*time.Hour && hv.live():
		return t.Format("15:04")
	case hWins[hv.win].d <= 24*time.Hour:
		return t.Format("Jan 2 15:04")
	case hWins[hv.win].d <= 7*24*time.Hour:
		return t.Format("Jan 2 15:04")
	}
	return t.Format("Jan 2")
}

func (a *App) healthViewRender() string {
	hv := a.hv
	hv.axisRow = -10 // no axis drawn (no samples)
	ow, oh := a.w-8, a.h-chrome
	iw := ow - 4
	lw := 11 // label column; the value column (13) is what hCells leaves over
	if hv.loading {
		lines := make([]string, oh-2)
		msg := fg(cAccent).Render(a.spinner()) + fg(cText).Render("  Loading the health history…")
		lines[len(lines)/2] = strings.Repeat(" ", max(0, (iw-lipgloss.Width(msg))/2)) + msg
		lines[len(lines)-1] = footerRow(iw, hs("1:esc close"), "")
		for i, l := range lines {
			lines[i] = fitW(l, iw)
		}
		return frame("Health · "+a.host, lines, ow, oh, cAccent, cAccent)
	}
	cells := a.hCells() // = iw-lw-vw-1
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
	if hv.live() { // the state first: on a narrow screen the range is what gets cut
		sel += " " + fg(cGreen).Render("● live")
	} else {
		sel += " " + fg(cAmber).Render("◼ ends "+strings.TrimSuffix(time.Since(hv.to).Round(time.Minute).String(), "0s")+" ago")
	}
	sel += fg(cMute).Render(fmt.Sprintf("  %s → %s", hv.stamp(hv.since), hv.stamp(hv.to)))
	lines = append(lines, sel)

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
				top = hv.scaleTop(s, 2*cells)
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
		hv.axisRow = len(lines)
		lines = append(lines, strings.Repeat(" ", lw)+strings.Join(mk, ""))
		// arrows where the window can still scroll: back while older samples exist, forward while not live
		back, fwd := "", ""
		if hv.since.After(hv.oldest.Add(time.Minute)) {
			back = "◀"
		}
		if !hv.live() {
			fwd = " ▶"
		}
		lines = append(lines, fg(cAccent).Render(pad("        "+back, lw))+fg(cMute).Render(hv.axis(cells))+fg(cAccent).Render(fwd))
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
	hints := hs("1:↵ logs here", "1:←/→ move/scroll", "1:+/- zoom", "2:e/E events", "2:alt+←/→ ×10", "2:s snapshot", "3:home start")
	if !hv.live() {
		hints = append(hints[:2], append(hs("1:end live"), hints[2:]...)...)
	}
	keys := buttonKeys(hvButtons)
	keys[0] = 0 // l is "right" here (as everywhere): the Logs button is Enter, for the mouse
	btns := buttonRowKeys(hvButtons, []string{"↵"}, keys, 2, nil, nil)
	shown := func(w int) int { // width of the hints that fit in one row of w
		if r := renderHints(hints, w, 1); len(r) > 0 {
			return lipgloss.Width(r[0])
		}
		return 0
	}
	if shown(max(0, iw-lipgloss.Width(btns)-3)) < shown(10000) {
		// too narrow for hints beside the buttons: two rows of their own, the buttons under them
		hr := renderHints(hints, max(50, iw-2), 2)
		lines = lines[:min(len(lines), inner-1-len(hr))]
		for _, h := range hr {
			lines = append(lines, "  "+h)
		}
		lines = append(lines, footerRow(iw, nil, btns))
	} else {
		lines = append(lines[:min(len(lines), inner-1)], footerRow(iw, hints, btns))
	}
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

var hvButtons = []string{"Logs", "Text", "Close"}

func (a *App) healthKey(k string) tea.Cmd {
	hv := a.hv
	if hv.loading { // nothing to move over yet: only closing works
		if k == "esc" || k == "q" || k == "c" {
			a.hv = nil
		}
		return nil
	}
	step := hv.to.Sub(hv.since) / time.Duration(a.hCells()) // one cell, as drawn
	// move steps the cursor; past either edge of the window it scrolls the window instead (back to the first sample,
	// forward to now, where the window turns live again)
	move := func(d time.Duration) {
		at := hv.at.Add(d)
		switch {
		case at.Before(hv.since) || (at.After(hv.to) && !hv.live()):
			edge := hv.since
			if at.After(hv.to) {
				edge = hv.to
			}
			hv.setEnd(hv.to.Add(at.Sub(edge))) // stops quietly at the first sample
			hv.load(a, false)
		}
		hv.at = time.Unix(min(hv.to.Unix(), max(hv.since.Unix(), at.Unix())), 0)
	}
	zoom := func(w int) {
		hv.win = w
		if !hv.live() { // keep the cursor's time in the middle
			hv.setEnd(hv.at.Add(hWins[w].d / 2))
		}
		hv.load(a, false)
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
	case "esc", "q", "c":
		a.hv = nil
	case "enter", "v":
		return a.healthLogs()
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
		hv.end = time.Time{}
		hv.load(a, true)
	case "+", "=", "i":
		if hv.win > 0 {
			zoom(hv.win - 1)
		}
	case "-", "_", "o":
		if hv.win < len(hWins)-1 {
			zoom(hv.win + 1)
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
		a.pager = &pager{title: "Health · " + hWins[hv.win].label + " · as text", lines: a.healthText(), raw: true}
	}
	return nil
}

// healthText is the window as text to read, or to select and hand to someone else: a summary table of every graph,
// the events, and the latest snapshots in full.
func (a *App) healthText() []string {
	hv := a.hv
	w := a.w - 12 // the pager's text width
	// ponytail: laid out for the width at opening; a resize keeps that layout until the view is opened again
	l := []string{
		fg(cText).Bold(true).Render("Server health on "+a.host) + fg(cMute).Render("  ·  ") +
			fg(cAmber).Render(hv.since.Format("2006-01-02 15:04")+" → "+hv.to.Format("2006-01-02 15:04")) +
			fg(cMute).Render(fmt.Sprintf("  ·  %s window, one sample a minute", hWins[hv.win].label))}
	l[0] = fitW(l[0], w)
	if len(hv.rows) == 0 && len(hv.sar) == 0 {
		return append(l, "", fg(cMute).Render("No samples in this window."))
	}
	const lw, cw = 11, 13
	sum := []string{fg(cMute).Render(pad("", lw) + pad("low", cw) + pad("average", cw) + pad("peak", cw) + "at")}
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
			sum = append(sum, fg(cMute).Render(pad(s.label, lw)+"no data"))
			continue
		}
		peak := fg(s.col).Bold(true).Render(pad(s.val(hi), cw))
		at := fg(cMute).Render(hiAt.Format("Jan 2 15:04"))
		if hi == 0 {
			peak, at = fg(cFaint).Render(pad(s.val(hi), cw)), ""
		}
		sum = append(sum, fg(cText).Render(pad(s.label, lw))+fg(cFaint).Render(pad(s.val(lo), cw)+pad(s.val(tot/n), cw))+peak+at)
	}
	ev := hv.ev
	var evs []string
	if len(ev) == 0 {
		evs = append(evs, fg(cGreen).Render("✔ ")+fg(cText).Render("Nothing unusual in this window"))
	}
	for _, e := range ev {
		mark := fg(cAmber).Render("⚠ ")
		text := fg(cText).Render(e.Text)
		if !e.Warn {
			mark, text = fg(cMute).Render("ℹ "), fg(cFaint).Render(e.Text)
		}
		note := ""
		if hv.snapFor(e) != nil {
			note = fg(cCyan).Render("  ◆")
		}
		evs = append(evs, mark+fg(cMute).Render(e.At.Format("Jan 2 15:04"))+"  "+text+note)
	}
	l = append(l, panes(w, 76, box{"Summary", sum}, box{fmt.Sprintf("Events · %d", len(ev)), evs})...)
	var snaps []box
	for i := len(hv.snaps) - 1; i >= 0 && i >= len(hv.snaps)-4; i-- { // the latest four, in full
		snaps = append(snaps, box{"◆ Snapshot " + hv.snaps[i].T.Format("Jan 2 15:04") + " · " + hv.snaps[i].Why, snapLines(a.src.ReadSnapshot(hv.snaps[i].Path))})
	}
	for i := 0; i < len(snaps); i += 2 {
		l = append(l, panes(w, 80, snaps[i:min(i+2, len(snaps))]...)...)
	}
	return l
}

// box is one titled pane of a text view.
type box struct {
	title string
	lines []string
}

// panes draws boxes side by side when each can be at least minW wide, else one under the other, as text lines.
func panes(w, minW int, bs ...box) []string {
	draw := func(bw int, b box, h int) string {
		return frame(ansi.Truncate(b.title, bw-6, "…"), b.lines, bw, max(h, len(b.lines)+2), cDim, cAccent) // a long title would widen the box (fitW would pad a short one over the rule)
	}
	if len(bs) < 2 || w < len(bs)*minW+len(bs)-1 {
		var out []string
		for _, b := range bs {
			out = append(out, strings.Split(draw(w, b, 0), "\n")...)
		}
		return out
	}
	bw, h := (w-len(bs)+1)/len(bs), 0
	for _, b := range bs {
		h = max(h, len(b.lines)+2)
	}
	var cols []string
	for i, b := range bs {
		cw := bw
		if i == len(bs)-1 {
			cw = w - (bw+1)*(len(bs)-1) // the last takes what rounding left
		}
		cols = append(cols, draw(cw, b, h))
		if i < len(bs)-1 {
			cols = append(cols, strings.TrimSuffix(strings.Repeat(" \n", h), "\n"))
		}
	}
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, cols...), "\n")
}

// snapLines colours a snapshot file: its "== section ==" titles stand out, the rest is quieter.
func snapLines(ls []string) []string {
	out := make([]string, 0, len(ls))
	for _, ln := range ls {
		t := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(t, "== ") && strings.HasSuffix(t, " =="):
			out = append(out, fg(cCyan).Render(strings.TrimSuffix(strings.TrimPrefix(t, "== "), " ==")))
		case strings.HasPrefix(t, "Why:") || strings.HasPrefix(t, "State:"):
			k, v, _ := strings.Cut(t, ":")
			out = append(out, fg(cMute).Render(k+":")+fg(cText).Render(v))
		default:
			out = append(out, fg(cFaint).Render(ln))
		}
	}
	return out
}

type healthLogsMsg struct {
	title string
	lines []string
}

// healthLogs reads what the web logs say about the cursor's stretch of time: server errors, error-log lines and slow
// requests across every site, tallied by request and then listed. Runs off the UI thread (the logs can be large).
func (a *App) healthLogs() tea.Cmd {
	if a.src.Logs == nil {
		return nil
	}
	from, to := a.hv.span(a.hCells())
	stamp := func(t time.Time) string { return t.Format("Jan 2 15:04") }
	title := "Logs · " + stamp(from) + " – " + to.Format("15:04")
	a.note("Reading the logs for " + stamp(from) + " – " + to.Format("15:04") + "…")
	feed, w := a.src.Logs, a.w-12 // the pager's text width
	return func() tea.Msg {
		es, complete := logs.Window(feed, from, to, func(e logs.Entry) bool {
			if e.Src == "error" {
				switch e.Level {
				case "error", "crit", "alert", "emerg":
					return true
				}
				return false
			}
			return e.Status >= 500 || e.HasTimes && e.ReqTime >= sample.SlowSecs
		})
		return healthLogsMsg{title, healthLogLines(es, complete, from, to, w)}
	}
}

func healthLogLines(es []logs.Entry, complete bool, from, to time.Time, w int) []string {
	l := []string{
		fg(cText).Bold(true).Render("Server errors, nginx errors and slow requests") + fg(cMute).Render("  ·  all sites  ·  ") +
			fg(cAmber).Render(from.Format("Jan 2 15:04")+" → "+to.Format("Jan 2 15:04"))}
	l[0] = fitW(l[0], w)
	if !complete {
		l = append(l, fg(cAmber).Render("⚠ Some logs were too large to read back this far: older lines may be missing."), "")
	}
	if len(es) == 0 {
		return append(l, fg(cGreen).Render("✔ ")+fg(cText).Render("Nothing in the logs for this stretch.")+
			fg(cMute).Render(" (Rotated logs that were deleted can't be read.)"))
	}
	site := func(e logs.Entry) string {
		switch {
		case e.Log != "":
			return e.Log
		case e.Site != "":
			return e.Site
		}
		return "-"
	}
	sw := 0 // site column width
	for _, e := range es {
		sw = max(sw, len(site(e)))
	}
	sw = min(sw, 28)
	siteCol := func(e logs.Entry) string { return fg(cCyan).Render(pad(site(e), sw)) }
	// what kind of line: the coloured tag in front (status, ERR, SLOW)
	tag := func(e logs.Entry) string {
		switch {
		case e.Src == "error":
			return fg(cRed).Bold(true).Render(pad(strings.ToUpper(e.Level), 5))
		case e.Status >= 500:
			return statusColor(e.Status).Bold(true).Render(pad(fmt.Sprint(e.Status), 5))
		}
		return fg(cAmber).Bold(true).Render(pad("SLOW", 5))
	}
	what := func(e logs.Entry) string {
		if e.Src == "error" {
			return fg(cText).Render(e.Msg)
		}
		return fg(cMute).Render(e.Method+" ") + fg(cText).Render(e.Path)
	}

	// Summary: one bullet per kind of trouble and site
	type group struct {
		e           logs.Entry
		text        string
		n           int
		first, last time.Time
	}
	var groups []*group
	byKey := map[string]*group{}
	for _, e := range es { // newest first
		var k, text string
		switch {
		case e.Src == "error":
			k, text = "e "+site(e), "nginx error{s}"
		case e.Status >= 500:
			k, text = fmt.Sprintf("%d %s", e.Status, site(e)), fmt.Sprintf("× %d %s", e.Status, http.StatusText(e.Status))
		default:
			k, text = "s "+site(e), "slow request{s}"
		}
		g := byKey[k]
		if g == nil {
			g = &group{e: e, text: text, last: e.Time}
			byKey[k], groups = g, append(groups, g)
		}
		g.n++
		g.first = e.Time
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].n > groups[j].n })
	var sum []string
	for _, g := range groups {
		plural := "s"
		if g.n == 1 {
			plural = ""
		}
		col := cRed // server errors and nginx errors
		if g.e.Src != "error" && g.e.Status < 500 {
			col = cAmber // slow
		}
		when := g.first.Format("15:04")
		if g.last.Format("15:04") != when {
			when += "–" + g.last.Format("15:04")
		}
		sum = append(sum, fg(col).Render("● ")+fg(cText).Bold(true).Render(fmt.Sprintf("%d", g.n))+" "+
			fg(col).Render(strings.ReplaceAll(g.text, "{s}", plural))+fg(cMute).Render(" on ")+fg(cCyan).Render(site(g.e))+
			fg(cMute).Render("  "+when))
	}

	// Most frequent: the same request (or error message) counted
	tally, keys, first := map[string]int{}, []string(nil), map[string]logs.Entry{}
	for _, e := range es {
		k := fmt.Sprintf("%s|%d|%s|%s %s|%s", e.Src, e.Status, site(e), e.Method, e.Path, e.Msg)
		if tally[k] == 0 {
			keys, first[k] = append(keys, k), e
		}
		tally[k]++
	}
	sort.SliceStable(keys, func(i, j int) bool { return tally[keys[i]] > tally[keys[j]] })
	var freq []string
	for i, k := range keys {
		if i == 15 {
			freq = append(freq, fg(cMute).Render(fmt.Sprintf("… and %d more kinds", len(keys)-i)))
			break
		}
		e := first[k]
		freq = append(freq, fg(cText).Bold(true).Render(fmt.Sprintf("%5d×", tally[k]))+"  "+tag(e)+" "+siteCol(e)+"  "+what(e))
	}

	l = append(l, panes(w, 85, box{"Summary", sum}, box{fmt.Sprintf("Most frequent · %d lines in all", len(es)), freq})...)
	var lines []string
	for i, e := range es {
		if i == 500 {
			lines = append(lines, fg(cMute).Render(fmt.Sprintf("… and %d older lines", len(es)-i)))
			break
		}
		ln := fg(cMute).Render(e.Time.Format("15:04:05")) + "  " + tag(e) + " " + siteCol(e) + "  " + what(e)
		if e.Src != "error" {
			ln += fg(cFaint).Render("  " + e.Client)
			if e.HasTimes {
				tc := cFaint
				if e.ReqTime >= sample.SlowSecs {
					tc = cAmber
				}
				ln += fg(tc).Render(fmt.Sprintf("  %.2f s", e.ReqTime))
			}
		}
		lines = append(lines, ln)
	}
	return append(l, panes(w, 0, box{"Lines · newest first", lines})...)
}
