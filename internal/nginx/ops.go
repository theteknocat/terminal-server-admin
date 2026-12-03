package nginx

import (
	"path/filepath"
	"strings"

	"tsa/internal/shq"
)

// BackupDir holds pre-change copies of vhost files. Kept out of /etc/nginx on purpose:
// `include vhosts.d/*.conf` would pick up stray .conf copies.
const BackupDir = "/var/backups/tsa"

// guard arms undo for every way out of the script: an explicit `restore`, a command failing under set -e, the SSH
// connection dropping, or tsa quitting (the next output hits a closed pipe). Clearing ARMED means the change stands.
func guard(undo string) string {
	return `restore() {
  ARMED=
  set +e
  trap '' HUP INT TERM PIPE
` + undo + `
}
ARMED=1
trap 'if [ -n "$ARMED" ]; then restore; fi' EXIT
trap 'exit 1' HUP INT TERM PIPE
`
}

// putBack copies the backup $BK over $F again, and says so if even that fails.
const putBack = `  if cat "$BK" > "$F"; then echo "Restored"; else echo "Restore FAILED: copy $BK over $F by hand"; fi`

// reloadTail validates the config and reloads nginx; failing either leaves the guard to undo the change.
// Reload only, never restart, and only after `nginx -t` passes.
const reloadTail = `echo "▸ Testing and reloading nginx"
if ! nginx -t; then echo "nginx -t failed, restoring previous state"; exit 1; fi
systemctl reload nginx
ARMED=
echo "nginx reloaded"
`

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
	return "set -e\nB=" + shq.Quote(backupDir) + "\nF=" + shq.Quote(file) + "\nT=" + shq.Quote(to) + `
mkdir -p -m 700 "$B"
if [ -e "$T" ]; then echo "refusing: $T already exists"; exit 1; fi
echo "▸ Renaming the site"
cp -p "$F" "$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
echo "Backed up $F to $B"
` + guard(`  if [ -e "$T" ] && [ ! -e "$F" ]; then mv "$T" "$F" && echo "Restored"; fi`) + `mv "$F" "$T"
echo "Renamed $F -> $T"
` + reloadTail
}

// ApplyScript replaces file's content with newFile (written in place, so owner/mode/SELinux label
// stay put): backup -> write -> nginx -t -> reload, restoring the backup if validation fails.
func ApplyScript(file, newFile, backupDir string) string {
	return "set -e\nB=" + shq.Quote(backupDir) + "\nF=" + shq.Quote(file) + "\nN=" + shq.Quote(newFile) + `
mkdir -p -m 700 "$B"
echo "▸ Saving the site"
BK="$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$F" "$BK"
echo "Backed up $F to $BK"
` + guard(putBack) + `cat "$N" > "$F"
echo "Wrote $F"
` + reloadTail
}

// Base is the file name without directory, for display.
func Base(file string) string { return filepath.Base(file) }

// heredoc embeds text literally in a script (quoted delimiter: no expansion), ending in a newline.
func heredoc(delim, text string) string {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return "<<'" + delim + "'\n" + text + delim + "\n"
}

// extrasScript writes the managed defaults file ($DF) and edits an existing snippet ($SE), keeping backups so the
// caller's restore/cleanup can undo both. Both go in before nginx -t validates the new config.
func extrasScript(defaultsBody, editBody string) string {
	var b strings.Builder
	if defaultsBody != "" {
		b.WriteString(`mkdir -p -m 700 "$B"
if [ -e "$DF" ]; then X="$B/$(basename "$DF").bak-$(date +%Y%m%d-%H%M%S)"; cp -p "$DF" "$X"; DFBK="$X"; else DFNEW=1; fi
cat > "$DF" ` + heredoc("TSA_DEFAULTS_EOF", defaultsBody) + `chmod 644 "$DF"
echo "Wrote $DF (nginx's default request body limit follows php.ini)"
`)
	}
	if editBody != "" {
		b.WriteString(`X="$B/$(basename "$SE").bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$SE" "$X"
SEBK="$X"
cat > "$SE" ` + heredoc("TSA_SNIPPET_EOF", editBody) + `echo "Added the PHP_VALUE line to $SE (backup $SEBK)"
`)
	}
	return b.String()
}

// logMoveFuncs defines mvlogs OLD NEW (move OLD and its rotated copies to the NEW names, refusing to overwrite a
// non-empty file: `nginx -t` creates the new, empty files first) and unmove (undo what mvlogs moved).
const logMoveFuncs = `mvlogs() {
  for f in "$1"*; do
    [ -e "$f" ] || continue
    t="$2${f#"$1"}"
    if [ -s "$t" ]; then echo "refusing to move $f: $t already exists and isn't empty"; return 1; fi
    mv -f "$f" "$t" || return 1
    MOVED="$MOVED$f|$t
"
    echo "Moved log $f -> $t"
  done
}
unmove() {
  [ -n "$MOVED" ] || return 0
  printf '%s' "$MOVED" | while IFS='|' read -r f t; do [ -n "$f" ] && mv -f "$t" "$f"; done || true
  MOVED=
}
`

