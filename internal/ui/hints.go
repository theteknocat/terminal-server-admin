package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// footerRows is how many rows the footer always takes; chrome is everything on screen that is not the panes
// (header, two status rows, footer).
const (
	footerRows = 2
	chrome     = 3 + footerRows
)

// hint is one key and what it does. pri says how soon it goes when there is no room: 0 never, 1 essential, 2 useful,
// 3 first to go.
type hint struct {
	key, label string
	pri        int
}

// keySymbols are the usual pictures for the two keys that are otherwise spelled out: ␣ for space, ↵ for enter.
var keySymbols = strings.NewReplacer("enter", "↵", "space", "␣")

// hs builds hints from "key label" strings, each optionally prefixed with a priority and a colon ("2:r reload");
// the key is the text up to the first space, the label the rest. The default priority is 1.
func hs(items ...string) []hint {
	var out []hint
	for _, it := range items {
		h := hint{pri: 1}
		if len(it) > 2 && it[1] == ':' && it[0] >= '0' && it[0] <= '3' {
			h.pri, it = int(it[0]-'0'), it[2:]
		}
		h.key, h.label, _ = strings.Cut(it, " ")
		h.key = keySymbols.Replace(h.key)
		out = append(out, h)
	}
	return out
}

// keyStyle is how a key looks wherever one is named: bold and bright against the dim text around it.
func keyStyle() lipgloss.Style { return lipgloss.NewStyle().Foreground(cText).Bold(true) }

// mutedKeys draws s in the dim text colour with the first whole-word occurrence of each key in the key style.
func mutedKeys(s string, keys ...string) string {
	var out strings.Builder
	for _, key := range keys {
		if i := strings.Index(s, " "+key+" "); i >= 0 {
			out.WriteString(fg(cMute).Render(s[:i+1]) + k(key))
			s = s[i+1+len(key):]
		}
	}
	out.WriteString(fg(cMute).Render(s))
	return out.String()
}

// k draws a key name inline in a sentence.
func k(s string) string { return keyStyle().Render(s) }

const hintGap = "   "

// packHints lays the hints out in lines of at most w columns, breaking only between hints.
func packHints(hs []hint, w int) [][]hint {
	var lines [][]hint
	var cur []hint
	used := 0
	for _, h := range hs {
		hw := lipgloss.Width(h.key)
		if h.label != "" {
			hw += 1 + lipgloss.Width(h.label)
		}
		if len(cur) > 0 && used+len(hintGap)+hw > w {
			lines, cur, used = append(lines, cur), nil, 0
		}
		if len(cur) > 0 {
			used += len(hintGap)
		}
		cur, used = append(cur, h), used+hw
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}
	return lines
}

// renderHints draws the hints in at most rows lines of w columns. When they don't all fit, the least important go first
// (priority 3, then 2, then 1); priority 0 stays, and below 50 columns only those are tried.
func renderHints(all []hint, w, rows int) []string {
	// keep a hint if it is essential or still fits: tier by tier, a hint of the next tier is taken only if everything chosen
	// so far (in screen order) still fits in the rows
	keep := make([]bool, len(all))
	pick := func() []hint {
		var sel []hint
		for i, h := range all {
			if keep[i] {
				sel = append(sel, h)
			}
		}
		return sel
	}
	last := 3
	if w < 50 {
		last = 0 // a very narrow screen: only what never goes
	}
	for pri := 0; pri <= last; pri++ {
		for i, h := range all {
			if h.pri != pri {
				continue
			}
			keep[i] = true
			if pri > 0 && len(packHints(pick(), w)) > rows {
				keep[i] = false
			}
		}
	}
	packed := packHints(pick(), w)
	if len(packed) > rows { // even the hints that never go don't fit
		packed = packed[:rows]
	}
	out := make([]string, 0, len(packed))
	for _, l := range packed {
		var parts []string
		for _, h := range l {
			s := keyStyle().Render(h.key)
			if h.label != "" {
				s += " " + fg(cMute).Render(h.label)
			}
			parts = append(parts, s)
		}
		out = append(out, strings.Join(parts, hintGap))
	}
	return out
}

// hintLines draws hints for a dialog or overlay: up to two lines, each starting with the given indent.
func hintLines(all []hint, w int, indent string) []string {
	l := renderHints(all, w-len(indent), 2)
	for i := range l {
		l[i] = indent + l[i]
	}
	return l
}

// extraHintRows is how many rows beyond the first the hints need at width w.
func extraHintRows(all []hint, w int) int { return max(0, len(renderHints(all, w, 2))-1) }
