package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// toastTicks is how long a toast stays: about 4 seconds (a tick is 250 ms), a little longer for long messages.
func toastTicks(msg string) int { return min(32, 14+len([]rune(msg))/6) }

// toastUp reports whether a toast is showing.
func (a *App) toastUp() bool { return a.toast != "" && a.tick-a.toastTick < toastTicks(a.toast) }

// stampToast draws the toast over the top right of the content area, without dimming anything: a small box that doesn't
// take keys and goes by itself. Errors and explanations are dialogs (alert), not toasts.
func (a *App) stampToast(screen string) string {
	if !a.toastUp() {
		return screen
	}
	w := min(44, max(20, a.w/2))
	var lines []string
	for _, l := range wrap(a.toast, w-4) {
		lines = append(lines, fg(cText).Render(l))
	}
	if len(lines) > 4 {
		lines = append(lines[:3], fg(cText).Render(trunc(strings.Join(wrap(a.toast, w-4)[3:], " "), w-5)))
	}
	b := fg(cAmber)
	box := []string{b.Render("╭" + strings.Repeat("─", w-2) + "╮")}
	for _, l := range lines {
		box = append(box, b.Render("│")+onBg(" "+l, w-2, cPanel)+b.Render("│"))
	}
	box = append(box, b.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	tw := lipgloss.Width(box[0])
	x, y := max(0, a.w-tw-2), 4 // below the header and the status strip, inside the content pane's border
	rows := strings.Split(screen, "\n")
	for i, bl := range box {
		if r := y + i; r < len(rows) {
			rows[r] = ansi.Truncate(rows[r], x, "") + bl + ansi.TruncateLeft(rows[r], x+tw, "")
		}
	}
	return strings.Join(rows, "\n")
}
