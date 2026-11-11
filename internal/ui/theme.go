// Package ui holds the Bubble Tea app: layout, screens, dialogs and the output overlay.
package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	cAccent = lipgloss.Color("#7aa2f7")
	cGreen  = lipgloss.Color("#9ece6a")
	cAmber  = lipgloss.Color("#e0af68")
	cRed    = lipgloss.Color("#f7768e")
	cPurple = lipgloss.Color("#bb9af7")
	cCyan   = lipgloss.Color("#7dcfff")
	cMute   = lipgloss.Color("#565f89")
	cText   = lipgloss.Color("#c0caf5")
	cSelBg  = lipgloss.Color("#283457")
	cPanel  = lipgloss.Color("#1f2335")
	cTrack  = lipgloss.Color("#2a2f45")
	cDark   = lipgloss.Color("#1a1b26")
	cDim    = lipgloss.Color("#3b4261")
	cPill   = lipgloss.Color("#3b4261") // extension tags: light enough to show on both the app's dark and a lighter terminal background
	cPillFg = lipgloss.Color("#a9b1d6")
	cFaint  = lipgloss.Color("#8089b0") // a little fainter than cText, still readable on the selection bar
)

func fg(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// pad pads to visible width n (ANSI-safe).
func pad(s string, n int) string {
	if d := n - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// fitW truncates (ANSI-safe) and pads to exactly n columns.
func fitW(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return pad(s, n)
}

func trunc(s string, n int) string {
	if r := []rune(s); n > 0 && len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func bgSeq(c lipgloss.Color) string {
	return strings.SplitN(lipgloss.NewStyle().Background(c).Render(" "), " ", 2)[0]
}

// onBg paints a background across a whole line, surviving the resets inside it.
func onBg(line string, w int, c lipgloss.Color) string {
	seq := bgSeq(c)
	return seq + strings.ReplaceAll(fitW(line, w), "\x1b[0m", "\x1b[0m"+seq) + "\x1b[0m"
}

func bar(frac float64, w int) string {
	if w < 1 {
		return ""
	}
	frac = math.Min(1, math.Max(0, frac))
	n := int(math.Round(frac * float64(w)))
	c := cGreen
	if frac >= 0.9 {
		c = cRed
	} else if frac >= 0.7 {
		c = cAmber
	}
	return fg(c).Render(strings.Repeat("█", n)) + fg(cTrack).Render(strings.Repeat("█", w-n))
}

// segBar is a bar of w square segments (■), the unfilled ones in the track colour.
func segBar(frac float64, w int) string {
	if w < 1 {
		return ""
	}
	frac = math.Min(1, math.Max(0, frac))
	on := int(math.Round(frac * float64(w)))
	c := cGreen
	if frac >= 0.9 {
		c = cRed
	} else if frac >= 0.7 {
		c = cAmber
	}
	return fg(c).Render(strings.Repeat("■", on)) + fg(cTrack).Render(strings.Repeat("■", w-on))
}

// spark draws a history as a braille dot graph: one cell holds two samples, each a column of 1-4 dots filled from the
// bottom (so a quiet period still shows a dotted baseline). Older samples than fit are dropped.
func spark(vals []float64, top float64, n int) string {
	if n < 1 {
		return ""
	}
	if len(vals) > 2*n {
		vals = vals[len(vals)-2*n:]
	}
	left, right := [4]rune{0x40, 0x04, 0x02, 0x01}, [4]rune{0x80, 0x20, 0x10, 0x08} // dots from the bottom up
	level := func(v float64) int { return 1 + int(math.Min(3, math.Max(0, v/top*3+0.5))) }
	cells := (len(vals) + 1) / 2
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", n-cells))
	for c := 0; c < cells; c++ {
		r := rune(0x2800)
		for k, v := range vals[2*c : min(len(vals), 2*c+2)] {
			for d := 0; d < level(v); d++ {
				if k == 0 {
					r |= left[d]
				} else {
					r |= right[d]
				}
			}
		}
		b.WriteRune(r)
	}
	return fg(cAccent).Render(b.String())
}

// frame draws a titled rounded box of exactly w x h, clipping/padding the lines to fit.
func frame(title string, lines []string, w, h int, bc lipgloss.Color, tc lipgloss.Color) string {
	b := fg(bc)
	t := " " + title + " "
	top := b.Render("╭─") + fg(tc).Bold(true).Render(t) + b.Render(strings.Repeat("─", max(0, w-3-lipgloss.Width(t)))+"╮")
	out := []string{top}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		pre := ""
		if strings.HasPrefix(l, "\x00") { // a click tag must stay at the start of the screen line
			if j := strings.Index(l, "\x01"); j > 0 {
				pre, l = l[:j+1], l[j+1:]
			}
		}
		out = append(out, pre+b.Render("│")+" "+fitW(l, w-4)+" "+b.Render("│"))
	}
	out = append(out, b.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(out, "\n")
}

func pane(title string, lines []string, w, h int, active bool) string {
	if active {
		return frame(title, lines, w, h, cAccent, cAccent)
	}
	return frame(title, lines, w, h, cMute, cText)
}

// overlay draws top centred over a dimmed, colour-stripped base.
// unPill blanks the rounded ends of tags: dimming strips their background, which would leave bare half circles.
var unPill = strings.NewReplacer("\ue0b6", " ", "\ue0b4", " ")

func overlay(base, top string, w, h int) string {
	bl := strings.Split(base, "\n")
	for len(bl) < h {
		bl = append(bl, "")
	}
	tl := strings.Split(top, "\n")
	tw := 0
	for _, l := range tl {
		tw = max(tw, lipgloss.Width(l))
	}
	x, y := max(0, (w-tw)/2), max(0, (h-len(tl))/2)
	dim := fg(cDim)
	for i := range bl {
		plain := fitW(unPill.Replace(ansi.Strip(bl[i])), w)
		if i >= y && i < y+len(tl) {
			bl[i] = dim.Render(ansi.Truncate(plain, x, "")) + pad(tl[i-y], tw) + dim.Render(ansi.TruncateLeft(plain, x+tw, ""))
		} else {
			bl[i] = dim.Render(plain)
		}
	}
	return strings.Join(bl, "\n")
}

func humanBytes(u uint64) string {
	f := float64(u)
	switch {
	case f >= 1<<30:
		return fmt.Sprintf("%.1fG", f/(1<<30))
	case f >= 1<<20:
		return fmt.Sprintf("%.0fM", f/(1<<20))
	}
	return fmt.Sprintf("%.0fK", f/1024)
}

func humanDur(d time.Duration) string {
	days, hrs, min := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hrs, min)
	}
	return fmt.Sprintf("%dh %dm", hrs, min)
}

func kv(k, v string, kw int) string { return fg(cMute).Render(pad(k, kw)) + v }
