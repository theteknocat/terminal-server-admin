package sample

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const (
	journalConf = "/etc/systemd/journald.conf.d/tsa.conf"
	journalOff  = "/etc/tsa/journal-off" // exists = leave the journal alone
	journalBody = `[Journal]
Storage=persistent
SystemMaxUse=200M
MaxRetentionSec=30day
`
)

var storageRe = regexp.MustCompile(`(?m)^\s*Storage\s*=`)

// JournalNeeded says whether the journal lives only in RAM by default (no /var/log/journal and no Storage= setting
// anywhere): then a reboot, or a crash that ends in one, erases the evidence the health view looks for.
func JournalNeeded(root string) bool {
	if _, err := os.Stat(filepath.Join(root, journalOff)); err == nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(root, "/var/log/journal")); err == nil {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(root, "/etc/systemd/journald.conf.d/*.conf"))
	for _, f := range append(files, filepath.Join(root, "/etc/systemd/journald.conf")) {
		if b, err := os.ReadFile(f); err == nil && storageRe.Match(b) {
			return false // somebody chose already, volatile included
		}
	}
	return true
}

// SetupJournal makes the journal persistent (capped at 200 MB and 30 days) when JournalNeeded, and reports whether it
// changed anything. With a root (fixtures) it only writes the file.
func SetupJournal(root string, out io.Writer) (bool, error) {
	if !JournalNeeded(root) {
		return false, nil
	}
	p := filepath.Join(root, journalConf)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(p, []byte(journalBody), 0o644); err != nil {
		return false, err
	}
	fmt.Fprintln(out, "wrote", journalConf)
	if root != "" {
		return true, nil
	}
	// restart picks up the setting and creates /var/log/journal; flush moves what the RAM journal already holds
	return true, systemctl(out, [][]string{{"restart", "systemd-journald"}, {"kill", "--kill-whom=main", "-s", "SIGUSR1", "systemd-journald"}})
}
