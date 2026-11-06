package ui

import "strings"

// card is one titled box of a screen. body builds its lines for the inner width it is given.
type card struct {
	title string
	full  bool // always gets a row of its own
	body  func(inner int) []string
}

const wideAt = 96 // content width from which cards pair up in two columns (as on the Overview)

// layoutCards draws the cards in order: side by side in pairs on a wide pane, stacked on a narrow one.
// The two cards of a row share the taller one's height. A line that starts with a click tag keeps it, so rows stay clickable.
func layoutCards(w int, cs []card) []string {
	var out []string
	for i := 0; i < len(cs); {
		c := cs[i]
		if w < wideAt || c.full || i+1 >= len(cs) || cs[i+1].full {
			l := c.body(w - 4)
			out = append(out, strings.Split(frame(c.title, l, w, len(l)+2, cMute, cText), "\n")...)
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
