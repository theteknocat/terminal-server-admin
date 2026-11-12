package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestHealthCardDemo(t *testing.T) {
	a := NewApp(Opts{Demo: true})
	a.hist, a.histMax = a.src.Samples(), a.src.FPMMax()
	a.services = map[string]string{"nginx": "active", "mariadb": "failed"}
	lines := a.healthCard(42)
	txt := ansi.Strip(strings.Join(lines, "\n"))
	t.Log("\n" + txt)
	for _, want := range []string{"mariadb is failed", "Last 24 hours", "5xx", "Workers", "peak 6/6", "Mem free", "php-fpm at 6/6 workers for 12 min", "no samples for 21 min"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(txt, "disabled") || strings.Contains(txt, "All services running") {
		t.Error("old lines still shown")
	}
	for _, ln := range lines {
		if w := ansi.StringWidth(ln); w > 42 {
			t.Errorf("line wider than the card (%d): %q", w, ansi.Strip(ln))
		}
	}
}
