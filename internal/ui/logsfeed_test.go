package ui

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tsa/internal/logs"
)

func feedApp(t *testing.T) *App {
	t.Helper()
	d := t.TempDir()
	var b strings.Builder
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for i := range 3 * logPage {
		fmt.Fprintf(&b, "203.0.113.9 - - [%s] \"GET /%d HTTP/2.0\" 200 5 \"-\" \"x\"\n", at.Add(time.Duration(i)*time.Second).Format("02/Jan/2006:15:04:05 -0700"), i)
	}
	if err := os.WriteFile(d+"/access.log", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{src: Source{Logs: &logs.Files{Dir: d}}, lg: newLogState()}
	a.lg.site = siteNone
	a.onLogs(a.openSite()().(logsMsg))
	return a
}

// A page asked for before a reload must not take lines from the reloaded view, nor mark its load as finished.
func TestStaleLogRequestLeavesNewViewAlone(t *testing.T) {
	a := feedApp(t)
	stale := a.loadMore()
	a.lg.busy = false
	reload := a.openSite()
	first := reload().(logsMsg)
	old := stale().(logsMsg)
	if len(old.es) != 0 {
		t.Fatalf("the stale request read %d entries", len(old.es))
	}
	a.onLogs(old)
	if !a.lg.busy {
		t.Fatal("a stale answer cleared the busy flag of the load in progress")
	}
	a.onLogs(first)
	next := a.loadMore()().(logsMsg)
	if want := fmt.Sprintf("/%d", 2*logPage-1); len(next.es) == 0 || next.es[0].Path != want {
		t.Fatalf("the second page should start at %s, got %d entries", want, len(next.es))
	}
}

// Run with -race: requests from several loads may be in flight at once.
func TestLogRequestsDoNotRace(t *testing.T) {
	a := feedApp(t)
	var cmds []tea.Cmd
	for range 20 {
		a.lg.busy, a.lg.ready, a.lg.more = false, true, true
		cmds = append(cmds, a.loadMore())
		a.lg.busy = false
		cmds = append(cmds, a.pollLogs(), a.openSite())
	}
	var wg sync.WaitGroup
	for _, c := range cmds {
		wg.Add(1)
		go func() { defer wg.Done(); c() }()
	}
	wg.Wait()
}
