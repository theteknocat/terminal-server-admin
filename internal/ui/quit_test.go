package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestCtrlCDuringAJobAsksFirst(t *testing.T) {
	a := NewApp(Opts{Demo: true})
	a.w, a.h = 120, 40
	if a.onKey("ctrl+c") == nil {
		t.Fatal("idle: ctrl+c quits at once")
	}
	a.job = &job{title: "Saving the site", running: true}
	for _, overlay := range []bool{false, true} {
		a.showLog = overlay
		if a.onKey("ctrl+c") != nil || a.modal == nil || !strings.Contains(ansi.Strip(a.render()), "Quit while a job is running?") {
			t.Fatalf("busy (output overlay %v): ctrl+c must ask:\n%s", overlay, ansi.Strip(a.render()))
		}
		if a.onKey("enter") != nil || a.modal != nil {
			t.Fatal("the default keeps the job running")
		}
	}
	a.onKey("ctrl+c")
	a.onKey("left")
	if a.onKey("enter") == nil {
		t.Fatal("Quit anyway quits")
	}
}
