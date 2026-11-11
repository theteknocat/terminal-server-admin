package ui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// Dialog buttons carry their keyboard shortcut in the label: one letter is drawn in its own colour (bold amber, inverted
// on the focused button). Pressing the bare letter presses the button whenever no text field has the keyboard: always in a
// dialog without fields, and in one with fields once Tab has moved out of them onto the buttons. alt+letter works anywhere
// as a bonus (some terminals and desktops swallow it, so it is never the only way). Esc always cancels and is never drawn. The letter of a button is its first letter
// that no earlier button of the same dialog has taken (buttonKeys), so the keys in one dialog are always unique.

// buttonKeys assigns the shortcut letter of each label, lower case; 0 = none (no free letter left).
func buttonKeys(labels []string) []rune {
	used := map[rune]bool{}
	keys := make([]rune, len(labels))
	for i, l := range labels {
		for _, r := range strings.ToLower(l) {
			if unicode.IsLetter(r) && !used[r] {
				keys[i], used[r] = r, true
				break
			}
		}
	}
	return keys
}

// accessKey returns the button a key press (as bubbletea names it) selects, or -1: alt+letter always, the bare letter
// only when bare is true (no text field has the keyboard). Disabled buttons never match.
func accessKey(k string, labels []string, bare bool, disabled func(i int) bool) int {
	var r rune
	switch rs := []rune(k); {
	case strings.HasPrefix(k, "alt+") && len(rs) == 5:
		r = rs[4]
	case bare && len(rs) == 1:
		r = rs[0]
	default:
		return -1
	}
	r = unicode.ToLower(r)
	for i, key := range buttonKeys(labels) {
		if key == r && (disabled == nil || !disabled(i)) {
			return i
		}
	}
	return -1
}

// button draws one button with its shortcut letter marked. focused buttons use the accent colour (red when danger);
// a disabled one is faint and shows no letter.
func button(label, note string, key rune, focused, disabled, danger bool) string {
	bg, fgc := cSelBg, cText
	hot := fg(cAmber).Bold(true).Background(cSelBg)
	switch {
	case disabled:
		fgc = cFaint
		key = 0
	case focused:
		bg, fgc = cAccent, cDark
		if danger {
			bg = cRed
		}
		hot = lipgloss.NewStyle().Background(cDark).Foreground(bg).Bold(true) // inverted: stands out on the focused colour
	}
	base := lipgloss.NewStyle().Background(bg).Foreground(fgc).Bold(focused && !disabled)
	if note != "" { // a shortcut that isn't a letter of the label, e.g. ^S, written after it
		nf := fg(cMute).Background(bg)
		if focused && !disabled {
			nf = lipgloss.NewStyle().Background(bg).Foreground(cDark)
		}
		tail := nf.Render(" " + note)
		return buttonBody(base, hot, label, key) + tail + base.Render("  ")
	}
	return buttonBody(base, hot, label, key) + base.Render("  ")
}

// buttonBody is the label with its shortcut letter marked, with the left padding and no right padding.
func buttonBody(base, hot lipgloss.Style, label string, key rune) string {
	rs := []rune(label)
	at := -1
	for i, r := range rs {
		if key != 0 && unicode.ToLower(r) == key {
			at = i
			break
		}
	}
	if at < 0 {
		return base.Render("  " + label)
	}
	return base.Render("  "+string(rs[:at])) + hot.Render(string(rs[at])) + base.Render(string(rs[at+1:]))
}

// buttonRow draws a dialog's buttons side by side. sel is the focused one (-1 when the row doesn't have the keyboard); notes
// are optional extra shortcuts shown after a label (index-aligned); dis marks disabled buttons, danger the ones that
// turn red when focused.
func buttonRow(labels, notes []string, sel int, dis, danger func(i int) bool) string {
	return buttonRowKeys(labels, notes, buttonKeys(labels), sel, dis, danger)
}

// buttonRowKeys is buttonRow with the letters given (0 = none: the button then shows no shortcut letter).
func buttonRowKeys(labels, notes []string, keys []rune, sel int, dis, danger func(i int) bool) string {
	var out []string
	for i, l := range labels {
		note := ""
		if i < len(notes) {
			note = notes[i]
		}
		out = append(out, button(l, note, keys[i], i == sel, dis != nil && dis(i), danger != nil && danger(i)))
	}
	return strings.Join(out, "  ")
}

// footerRow is the last line of a dialog: the hints that are still needed on the left, the buttons on the right.
func footerRow(iw int, hints []hint, btns string) string {
	bw := lipgloss.Width(btns)
	left := ""
	if len(hints) > 0 {
		if r := renderHints(hints, max(0, iw-bw-3), 1); len(r) > 0 {
			left = r[0]
		}
	}
	return "  " + left + strings.Repeat(" ", max(1, iw-2-lipgloss.Width(left)-bw)) + btns
}
