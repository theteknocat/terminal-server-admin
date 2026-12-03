package db

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteCarriesOnThroughAHangup(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "mariadb"), []byte(`#!/bin/sh
case "$*" in *"select count"*) echo 1; exit;; esac
echo "$*" >> `+dir+`/calls
case "$*" in *"DROP DATABASE"*) kill -HUP $PPID;; esac
`), 0o755)
	c := exec.Command("sh", "-c", DeleteScript(dir, DeleteSpec{Name: "shop", DropDB: true, Users: []string{"shop@localhost"}}))
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := c.CombinedOutput()
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || !strings.Contains(string(calls), "DROP USER") {
		t.Fatalf("the user must still be dropped: %v\n%s\n%s", err, out, calls)
	}
}
