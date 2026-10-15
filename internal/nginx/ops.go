package nginx

import (
	"path/filepath"
	"strings"
)

// BackupDir holds pre-change copies of vhost files. Kept out of /etc/nginx on purpose:
// `include vhosts.d/*.conf` would pick up stray .conf copies.
const BackupDir = "/var/backups/tsa"

func sq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// reloadTail validates the config and reloads nginx; on failure it runs undo and exits non-zero.
// Reload only, never restart, and only after `nginx -t` passes.
func reloadTail(undo string) string {
	return `if nginx -t; then
  systemctl reload nginx && echo "nginx reloaded"
else
  echo "nginx -t failed, restoring previous state"
` + undo + `
  echo "Restored"
  exit 1
fi
`
}

// ToggleTarget is the path a vhost file is renamed to when enabled/disabled
// (disabled convention: <domain>.conf.disabled).
func ToggleTarget(file string, enable bool) string {
	if enable {
		return strings.TrimSuffix(file, ".disabled")
	}
	return file + ".disabled"
}

// ToggleScript renames file to its enabled/disabled twin: backup -> rename -> nginx -t -> reload,
// reverting the rename if validation fails.
func ToggleScript(file string, enable bool, backupDir string) string {
	to := ToggleTarget(file, enable)
	return "set -e\nB=" + sq(backupDir) + "\nF=" + sq(file) + "\nT=" + sq(to) + `
mkdir -p -m 700 "$B"
if [ -e "$T" ]; then echo "refusing: $T already exists"; exit 1; fi
cp -p "$F" "$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
echo "Backed up $F to $B"
mv "$F" "$T"
echo "Renamed $F -> $T"
` + reloadTail(`  mv "$T" "$F"`)
}

// ApplyScript replaces file's content with newFile (written in place, so owner/mode/SELinux label
// stay put): backup -> write -> nginx -t -> reload, restoring the backup if validation fails.
func ApplyScript(file, newFile, backupDir string) string {
	return "set -e\nB=" + sq(backupDir) + "\nF=" + sq(file) + "\nN=" + sq(newFile) + `
mkdir -p -m 700 "$B"
BK="$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$F" "$BK"
echo "Backed up $F to $BK"
cat "$N" > "$F"
echo "Wrote $F"
` + reloadTail(`  cat "$BK" > "$F"`)
}

// Base is the file name without directory, for display.
func Base(file string) string { return filepath.Base(file) }
