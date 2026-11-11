package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func TestLoadCustom(t *testing.T) {
	d := t.TempDir()
	w := func(name, body string) { os.WriteFile(filepath.Join(d, name), []byte(body), 0o644) }
	w("ok.json", `{"name":"Mine","colors":{"accent":"#112233"}}`)
	w("badhex.json", `{"name":"Bad","colors":{"accent":"red"}}`)
	w("badkey.json", `{"name":"Key","colors":{"nope":"#112233"}}`)
	w("clash.json", `{"name":"nord"}`)
	w("syntax.json", `{`)
	found, problems := loadCustom(d)
	if len(found) != 1 || found[0].name != "Mine" || found[0].accent != "#112233" || found[0].text != themes[0].text {
		t.Fatalf("found %+v", found)
	}
	if len(problems) != 4 {
		t.Fatalf("problems %v", problems)
	}
}

func TestSparkBraille(t *testing.T) {
	for _, n := range []int{0, 1, 5, 41, 100} {
		s := ansi.Strip(spark(make([]float64, n), 1, 20))
		if lipgloss.Width(s) != 20 {
			t.Fatalf("%d samples: width %d, want 20", n, lipgloss.Width(s))
		}
	}
	if s := ansi.Strip(spark([]float64{1, 1}, 1, 1)); s != "⣿" {
		t.Fatalf("two full samples = %q, want ⣿", s)
	}
}
