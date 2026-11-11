package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// card is one titled box of a screen. body builds its lines for the inner width it is given.
type card struct {
	title string
	full  bool // always gets a row of its own
	body  func(inner int) []string
}

// stopDef marks a box the keyboard can be on (a focus stop), found by the start of its title. A stop is either a
// collapsible box (fold: header line, opens and closes) or a plain box holding a list. id is its identity (collapsible
// ones negative: that is also the click tag of their header line); open is whether a collapsible box starts open.
//
// A list stop also says how the arrow keys cross its edges (stopArrow): rows reports the selected row and the row count,
// enter selects its first (or last) row when the keyboard arrives from the stop before (or after) it. A collapsible has
// neither: it is a single row.
type stopDef struct {
	prefix string
	id     int
	fold   bool
	open   bool
	rows   func(a *App) (cur, n int)
	enter  func(a *App, last bool)
}

// stopDefs lists every focusable box. Their order on screen is the order of the cards, so Tab follows the display.
var stopDefs = []stopDef{
	{"fail2ban · what each jail watches", -1, true, false, nil, nil},
	{"Extensions", -2, true, true, nil, nil},
	{"Allow list (", stopAllow, false, false,
		func(a *App) (int, int) {
			if a.fw == nil {
				return 0, 0
			}
			return a.allowCur, len(a.fw.Allow)
		},
		func(a *App, last bool) {
			a.allowCur = 0
			if last && a.fw != nil {
				a.allowCur = max(0, len(a.fw.Allow)-1)
			}
		}},
	{"Bans (", stopBans, false, false,
		func(a *App) (int, int) { return a.fwCur, len(a.visBans()) },
		func(a *App, last bool) {
			a.fwCur = 0
			if last {
				a.fwCur = max(0, len(a.visBans())-1)
			}
		}},
}

const (
	stopBans  = 1
	stopAllow = 2
	allowTag  = 1000 // click tags of the Never banned rows start here (the Bans rows use 0..n)
)

// foldState is the state of the focusable boxes: which collapsible ones are open (kept only while the app runs) and which
// stop has the keyboard (0 = none, e.g. while the menu has it).
type foldState struct {
	open  map[int]bool // by stopDef.id, overriding the default
	focus int
}

func (f foldState) def(title string) (stopDef, bool) {
	for _, d := range stopDefs {
		if strings.HasPrefix(title, d.prefix) {
			return d, true
		}
	}
	return stopDef{}, false
}

func (f foldState) isOpen(d stopDef) bool {
	if v, ok := f.open[d.id]; ok {
		return v
	}
	return d.open
}

// stopIDs are the focus stops among cs, in display order.
func stopIDs(cs []card) []int {
	var ids []int
	for _, c := range cs {
		if d, ok := (foldState{}).def(c.title); ok {
			ids = append(ids, d.id)
		}
	}
	return ids
}

const wideAt = 96 // content width from which cards pair up in two columns (as on the Overview)

// layoutCards draws the cards in order: side by side in pairs on a wide pane, stacked on a narrow one.
// The two cards of a row share the taller one's height. A line that starts with a click tag keeps it, so rows stay clickable.
// A focus stop always has a row of its own, and the one with the keyboard gets an accent title and border. A collapsible
// box is open a box with a "▾" title, closed a one-line "▸" header whose title sits where the box's title would.
func layoutCards(w int, cs []card, f foldState) []string {
	var out []string
	boxed := func(c card, bc, tc lipgloss.Color, title string) []string {
		l := c.body(w - 4)
		return strings.Split(frame(title, l, w, len(l)+2, bc, tc), "\n")
	}
	for i := 0; i < len(cs); {
		c := cs[i]
		if d, ok := f.def(c.title); ok {
			bc, tc := cMute, cText
			if f.focus == d.id {
				bc, tc = cAccent, cAccent
			}
			switch {
			case !d.fold:
				out = append(out, boxed(c, bc, tc, c.title)...)
			case f.isOpen(d) && f.focus == d.id:
				box := boxed(c, bc, tc, "")
				box[0] = tag(d.id) + foldTop(w, "▾ "+c.title, "╭", "╮", bc)
				out = append(out, box...)
			case f.isOpen(d):
				box := boxed(c, bc, tc, "▾ "+c.title)
				box[0] = tag(d.id) + box[0]
				out = append(out, box...)
			case f.focus == d.id:
				out = append(out, tag(d.id)+foldTop(w, "▸ "+c.title, "─", "─", bc))
			default: // closed and unfocused: a plain title on the border line, in the open box's title column
				t := "▸ " + c.title
				out = append(out, tag(d.id)+fg(bc).Render("──")+" "+fg(tc).Bold(true).Render(t)+" "+fg(bc).Render(strings.Repeat("─", max(0, w-lipgloss.Width(t)-4))))
			}
			i++
			continue
		}
		_, nextStop := f.def("")
		if i+1 < len(cs) {
			_, nextStop = f.def(cs[i+1].title)
		}
		if w < wideAt || c.full || i+1 >= len(cs) || cs[i+1].full || nextStop {
			out = append(out, boxed(c, cMute, cText, c.title)...)
			i++
			continue
		}
		d := cs[i+1]
		lw := (w - 1) / 2
		rw := w - lw - 1
		ll, rl := c.body(lw-4), d.body(rw-4)
		h := max(len(ll), len(rl)) + 2
		left := strings.Split(frame(c.title, ll, lw, h, cMute, cText), "\n")
		right := strings.Split(frame(d.title, rl, rw, h, cMute, cText), "\n")
		for j := range left {
			out = append(out, left[j]+" "+right[j])
		}
		i += 2
	}
	return out
}

