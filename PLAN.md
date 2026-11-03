# Plan: terminal-server-admin

A slick TUI to run on the server for the routine vhost / TLS / PHP chores. Server facts are in
`CLAUDE.md` — read that first. Scope is deliberately small: this one server, nginx + certbot + PHP-FPM.
Not a Webmin replacement.

## Decisions to confirm with the user at session start

1. **Language: Go + Bubble Tea / Lip Gloss / Bubbles** (recommended). One static binary, cross-compiled
   here and `scp`'d to the server: no runtime or deps on a 765 MB box with full swap and Python 3.9.
   Go isn't installed on this workstation (`brew install go`; linuxbrew is present). Alternative: Python
   Textual — faster to write, but needs a venv + pip on the server.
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

1. **Dashboard** — table of vhosts: domain, enabled/disabled, type (static / PHP / proxy / redirect),
   cert days-left (colour-coded, <30d amber, <14d red), webroot exists?. Header strip: nginx, php-fpm,
   mariadb, docker, fail2ban, `certbot-renew.timer` active/inactive; latest backup file age
   (`/var/backups/db`, incl. `umami/`). Keybinds on a selected site open the screens below.
2. **Vhosts**
   - Add site: port the logic of `/var/home/peter/Server Management/add-site.sh` (domain validation, www
     handling 1/2/3, DNS pre-check, HTTP-only vhost -> certbot webroot -> full vhost, PHP yes/no). That
     script is the spec; keep its behaviour, drop its `read` prompts for TUI forms.
   - Enable/disable (rename + `nginx -t` + reload), view config (read-only pager), edit in the built-in
     editor, then diff review + validate+reload through the safe-write flow.
   - Handle unreadable files (`stats.peter-epp.dev.conf` is 600 root): show "needs sudo" and read via
     `sudo cat` on request.
3. **Certs**
   - List: from served-cert probe (no root) and/or `sudo certbot certificates` (allowlisted, passwordless).
   - Actions: dry-run renew (`sudo certbot renew --dry-run`), renew one (`sudo certbot renew --cert-name X`
     — add `--force-renewal` only behind an extra confirm; Let's Encrypt rate limits), show renew-timer
     next run (`systemctl list-timers certbot-renew.timer`), reload nginx after.
   - Do NOT run `certbot --nginx` (this setup is `certonly --webroot`; the nginx plugin would rewrite
     hand-edited configs).
4. **PHP settings** (the part you asked about — see next section).
5. **Logs** — tail nginx access/error (`sudo tail` is allowlisted for `/var/log/nginx/*`), php-fpm
   `/var/log/php-fpm/www-error.log` and `www-slow.log` (check read perms), with a text filter.

Later (not MVP): SELinux denial viewer (`ausearch -m avc`, root), firewall view (allowlisted
`firewall-cmd --list-all`), fail2ban bans, DB list/backup freshness, Umami compose status
(`docker` needs root), btop launcher.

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

## Suggested structure (Go)

```text
cmd/tsa/main.go            flags: --root DIR (fixture), --dry-run, --version
internal/sys/              run commands, sudo wrapper, file read/write-with-backup, dry-run switch
internal/nginx/            vhost parse (lightweight: server_name, root, listen, php?, proxy_pass, cert path,
                           tsa-managed blocks), render (port of add-site.sh templates), test/reload
internal/certs/            probe expiry, parse `certbot certificates`, renew
internal/php/              read effective ini, managed PHP_VALUE block, global drop-in
internal/ui/               bubbletea models per screen, shared lipgloss theme
testdata/                  fixture vhosts copied from the server (strip nothing secret — vhosts have none)
```

Keep the nginx parser tiny (line/regex-based over this repo's own known patterns), not a full nginx
grammar. Unknown constructs -> show raw, don't rewrite.

## Build order

1. Skeleton + dashboard, read-only against fixtures, then against the live server (read paths only).
2. Certs screen (read + dry-run renew).
3. Vhost enable/disable + safe-write pipeline (user runs it for the first time themselves).
4. PHP settings + `client_max_body_size` pairing, verified on a throwaway test vhost first.
5. Add-site wizard (port of `add-site.sh`; keep the script as the reference until parity).
6. Logs screen, polish, `Makefile` (`make deploy` = cross-compile + `scp` to `peter:/tmp/tsa`; user then
   runs `sudo install -m755 -o root -g root /tmp/tsa /usr/local/bin/tsa` themselves).

## Testing

- Unit tests: vhost parse/render round-trip on `testdata/` (including the managed-block rewrite
  idempotency), cert-output parsing, ini value pairing.
- Real-server write paths are verified by the user in their own tty. Report them as unverified until then.

## Open questions

- Where is the PHP limit currently set (`php --ini`), and do FPM and CLI agree?
- Does anything intentionally rely on the 1 MB nginx body limit? (Unlikely, but check before raising.)
- Wanted: color theme preference, and whether `btop` should be launchable from inside the app.

## Status (2026-11-02)

Verified on the real server (by the user): sites settings form (upload fence set/clear, enable/disable, forced and dry-run
cert renewal), the new-site wizard (`n` on Sites; subdomain create with cert issue), and subdomain rename with cert issue.
Manual vhost edit in the TUI (HSTS fix on peter-epp.dev) also worked.

Still UNVERIFIED on the server: canonical redirect blocks on an apex domain, the wizard's failure/cleanup paths, and the
spa-api and laravel templates on a real nginx 1.20.1 (try on a throwaway vhost first).
Deferred: PHP ini values via PHP_VALUE (verify mechanism on a throwaway vhost first), custom-block include file.
Logs screen (nginx access + error merged; filters, live follow, detail view) is built, UNVERIFIED on the server. php-fpm and certbot logs are not included yet (their files need root to read and weren't inspected).

Site types are snippets (static/drupal/laravel/php/spa-api in /etc/nginx/snippets). drupal.conf is the user's own and is never
generated or overwritten.
nginx 1.20.1 has no `add_header_inherit`: a location with its own `add_header` drops the server-level ones, so HSTS must be
repeated there (the spa-api template does; peter-epp.dev's vhost was fixed by hand).

## Future refinements

- Mouse support alongside the keyboard: click sidebar items, rows, form fields, radios and buttons; wheel scrolling in lists, pager and editor (Bubble Tea `tea.WithMouseCellMotion`). Keyboard stays fully functional (SSH terminals vary).