// SaveScript runs a Plan as one transaction, modelled on add-site.sh:
//
//	backup -> (HTTP-only stage -> nginx -t -> reload -> certbot dry run -> certbot issue)
//	       -> rename -> write final -> nginx -t -> reload
//
// Any failure restores the backup (renaming back, reloading the restored config) and exits non-zero.
// finalTmp/stageTmp are files holding Plan.Final / Plan.Stage. The old certificate is never touched.
func SaveScript(p Plan, finalTmp, stageTmp, snippetTmp, backupDir string) string {
	var b strings.Builder
	b.WriteString("set -e\nB=" + shq.Quote(backupDir) + "\nF=" + shq.Quote(p.File) + "\nT=" + shq.Quote(p.NewFile) + "\nN=" + shq.Quote(finalTmp) + "\n")
	b.WriteString("SN=" + shq.Quote(p.Snippet) + "\nSNT=" + shq.Quote(snippetTmp) + "\nCREATED=\nMOVED=\nDFNEW=\nDFBK=\nSEBK=\nDF=" + shq.Quote(DefaultsPath) + "\nSE=" + shq.Quote(p.EditPath) + "\n")
	b.WriteString(logMoveFuncs)
	b.WriteString(`mkdir -p -m 700 "$B"
if [ "$T" != "$F" ] && [ -e "$T" ]; then echo "refusing: $T already exists"; exit 1; fi
echo "▸ Backing up the current site"
BK="$B/$(basename "$F").bak-$(date +%Y%m%d-%H%M%S)"
cp -p "$F" "$BK"
echo "Backed up $F to $BK"
` + guard(`  echo "Restoring the previous configuration"
  unmove
  if [ "$T" != "$F" ]; then rm -f "$T"; fi
  if [ -n "$CREATED" ]; then rm -f "$SN"; fi
  if [ -n "$DFNEW" ]; then rm -f "$DF"; elif [ -n "$DFBK" ]; then cp -p "$DFBK" "$DF"; fi
  if [ -n "$SEBK" ]; then cp -p "$SEBK" "$SE"; fi
  if cp -p "$BK" "$F"; then echo "Restored"; else echo "Restore FAILED: copy $BK over $F by hand"; fi
  if nginx -t; then systemctl reload nginx; fi`))
	if p.NeedCert {
		d := ""
		for _, n := range p.Names { // one name for a subdomain, two with www
			d += "-d " + shq.Quote(n) + " "
		}
		d = strings.TrimSpace(d)
		cb := "certbot certonly --non-interactive --webroot -w " + shq.Quote(p.Acme) + " --cert-name " + shq.Quote(p.CertName)
		if p.Expand {
			cb += " --expand"
		}
		cb += " " + d
		b.WriteString("S=" + shq.Quote(stageTmp) + `
echo "▸ Updating the HTTP site for the new names"
cat "$S" > "$F"
echo "Updated the HTTP server block for the new names"
if nginx -t; then systemctl reload nginx && echo "nginx reloaded"; else echo "nginx -t failed"; restore; exit 1; fi
echo "▸ Checking the certificate (dry run)"
if ! ` + cb + ` --dry-run; then echo "Dry run failed: no certificate was issued"; restore; exit 1; fi
echo "▸ Issuing the certificate"
if ! ` + cb + `; then echo "Certificate issuance failed"; restore; exit 1; fi
`)
	}
	b.WriteString("echo \"▸ Saving the site\"\n")
	b.WriteString(extrasScript(p.DefaultsBody, p.EditBody))
	b.WriteString(`if [ -n "$SN" ] && [ ! -e "$SN" ]; then CREATED=1; cat "$SNT" > "$SN"; chmod 644 "$SN"; echo "Created snippet $SN"; fi
if [ "$T" != "$F" ]; then mv "$F" "$T"; echo "Renamed $F -> $T"; fi
cat "$N" > "$T"
echo "Wrote $T"
echo "▸ Testing and reloading nginx"
if nginx -t; then
`)
	for _, m := range p.LogMoves { // nginx keeps writing to the renamed file until the reload reopens it by the new path
		b.WriteString("  mvlogs " + shq.Quote(m.From) + " " + shq.Quote(m.To) + ` || { restore; exit 1; }` + "\n")
	}
	b.WriteString(`  systemctl reload nginx
  ARMED=
  echo "nginx reloaded"
else echo "nginx -t failed"; restore; exit 1; fi
`)
	return b.String()
}