// layoutBoxes lays the cards out and works out which stop has the keyboard: the first one whenever the pane is newly
// focused (cfocus 0) or the remembered one is not on this screen, so a reordered screen needs no change here.
func (a *App) layoutBoxes(w int, cs []card) []string {
	a.stops, a.stopsSection = stopIDs(cs), a.section
	ok := false
	for _, id := range a.stops {
		ok = ok || id == a.cfocus
	}
	if !ok {
		a.cfocus = 0
		if len(a.stops) > 0 {
			a.cfocus = a.stops[0]
		}
	}
	f := a.folds
	if a.focus == focusContent {
		f.focus = a.cfocus
	}
	return layoutCards(w, cs, f)
}

// cycleStops moves the keyboard to the next (or previous) focus stop of the screen; with fewer than two it does nothing.
func (a *App) cycleStops(back bool) {
	n := len(a.stops)
	if n < 2 {
		return
	}
	at := 0
	for i, id := range a.stops {
		if id == a.cfocus {
			at = i
		}
	}
	if back {
		at += n - 1
	} else {
		at++
	}
	a.cfocus = a.stops[at%n]
	a.fwFollow = true // scroll the new stop into view
}

// stopArrow makes the up/down arrows (and k/j) move through the focus stops of the screen, so a screen with any mix of
// collapsible boxes and lists behaves the same way: on a collapsible the arrow goes to the next or previous stop, and in
// a list it does so at the first or last row (arriving on the first row going down, the last going up). It reports
// whether it handled the key; at the very first or last stop it doesn't, and the screen scrolls as before.
func (a *App) stopArrow(k string) bool {
	if len(a.stops) < 2 || a.stopsSection != a.section {
		return false
	}
	at := -1
	for i, id := range a.stops {
		if id == a.cfocus {
			at = i
		}
	}
	if at < 0 {
		return false
	}
	cur, n := 0, 0 // a collapsible counts as one row
	if d, ok := stopByID(a.cfocus); ok && d.rows != nil {
		cur, n = d.rows(a)
	}
	var to int
	switch k {
	case "down", "j":
		if n > 0 && cur < n-1 || at+1 >= len(a.stops) {
			return false
		}
		to = at + 1
	case "up", "k":
		if cur > 0 || at == 0 {
			return false
		}
		to = at - 1
	default:
		return false
	}
	a.cfocus = a.stops[to]
	if d, ok := stopByID(a.cfocus); ok && d.enter != nil {
		d.enter(a, k == "up" || k == "k")
	}
	a.fwFollow = true
	return true
}

func stopByID(id int) (stopDef, bool) {
	for _, d := range stopDefs {
		if d.id == id {
			return d, true
		}
	}
	return stopDef{}, false
}

// foldTop is the top line of a focused collapsible box, open or closed: its title styled like a selected table row (the
// row background and the brighter bar at its left end) with the border around it. left and right are the line's end
// characters ("╭" "╮" when open, "─" "─" when closed), so the title text sits in the same column as in the unfocused
// box.
func foldTop(w int, title, left, right string, bc lipgloss.Color) string {
	bar := lipgloss.NewStyle().Foreground(cAccent).Background(cSelBg).Render("▌")
	t := " " + title + " "
	return fg(bc).Render(left) + bar + lipgloss.NewStyle().Background(cSelBg).Foreground(cAccent).Bold(true).Render(t) +
		fg(bc).Render(strings.Repeat("─", max(0, w-lipgloss.Width(t)-3))+right)
}
