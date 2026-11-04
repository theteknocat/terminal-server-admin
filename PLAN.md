# Plan: terminal-server-admin

A slick TUI to run on the server for the routine vhost / TLS / PHP chores. Server facts are in
`CLAUDE.md` — read that first. Scope is deliberately small: this one server, nginx + certbot + PHP-FPM.
Not a Webmin replacement.

## Decisions to confirm with the user at session start

1. **Language: Go + Bubble Tea / Lip Gloss / Bubbles.** DECIDED and in use (Go 1.27, Bubble Tea v1). One static
   binary, cross-compiled here and `scp`'d to the server: no runtime or deps on a 765 MB box with full swap and
   Python 3.9.
2. **Runs on the server as root** (`sudo tsa`, one interactive password at launch, in an SSH tty). Binary is
   installed system-wide at `/usr/local/bin/tsa` (root:root 755). Full management TUI, not a status viewer.
   Refuses to start unless euid 0, except with `--dry-run` or `--root DIR` (fixture mode).
3. **Per-site PHP settings via nginx, not pool splits** (see below).

## Constraints that shape the design

- The app runs as root (launched via `sudo tsa`), so it calls `nginx -t`, `systemctl`, `certbot` and writes
  files directly: no per-command `sudo`, no mid-session re-prompt. No password handling in-app.
  Because everything is privileged, `--dry-run` and the backup/diff/confirm pipeline are the safety net.
  Nothing hands the terminal over: editing uses the built-in editor, commands stream into the TUI.
- Read-only things work without root (reading most vhosts, service status via `systemctl is-active`,
  TLS expiry via dialing 127.0.0.1:443 with SNI). Prefer these so the dashboard needs no password.
- SELinux Enforcing: files written under `/etc/nginx` keep the right label if created by `install`/`tee`
  in place; after writing anywhere else run `restorecon`. Don't touch ports/booleans.
- Every config write: backup (`<file>.bak-<timestamp>` in `/var/backups/tsa/`, not next to the file —
  nginx `include vhosts.d/*.conf` could pick up stray `.conf` copies) -> show diff -> confirm ->
  write -> `sudo nginx -t` -> restore on failure -> `sudo systemctl reload nginx`.
- Include globs: confirm what `nginx.conf` includes (`vhosts.d/*.conf` assumed). Disabled = rename to
  `.conf.disabled` (existing convention for lechiencollars.ca).

## MVP screens

1. **Overview** — BUILT as four cards (Health, Usage, System information, Sites & certificates). Health lists
   service states (nginx, php-fpm, mariadb, docker, fail2ban, `certbot-renew.timer`), certs expiring under 30 days,
   unreadable vhosts and missing webroots. Sites shows domain, enabled state, type and cert days-left (colour-coded).
   The latest-backup-age idea was not built.
2. **Vhosts**
   - Add site: port the logic of `/var/home/peter/Server Management/add-site.sh` (domain validation, www
     handling 1/2/3, DNS pre-check, HTTP-only vhost -> certbot webroot -> full vhost, PHP yes/no). That
     script is the spec; keep its behaviour, drop its `read` prompts for TUI forms.
   - Enable/disable (rename + `nginx -t` + reload), view config (read-only pager), edit in the built-in
     editor, then diff review + validate+reload through the safe-write flow.
   - Unreadable files (`stats.peter-epp.dev.conf` is 600 root) only matter off-server: the app runs as root, so it
     reads them directly, and unreadable ones show as a per-site error instead of crashing.
