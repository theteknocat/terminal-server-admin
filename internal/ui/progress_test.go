package ui

import (
	"errors"
	"strings"
	"testing"

	"tsa/internal/sys"

	"github.com/charmbracelet/x/ansi"
)

func progressJob(a *App) {
	a.job = &job{title: "Create example.com", target: "site:example.com", okMsg: "Created", running: true, progress: true, sel: 1, ch: make(chan sys.Event)}
	a.status = map[string]rowStat{}
}

func TestProgressDialogStepsAndConfirmation(t *testing.T) {
	a := loadedApp(t)
	progressJob(a)
	if !a.progressUp() {
		t.Fatal("the dialog shows at once, before any output")
	}
	for _, l := range []string{"Created /var/www/x", "▸ Setting up the HTTP site", "Wrote it", "▸ Issuing the certificate", "certbot noise"} {
		a.onJob(sys.Event{Line: l})
	}
	v := ansi.Strip(a.progressView())
	for _, want := range []string{"Create example.com", "✔ Setting up the HTTP site", "Issuing the certificate", "Show details"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing:\n%s", want, v)
		}
	}
	a.onKey("x") // other keys do nothing
	a.onKey("o") // the details
	if !a.showLog || a.progressUp() {
		t.Fatal("o should open the output instead of the dialog")
	}
	a.logKey("esc") // closing the output returns to the dialog while the job runs
	if !a.progressUp() {
		t.Fatal("closing the output should bring the progress dialog back")
	}
	a.onJob(sys.Event{Done: true}) // success: the dialog stays, with a confirmation and a Close button
	if !a.progressUp() {
		t.Fatal("the dialog must stay up when the job has finished")
	}
	v = ansi.Strip(a.progressView())
	for _, want := range []string{"✔ Issuing the certificate", "✔ Created", "Close", "Show details"} {
		if !strings.Contains(v, want) {
			t.Errorf("finished dialog: %q missing:\n%s", want, v)
		}
	}
	a.onKey("enter") // Close is the highlighted button
	if a.progressUp() {
		t.Fatal("enter on Close should dismiss the dialog")
	}
}

func TestProgressDialogGivesWayToFailure(t *testing.T) {
	a := loadedApp(t)
	progressJob(a)
	a.onJob(sys.Event{Done: true, Err: errors.New("boom")})
	if a.progressUp() {
		t.Fatal("a failed job gets the failure dialog, not the progress one")
	}
	if a.modal == nil || !strings.Contains(a.modal.title, "failed") {
		t.Fatalf("expected the failure dialog, got %+v", a.modal)
	}
}
