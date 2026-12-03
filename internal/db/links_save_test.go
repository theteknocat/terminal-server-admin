package db

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedLinksSaveIsReported(t *testing.T) {
	dir := t.TempDir()
	for name, rc := range map[string]string{"base64": "1", "mkdir": "0"} {
		os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit "+rc+"\n"), 0o755)
	}
	c := exec.Command("sh", "-c", strings.ReplaceAll(LinksScript(Links{}), LinksPath, filepath.Join(dir, "databases.json")))
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	if out, err := c.CombinedOutput(); err == nil || strings.Contains(string(out), "Saved") {
		t.Fatalf("a failed save must not report success: %v\n%s", err, out)
	}
}
