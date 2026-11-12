package sample

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	unitDir = "/etc/systemd/system"
	offFile = "/etc/tsa/sampler-off" // exists = the user removed the timer; Ensure leaves it alone
	binPath = "/usr/local/bin/tsa"
	service = `[Unit]
Description=tsa health sample

[Service]
Type=oneshot
ExecStart=/usr/local/bin/tsa --sample
`
	timer = `[Unit]
Description=tsa health sample every minute

[Timer]
OnCalendar=*:*:00
AccuracySec=1s

[Install]
WantedBy=timers.target
`
)

// Install writes the service + timer units and enables the timer. With a root (fixtures) it only writes the files.
// The units run /usr/local/bin/tsa, so install the binary there first.
func Install(root string, out io.Writer) error {
	dir := filepath.Join(root, unitDir)
	_, had := os.Stat(filepath.Join(dir, "tsa-sample.timer"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, body := range map[string]string{"tsa-sample.service": service, "tsa-sample.timer": timer} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(out, "wrote", filepath.Join(unitDir, name))
	}
	_ = os.Remove(filepath.Join(root, offFile))
	if root != "" {
		return nil
	}
	_, _ = exec.Command("restorecon", "-R", unitDir).Output() // best effort: SELinux label
	steps := [][]string{{"daemon-reload"}, {"enable", "--now", "tsa-sample.timer"}}
	if had == nil { // replacing a running timer: restart it so the new schedule applies
		steps = append(steps, []string{"restart", "tsa-sample.timer"})
	}
	return systemctl(out, steps)
}

// Remove stops and disables the timer and deletes the units (collected samples stay in /var/lib/tsa).
func Remove(root string, out io.Writer) error {
	if root == "" {
		_ = systemctl(out, [][]string{{"disable", "--now", "tsa-sample.timer"}}) // already gone is fine
	}
	for _, name := range []string{"tsa-sample.timer", "tsa-sample.service"} {
		p := filepath.Join(root, unitDir, name)
		if err := os.Remove(p); err == nil {
			fmt.Fprintln(out, "removed", filepath.Join(unitDir, name))
		}
	}
	_ = os.MkdirAll(filepath.Join(root, filepath.Dir(offFile)), 0o755)
	_ = os.WriteFile(filepath.Join(root, offFile), nil, 0o644)
	if root != "" {
		return nil
	}
	return systemctl(out, [][]string{{"daemon-reload"}})
}

func systemctl(out io.Writer, steps [][]string) error {
	for _, a := range steps {
		cmd := exec.Command("systemctl", a...)
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("systemctl %v: %w", a, err)
		}
		fmt.Fprintln(out, "systemctl", a[0], "ok")
	}
	return nil
}

// Ensure keeps the timer in place on launch and returns what it did ("installed", "updated" or ""). It only acts when
// exe is the installed binary (so test builds in /tmp change nothing) and the user has not removed the timer on purpose.
// It installs when the units are missing and rewrites them when they differ from this build's (a new schedule, say).
// The sampler code itself needs no update step: the timer starts /usr/local/bin/tsa fresh every minute.
func Ensure(root, exe string, out io.Writer) (string, error) {
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	if exe != binPath {
		return "", nil
	}
	if _, err := os.Stat(filepath.Join(root, offFile)); err == nil {
		return "", nil
	}
	cur, err := os.ReadFile(filepath.Join(root, unitDir, "tsa-sample.timer"))
	if err != nil {
		return "installed", Install(root, out)
	}
	svc, _ := os.ReadFile(filepath.Join(root, unitDir, "tsa-sample.service"))
	if string(cur) == timer && string(svc) == service {
		return "", nil
	}
	return "updated", Install(root, out)
}
