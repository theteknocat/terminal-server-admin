package nginx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealVhostsAcceptLogs checks copies of the server's real vhost files (a read-only `cat`): set TSA_REAL_VHOSTS
// to the directory holding them. Skipped otherwise.
func TestRealVhostsAcceptLogs(t *testing.T) {
	dir := os.Getenv("TSA_REAL_VHOSTS")
	if dir == "" {
		t.Skip("TSA_REAL_VHOSTS not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil || len(b) == 0 {
			continue
		}
		out, err := Apply(string(b), Settings{Logs: true, PHP: &PHPValues{}})
		if err != nil {
			t.Logf("%s: not managed by the form (%v)", filepath.Base(f), err)
			continue
		}
		if os.Getenv("TSA_SHOW") == filepath.Base(f) {
			t.Log("\n" + out)
		}
		again, _ := Apply(out, Settings{Logs: true, PHP: &PHPValues{}})
		in := ParseSettings(out)
		t.Logf("%s: fences=%d markerErr=%q idempotent=%v", filepath.Base(f), strings.Count(out, "tsa:begin logs"), in.MarkerErr, again == out)
		if in.MarkerErr != "" || again != out {
			t.Errorf("%s: not clean after adding logs", filepath.Base(f))
		}
	}
}

// TestRealSnippetGetsTheLine: set TSA_REAL_VHOSTS to a directory holding a copy of snippets/drupal.conf as drupal.snippet.
func TestRealSnippetGetsTheLine(t *testing.T) {
	dir := os.Getenv("TSA_REAL_VHOSTS")
	if dir == "" {
		t.Skip("TSA_REAL_VHOSTS not set")
	}
	b, err := os.ReadFile(filepath.Join(dir, "drupal.snippet"))
	if err != nil {
		t.Skip("no drupal.snippet copy")
	}
	out, ok := AddPHPParam(string(b))
	if !ok {
		t.Fatal("expected the real drupal snippet to need the line")
	}
	for i, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "PHP_VALUE") {
			t.Logf("line %d: %s", i+1, l)
		}
	}
	if strings.Count(out, phpParam) != 1 {
		t.Errorf("want exactly one insertion, got %d", strings.Count(out, phpParam))
	}
}