3. **Certs**
   - List: from served-cert probe (no root) and/or `sudo certbot certificates` (allowlisted, passwordless).
   - Actions: dry-run renew (`sudo certbot renew --dry-run`), renew one (`sudo certbot renew --cert-name X`
     — add `--force-renewal` only behind an extra confirm; Let's Encrypt rate limits), show renew-timer
     next run (`systemctl list-timers certbot-renew.timer`), reload nginx after.
   - Do NOT run `certbot --nginx` (this setup is `certonly --webroot`; the nginx plugin would rewrite
     hand-edited configs).
4. **PHP settings** (the part you asked about — see next section).
5. **Logs** — BUILT for nginx access + error: merged newest-first list, two lines per entry, always filtered to one
   site (grouped by vhost, see Status), source/status/444/text filters, live follow, detail view. Still to do:
   php-fpm `/var/log/php-fpm/www-error.log` and `www-slow.log` and certbot's log (root-only; not inspected yet), and
   per-site log files (next section).

Later (not MVP): SELinux denial viewer (`ausearch -m avc`, root), firewall view (allowlisted
`firewall-cmd --list-all`), fail2ban bans, DB list/backup freshness, Umami compose status
(`docker` needs root), btop launcher.

## Per-site log files (BUILT 2026-11-03, UNVERIFIED on the server)

Why: today every vhost logs into the one `access.log` / `error.log`. The Logs screen has to guess the site from
`$host` and group names (www, subdomains, strays) to cope, and a vhost rename splits its history across two
hostnames. Giving each vhost its own files makes the site the file, and a rename keeps the history together.

Decisions (user, 2026-11-03):

- Each vhost logs to `/var/log/nginx/<domain>.access.log` and `<domain>.error.log`, where `<domain>` is the vhost's
  CURRENT main domain. A rename changes the directives AND renames the files, so the names on disk always match the
  site and nobody reading the server directly is confused. More code is accepted for that clarity.
- The main `access.log` / `error.log` stay as they are and keep `$host` in `log_format main`: they receive whatever
  no vhost handles (default server, failed TLS handshakes, probes for names no vhost serves).
- Per-site files use the same `main` format (with `$host`) so the Logs screen's HOST column still tells `www`
  from `api` inside one site.
- No second copy into the main log (it would double the writes on a small box).

As built: saving a site in the settings form (ctrl+s; the save button is enabled because the config text changes) adds the
fences, or renames them and moves the files when the domain changes. The new-site wizard writes them from the start.
The Logs screen reads every `<domain>.access.log` / `<domain>.error.log` and groups its entries by the file's site, so a
renamed site keeps its history (older hostnames show whole, in amber, in the HOST column). A hand-written
`access_log`/`error_log` in a vhost makes the form leave logging alone. There is deliberately no way to switch per-site
logs off again (user decision, 2026-11-03).

Pieces (the original plan):

1. Managed fence `# tsa:begin logs` / `# tsa:end logs` in EVERY server block of a vhost (port-80 ACME block, redirect
   block, main block), holding the two directives. Same engine as the canonical/upload/type fences; damaged or
   multi-block files stay refused.
2. New-site wizard and its templates write the fence from the start. The wizard's failure cleanup must not leave
   stray log files.
3. Rename: rewrite the fence, then move the files. Order matters because nginx holds the old files open and `nginx -t`
   creates missing log files: write conf -> `nginx -t` -> move current + rotated files (`<old>.access.log`,
   `.log-YYYYMMDD`, `.log.N`, `.gz`) to the new names, replacing a target only if it is empty (otherwise stop and
   say so) -> reload. nginx keeps writing to the renamed inode until the reload reopens by the new path, so nothing
   is lost. A failed reload or `nginx -t` restores the conf and moves the files back. Goes through the staged
   `SaveScript` like the cert re-issue already does.
4. Logs reader: `Feed` loads many files. A file's site comes from the vhost that names it in `access_log` /
   `error_log` (so a hand-edited path still works); the main log keeps the host-based grouping. Rotated copies use the
   same `.log-*` / `.log.N` globbing, per file name. The site picker lists vhosts by main domain as now.
5. Existing vhosts: a per-site action ("Give this site its own logs": diff, apply, reload). Old lines stay in the main
   log; only new traffic goes to the new files. `ai-for-dummies.info` belongs to a separate project session: leave it
   alone unless asked.
6. Disable keeps the logs. Deleting a site (not built yet, see Future refinements) deletes its logs with it.

To verify first (read-only, then on a throwaway vhost with the user present):

- CONFIRMED (read-only, 2026-11-03): `/etc/logrotate.d/nginx` rotates `/var/log/nginx/*.log` (daily, 10 kept,
  compressed, `create 0640 nginx root`, USR1 to nginx), so the per-site files rotate with no extra config. The rotated
  naming (`-YYYYMMDD` or `.1`) is unconfirmed; the reader and the rename script handle both.
- Does `nginx -t` create the files, and what SELinux label do new files in `/var/log/nginx` get (nginx must be able
  to write them)?
- A server-level `access_log` replaces the inherited one, `error_log` is allowed per server block: confirm on nginx
  1.20.1.

## Per-site PHP settings — is it a big change? No.

Current state: one shared pool `www` as `webuser` (deliberate; do not split). CLI `php` reports
`upload_max_filesize=500M`, `post_max_size=508M`, `memory_limit=512M`, `max_execution_time=0`
(CLI values — FPM may differ; the build session should confirm the FPM values with a temporary
`phpinfo()` via `sudo -u webuser` in a throwaway vhost path, or `php-fpm -tt`/pool config, and find where
they're set: `php --ini`).

**Finding:** no `client_max_body_size` anywhere in the readable nginx config (INFERRED from grep; `nginx -T`
needs root). nginx's default is **1 MB**, so web uploads over 1 MB get a 413 before PHP sees them,
regardless of the 500M PHP limits. Worth verifying and fixing as the first real use of this tool.

Mechanism (VERIFY FIRST, then rely on it): per-vhost overrides without touching the pool, using PHP-FPM's
`PHP_VALUE`/`PHP_ADMIN_VALUE` FastCGI params:

- `fastcgi_param` inheritance gotcha: a `fastcgi_param` set at server level is NOT inherited into a
  `location` that defines its own `fastcgi_param`s — and both `snippets/drupal.conf` and the Slim vhost do.
  So don't add the param at server level.
- Clean approach: in each PHP location (edit `snippets/drupal.conf` once, and the peter-epp.dev API
  location) add one line `fastcgi_param PHP_VALUE $site_php_value;`. Then each vhost's `server {}` block
  holds a TUI-managed block:
  ```nginx
  # tsa:begin php
  set $site_php_value "upload_max_filesize=64M\npost_max_size=64M\nmemory_limit=256M\nmax_execution_time=120";
  client_max_body_size 64M;
  # tsa:end php
  ```
  Variables in `fastcgi_param` values are supported; `\n` escapes in quoted nginx strings should give the
  newline PHP_VALUE needs — VERIFY with a test vhost + `phpinfo()`/`ini_get` before building on it.
- This works for mementopoodles.ca vs lechiencollars.ca even though they share a docroot and the Drupal
  snippet, because they have separate vhost files.
- `PHP_VALUE` can be overridden by `ini_set()` in code; `PHP_ADMIN_VALUE` can't. Offer a per-setting
  toggle, default `PHP_VALUE`.
- Only `PHP_INI_PERDIR`-or-looser settings work this way (upload_max_filesize, post_max_size,
  memory_limit, max_execution_time, max_input_vars, display_errors, date.timezone...). Not
  `opcache.*` (system-level) and not pool settings (`pm.max_children`), which stay global.
- Tied pair: the TUI exposes ONE "max upload size" field that sets `upload_max_filesize`, `post_max_size`
  (+ a few MB headroom) and nginx `client_max_body_size` together, and warns when they disagree.
- Marker comments (`tsa:begin/end`) let the app rewrite only its own block and leave hand edits alone.
- Fallback if nginx approach misbehaves: `.user.ini` in the docroot (PHP-FPM honours it, cached
  `user_ini.cache_ttl`=300 s default; per-directory, so awkward for the Drupal multisite shared docroot).

Global defaults screen: edit a drop-in `/etc/php.d/99-tsa.ini` (root write) for server-wide values +
`sudo systemctl reload php-fpm`. Show effective value, source (global / site override) per setting.

## Structure (Go, as built)

```text
cmd/tsa/main.go     flags: --demo, --root DIR (fixtures), --dry-run; refuses non-root otherwise
internal/sys/       command runner (streamed), metrics, DNS check, demo runner
internal/nginx/     vhost.go parser; managed.go (fences, names/root/cert rewrites, BuildPlan); snippets.go (site-type
                    snippets + templates); ops.go (safe write, staged SaveScript); newsite.go (BuildNewSite,
                    NewSiteScript); logfmt.go (adds $host to log_format)
internal/certs/     expiry probe, `certbot certificates` parser
internal/logs/      access/error parsers, file + rotation + tail reader (Feed), demo feed
internal/ui/        app.go (model, keys, jobs), view.go, screens.go, form.go (site settings), newsite.go (wizard),
                    editor.go (built-in editor with flagged error line), pager.go, logs.go (Logs screen),
                    help.go, source.go (real / fixture / demo data), theme.go
testdata/           fixture vhosts and logs copied from the server
```

Not created: `internal/php` (PHP settings are deferred). The nginx parser stays tiny (line/regex-based over this
repo's own patterns), not a full grammar. Unknown constructs are shown raw, never rewritten.

## Build order

1. DONE: skeleton, Overview, read-only against fixtures and the live server.
2. DONE: Certs screen (list, renew, dry-run).
3. DONE: enable/disable, safe-write pipeline, manual edit, per-site settings form, user-verified on the server.
4. DEFERRED: PHP settings + `client_max_body_size` pairing, verified on a throwaway vhost first.
5. DONE: new-site wizard (port of `add-site.sh`; the script remains the reference; the app's www handling is a
   deliberate variation and must not be changed).
6. DONE for nginx: Logs screen. NEXT: per-site log files, then php-fpm and certbot logs. Deploy is manual: `go build`,
   `scp` to `peter:/tmp/tsaNN` (a new name each time, `scp` cannot overwrite a running binary), then the user runs
   `sudo /tmp/tsaNN` or installs it to `/usr/local/bin/tsa` themselves. There is no Makefile.

## Testing

- Unit tests: vhost parse/render round-trip on `testdata/` (including the managed-block rewrite
  idempotency), cert-output parsing, ini value pairing.
- Real-server write paths are verified by the user in their own tty. Report them as unverified until then.

## Open questions

- Where is the PHP limit currently set (`php --ini`), and do FPM and CLI agree?
- Does anything intentionally rely on the 1 MB nginx body limit? (Unlikely, but check before raising.)
- Wanted: color theme preference, and whether `btop` should be launchable from inside the app.

## Status (2026-11-03)

Verified on the real server (by the user): sites settings form (upload fence set/clear, enable/disable, forced and dry-run
cert renewal), the new-site wizard (`n` on Sites; subdomain create with cert issue), subdomain rename with cert issue,
manual vhost edit (HSTS fix on peter-epp.dev), the editor's failed-save handling (text kept, offending line flagged in
red, nginx's error shown above the hints), and the Logs screen including `H`, which added `$host` to `log_format main`
through the diff + safe-write pipeline (access lines now carry the site).

Logs screen, as built: newest first; always one site selected (default: first alphabetically, never an address or
catch-all); `s` opens a site picker; `L` live follow (poll every 2 s), `r` reload; filters for access/error, 2xx-5xx, `d`
for 444 (connection dropped on purpose), text search; ctrl+arrows page and jump (terminals can't send the Mac Cmd key);
Enter opens labelled details. Grouping: a vhost's names and any other subdomain of its main domain sit under that
domain, with a HOST column (`-`, `www`, `api`, ...) that is amber when no vhost defines the hostname; hosts under domains
no vhost covers merge into `(other hosts)`; `_` shows as `(malformed requests)`, `0.0.0.0:443` as `(no vhost)`, bare IPs
as `(by IP)`. Status markers on the site list fade after a few seconds; failed cert renewals persist.

Findings: `peter-epp.dev`, `mementopoodles.ca` and `princessfarms.com` all have wildcard DNS A records pointing at the
server, so scanners reach any made-up subdomain (those hit the default server and get a 444). `princessfarms.com` is no
longer hosted but its DNS still points here: remove its records at name.com (user's call).

Still UNVERIFIED on the server: canonical redirect blocks on an apex domain, the wizard's failure/cleanup paths, and the
spa-api and laravel templates on a real nginx 1.20.1 (try on a throwaway vhost first).
Deferred: PHP ini values via PHP_VALUE (verify mechanism on a throwaway vhost first), custom-block include file.
Left on the server from testing, untouched until the user asks: the `foobaz` site and cert, the `foobar` cert and webroot.

Site types are snippets (static/drupal/laravel/php/spa-api in /etc/nginx/snippets). drupal.conf is the user's own and is never
generated or overwritten.
nginx 1.20.1 has no `add_header_inherit`: a location with its own `add_header` drops the server-level ones, so HSTS must be
repeated there (the spa-api template does; peter-epp.dev's vhost was fixed by hand).

## Future refinements

- Per-site log files: verify on the server (section above), then php-fpm and certbot logs in the Logs screen.
- Site deletion (never built, not in the original plan; user wants it, 2026-11-03). Proposed: a destructive action on
  a site, behind a confirmation that makes you type the domain. It backs the vhost up to `/var/backups/tsa`, removes the
  vhost file, deletes the site's `<domain>.access.log` / `<domain>.error.log` and their rotated copies (decided), then
  `nginx -t` and reload, restoring the vhost if the test fails. To decide before building: whether to also offer
  `certbot delete --cert-name` (the rename flow leaves old certs behind, so likely yes, as a separate unticked option) and
  the webroot, which defaults to being kept because mementopoodles.ca and lechiencollars.ca share one docroot and the
  files may hold the only copy of a site. Snippets are never deleted: other sites may include them. Disabled vhosts
  (`.conf.disabled`) and the leftover `foobar` test cert/webroot are the first things it would clean up.
- Mouse support alongside the keyboard: click sidebar items, rows, form fields, radios and buttons; wheel scrolling in lists, pager and editor (Bubble Tea `tea.WithMouseCellMotion`). Keyboard stays fully functional (SSH terminals vary).
