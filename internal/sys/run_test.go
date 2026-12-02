package sys

import (
	"strings"
	"testing"
	"time"
)

// collect drains a run, failing the test if it doesn't finish (a stuck pipe would hang the UI's job forever).
func collect(t *testing.T, script string) ([]string, error) {
	t.Helper()
	ch := Exec{}.Start(script)
	var lines []string
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("channel closed without a Done event")
			}
			if ev.Done {
				return lines, ev.Err
			}
			lines = append(lines, ev.Line)
		case <-timeout:
			t.Fatal("run did not finish in 10 s")
		}
	}
}

func TestExecLinesAndProgress(t *testing.T) {
	lines, err := collect(t, `echo one; printf 'a\rb\rc\n'; echo two`)
	if err != nil || strings.Join(lines, "|") != "one|c|two" {
		t.Fatalf("lines %q err %v", lines, err)
	}
}

func TestExecExitCode(t *testing.T) {
	if _, err := collect(t, `echo hi; exit 3`); err == nil {
		t.Fatal("a non-zero exit must come back as an error")
	}
}

// A line past the scanner's 1 MB buffer must not stop the output or leave the child blocked on a full pipe.
func TestExecOverlongLine(t *testing.T) {
	lines, err := collect(t, `head -c 2000000 /dev/zero | tr '\0' x; echo; echo after`)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 || lines[len(lines)-1] != "after" {
		t.Fatalf("output stopped early: %d lines, last %.20q", len(lines), lines)
	}
}
