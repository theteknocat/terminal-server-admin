# Plan: terminal-server-admin

A slick TUI to run on the server for the routine vhost / TLS / PHP chores. Server facts are in
`CLAUDE.md` — read that first. Scope is deliberately small: this one server, nginx + certbot + PHP-FPM.
Not a Webmin replacement.

## Decisions to confirm with the user at session start

1. **Language: Go + Bubble Tea / Lip Gloss / Bubbles.** DECIDED and in use (Go 1.27, Bubble Tea v2 since 0.10.0). One static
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
  `.conf.disabled` (existing convention for kennel.example.com).

## MVP screens

1. **Overview** — BUILT as four cards (Health, Usage, System information, Sites & certificates); the pane scrolls when they do
   not fit. Health shows the recorded 24 h history and its notable events (see "Still to build", server health); it no longer
   lists service or certificate problems (the status strip shows services). Sites & certificates (2026-11-11): the summary,
   then one row per site with a ✔/⚠/✖ mark, the name and the certificate bar; a problem (certificate due or about to
   expire, webroot missing, unreadable vhost) gets a message line under the site; problem sites first, disabled ones dim and last.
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
4. **PHP Settings** — BUILT as a read-only overview of the installed PHP (version, key php.ini values with PHP's own
   default shown when a key is unset, loaded extensions). `e` opens a small form for the common server-wide defaults
   (memory, upload and input size, execution and input time, input vars, max file uploads, timezone, display errors); only
   fields you change are edited in `/etc/php.ini` (the commented line is activated, else the value is appended). Its
   "Edit php.ini" button opens the whole file in the built-in editor. Every save is a diff review, then backup, write, a
   check (the file must not add PHP startup errors; `php-fpm -t`), then a graceful `systemctl reload php-fpm`, restoring
   the backup on any failure. Per-site overrides are in the next section.
5. **Logs** — BUILT for nginx access + error: merged newest-first list, one line per entry (a second line only when the
   message or the referer/user agent needs it, so entries per screen vary), columns two spaces apart, always filtered to
   one log chosen with `l` (the filter reads "log:", since not every log is a site; sites are grouped by vhost, see Status), source/status/444/text filters, live follow, detail view. Loading is per site and
   paged: only the selected site's files (plus matching lines of the shared logs, found by reading them backwards in chunks
   and prefiltering raw lines) load, 200 entries at a time, more as you scroll (loading note at the bottom); the header shows
   the on-screen range of the site's total (counted in the background, follows the filters). The picker also offers two
   server-wide logs, read whole: `(php-fpm)` (`/var/log/php-fpm/error.log`, the FPM master's own messages: restarts, pm.max_children
   warnings; `d` hides notices) and `(certbot)` (`/var/log/letsencrypt/letsencrypt.log` with its tracebacks, rotated copies
   included; `d` hides the debug lines, hidden by default). Facts from the real server: there is no `www-error.log` and the slow
   log is not active (`request_slowlog_timeout` is unset), so PHP errors in sites come through nginx's error log as "PHP message".
   Level names are shortened (`warn`, `crit`) to fit the status column; php-fpm and certbot rows have no client column; messages
   are whitespace-trimmed. Per-site log files: next section. Decided against (2026-11-05): certbot lines shown inside a site's own view (the certbot log picker entry is enough).

Later (not MVP): see "Still to build" at the end. (The firewall view and fail2ban bans from this list are built.)

## Per-site log files (BUILT 2026-11-03, user-verified on all vhosts)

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

## Per-site PHP settings (BUILT 2026-11-04; mechanism VERIFIED on foobaz 2026-11-05)

Facts, read-only on the server (2026-11-04): ONE shared pool `www` as `webuser` (deliberate; never split), `pm.max_children = 6`.
The pool sets no memory/upload ini values, so PHP-FPM uses `/etc/php.ini`: `upload_max_filesize=64M`, `post_max_size=72M`,
`memory_limit=256M`, `max_execution_time=30` (the CLI shows 0), `max_input_vars` default 1000. `/etc/php.d/` only holds module
inis. nginx has `client_max_body_size 64M` in the marina.example.com and peter-epp.dev vhosts and nothing else (default 1 MB).
`conf.d/*.conf` and `vhosts.d/*.conf` are both included.

Mechanism (verify on a throwaway PHP vhost before relying on it): per-vhost overrides via the FastCGI param `PHP_VALUE`, no
pool changes. nginx expands `\n` in a quoted string to a newline, which PHP_VALUE needs between settings.

- `fastcgi_param` inheritance gotcha: a `fastcgi_param` at server level is NOT inherited into a `location` that defines its own,
  and every PHP location here does. So the param line goes INTO the PHP locations and takes its value from a variable.
- Each PHP vhost's main server block gets a managed fence that sets the variable (an undefined variable is an `nginx -t`
  error, so every vhost that includes a snippet using it must define it, even empty):

  ```text
  # tsa:begin php
  set $site_php_value "upload_max_filesize=64M\npost_max_size=72M\nmemory_limit=256M";
  # tsa:end php
  ```

- The line `fastcgi_param PHP_VALUE $site_php_value;` goes in the generated snippets' PHP locations (templates, from now on),
  and BY HAND, once, in the two places the app never writes: the user's own `snippets/drupal.conf` and the hand-written
  `location @api` in peter-epp.dev. Order matters: re-save every PHP vhost first (so each defines the variable), then add the line.
- Works for marina.example.com vs kennel.example.com although they share a docroot and the Drupal snippet (separate vhosts).
- `PHP_VALUE` can be overridden by `ini_set()` in code (`PHP_ADMIN_VALUE` can't); default `PHP_VALUE`. Only settings that
  are PHP_INI_PERDIR or looser work: not `opcache.*`, not pool settings. Showing or editing pool settings (`pm.max_children` etc.) in the PHP Settings screen: decided against (2026-11-05).
- Fallback if it misbehaves: `.user.ini` in the docroot (awkward for the shared Drupal docroot).

Settings offered (blank = inherit the server-wide php.ini value). Units: a plain number, always MB for sizes.

- Max upload size (MB) = `upload_max_filesize`.
- Max input size (MB) = `post_max_size`. Follows the upload size as you type (upload + 8 MB) and shows as a normal field;
  typing in it overrides, clearing it goes back to automatic. Warn if it is smaller than the upload size.
- nginx `client_max_body_size` always follows the input size (it replaces today's "Max upload" field and its `upload` fence).
- Memory limit (MB) = `memory_limit`; Max execution time (s) = `max_execution_time`; Max input vars = `max_input_vars`.

As built: the form is tabbed (Site, PHP, Certificate; the tab bar is the first focus stop, left/right or alt+1/2/3 switch). Saving a
PHP site always writes the php fence (empty if every value is blank). A hand-written or fenced `client_max_body_size` is read as
the input size and replaced by the managed one. A static site has no PHP tab content. `max_input_vars` etc. take effect only
once the PHP location passes `PHP_VALUE` (the generated snippets do; drupal.conf and peter-epp.dev's `@api` need the line by hand,
after every PHP vhost has been re-saved). Verified: foobaz.peter-epp.dev (Custom PHP, generated php.conf) served `upload_max_filesize=100M`, `post_max_size=108M` from `ini_get` against server-wide 64M/72M, so PHP_VALUE with the `\n` string reaches PHP-FPM. Still to do: the drupal.conf and peter-epp @api lines, by hand.

Follow-ups (2026-11-05, built; the per-site PHP settings were fully tested and validated by the user): saving a PHP site also (1) adds the `fastcgi_param PHP_VALUE` line itself (comment-marked) to
hand-written PHP locations in the vhost and to the snippet its type includes, the shared snippet only once every vhost that
includes it has the php fence; (2) manages `/etc/nginx/conf.d/tsa-php.conf` = `client_max_body_size <php.ini post_max_size>`
so only a site that overrides the input size carries its own limit (a hand-written or cleared limit is replaced/removed); (3) the form's placeholders
are the real php.ini values (read from /etc/php.ini + /etc/php.d, since the CLI's max_execution_time is 0 where FPM's is 30). Clearing
all fields leaves an empty fence and falls back to the defaults; the snippet line is never removed automatically.

UI (design): the site form becomes tabs across the top of the modal so it is smaller: Site (domain, docroot, type, canonical), PHP
(the settings above, only for PHP-capable sites), Certificate. No "Advanced" tab until there is nginx config to put in it.
A legacy `upload` fence (client_max_body_size only) is read as the input size.

Global defaults (BUILT, user-tested): see screen 4 above. Decision: edit `/etc/php.ini` itself rather than a `99-tsa.ini` drop-in,
so the whole file stays visible and editable in one place. Per-site `max_file_uploads` is also a PHP_INI_PERDIR value and works
through the same PHP_VALUE fence.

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
                    editor.go + editbuf.go + editfind.go (built-in editor: own line buffer that draws only visible
                    rows, nginx/ini colouring, find/replace, flagged error line), pager.go, logs.go (Logs screen),
                    phpscreen.go + phpform.go (PHP Settings screen and its defaults form), icons.go (Nerd Font
                    icon choice), help.go, source.go (real / fixture / demo data), theme.go
testdata/           fixture vhosts and logs copied from the server
```

Not created: `internal/php` (php.ini parsing lives in `internal/nginx/phpini.go`). The nginx parser stays tiny (line/regex-based over this
repo's own patterns), not a full grammar. Unknown constructs are shown raw, never rewritten.

## Build order

1. DONE: skeleton, Overview, read-only against fixtures and the live server.
2. DONE: Certs screen (list, renew, dry-run).
3. DONE: enable/disable, safe-write pipeline, manual edit, per-site settings form, user-verified on the server.
4. DONE: per-site PHP settings + `client_max_body_size` pairing (verified on a throwaway vhost), and the global PHP Settings screen.
5. DONE: new-site wizard (port of `add-site.sh`; the script remains the reference; the app's www handling is a
   deliberate variation and must not be changed).
6. DONE: Logs screen (nginx access + error, per-site log files, per-log paged loading, php-fpm and certbot logs); mouse support
   (wheel, clicks, double-click opens; user-verified); site deletion (`D`, user-verified). Test deploy: `go build`, `scp` to
   `peter:/tmp/tsa.new` then `mv` over `/tmp/tsa-test` (`scp` cannot overwrite a running binary, `mv` can); release: `./deploy.sh`
   (stripped binary to `peter:/tmp/tsa.new`, prints the `sudo install` line for the user's own tty). No Makefile.
7. DONE: UI polish pass: redundant help text removed, docroot's `/var/www/vhosts/` shown as a fixed prefix, framework
   docroot warnings (Laravel `/public`, Drupal `/web` or `/docroot`), aligned fields, optional Nerd Font icons
   (`I` in the menu, kept in `/etc/tsa/config`).

8. DONE: Firewall screen (bans via ipsets, allow list, lookups, search, ban detail), see below.
9. DONE: colour schemes, sudo re-exec, release workflow (0.4.0-0.6.0); 0.6.0 also reworked dialogs: shared buttons with coloured
   shortcut letters, floating toasts, error dialogs, a progress dialog for creating/saving a site, hints-left/buttons-right footer in
   pager, output view and editor.

## Firewall screen (original plan 2026-11-05; BUILT, see the two "Firewall:" sections below for what differs)

Scope chosen with the user after comparing Cockpit, Webmin's firewalld module, CSF/LFD and Juggernaut: a small screen, not a
firewall manager. NOT in scope: editing ports/services (rarely changes), zones, country blocking, port redirects, rich-rule editor.
Facts (read-only, 2026-11-05): firewalld running, zone `public` on eth0, services `cockpit dhcpv6-client http https ssh`, ports
`<ssh-port>/tcp 8891/tcp`, no rich rules/ipsets; fail2ban active, `/etc/fail2ban/jail.d/` holds only `00-firewalld.conf`; `fail2ban.log`
is root-only. Not yet checked (needs root): `fail2ban-client status`, jail names, `jail.local`, fail2ban version
(`fail2ban-client banned <IP>` needs >= 0.11), what `8891/tcp` is, whether cockpit is listening. The app runs as root, so it calls
`firewall-cmd`, `fail2ban-client` and `ss -tlnp` directly.

Sidebar entry `Firewall`, one scrolling screen, three blocks:

1. Overview (read-only): firewalld state and default zone; open services/ports, each flagged by whether something LISTENS on it
   (`ss -tlnp` against `firewall-cmd --list-services/--list-ports`, services expanded with `--info-service`): "open, nothing
   listening" (e.g. `ssh` = 22 while sshd is on a non-standard port, maybe `cockpit`) and "listening, not open" are the findings. Note Docker
   publishes ports through its own iptables chains, outside firewalld, so loopback-only Umami (127.0.0.1:3000) is fine and not
   reported. Jails with currently-banned / total-banned counts.
2. Bans: one list = fail2ban bans (jail, IP, time left) + manual bans (firewalld permanent rich rules written by the app, marked
   `manual`). Keys: `u` unban (fail2ban: `set <jail> unbanip`; manual: `--remove-rich-rule`), `b` ban an IP/CIDR (permanent
   `rule family=... source address=... drop` + `--reload`), `/` search an IP.
3. Search an IP: BUILT as the `/` filter on the Bans list (see "Firewall: later additions"); the version that also searched
   `fail2ban.log` lines was not built (the ban detail view shows the triggering log lines and history instead).

Allowlist (BUILT, see "Firewall: later additions"; the built file is `99-tsa-allow.local`, written by a job script, not the editor): fail2ban `ignoreip` in an app-owned drop-in
(`[DEFAULT]` section, loopback kept): backup -> write -> `fail2ban-client -t` ->
restore on failure -> `fail2ban-client reload` (never restart). It only stops fail2ban bans, not manual rich rules, so `b` refuses
loopback/private ranges and the IP of the current SSH session (`$SSH_CLIENT`), and `b` on an allowlisted IP warns.

Code: `internal/firewall/` (parsers for `firewall-cmd`, `fail2ban-client status`, `ss -tlnp`; unit-tested on captured output in
`testdata/`), `internal/ui/firewall.go` (screen + `b`/`u`/`/` dialogs), Source gets `Firewall func()` (real / fixture / demo with
fake bans and the ssh-open-nothing-listening finding). The existing "fail2ban" status light stays.

Build order: (1) capture real command output on the server (user runs `fail2ban-client status` + `status sshd` once) and save as
fixtures; (2) parsers + tests; (3) Overview + Bans list, read-only, demo + fixture; (4) search; (5) unban + ban (dry-run first,
user verifies on a throwaway IP); (6) allowlist editor. Write paths stay UNVERIFIED until the user runs them in their own tty.

### Firewall: bans, built 2026-11-05 (write paths user-verified 2026-11-11, except the overlap swaps)

Changed from the plan above: manual bans are NOT one rich rule each. They are entries of firewalld ipsets `tsa-block` (IPv4) and
`tsa-block6` (IPv6), `hash:net`, each with one permanent `rule source ipset="..." drop` rich rule in the default zone. The first ban
creates the ipset and rule and runs `firewall-cmd --reload` once (an ipset only exists at runtime after a reload; check
`docker ps` and Umami afterwards, in case the reload disturbs Docker's rules). Later bans/unbans add/remove the entry both
`--permanent` and at runtime, no reload. Notes (text, date, from `logs`/`manual`, owner) live in `/etc/tsa/bans.json`, written
base64-encoded by the same job script. `b` on the Firewall screen and `B` on a log entry open the same dialog; `u` unblocks the
selected row (fail2ban rows via `fail2ban-client set <jail> unbanip`; hand-made rich rules are not removed from here).
Lookup: RDAP via rdap.org (registered block, owner) and Team Cymru DNS TXT (announced prefix, ASN); the dialog offers this
address / registered block / announced prefix and copies the pick into the address field. Guards: refuses loopback/private/
link-local, wider than /8 (v4) or /32 (v6), and any range containing this session's address (`SSH_CONNECTION`, else `who am i`;
unknown = no guard); /16 or wider (v6 /48) needs Block pressed twice. Allowlist built (Firewall screen, "Allow list" box, `a` adds the session address, `u` removes; drop-in `jail.d/99-tsa-allow.local`, `fail2ban-client -t` then `reload`; no expiry by decision). The Firewall screen loads in the background with a spinner (`ensureFirewall`).

### Firewall: later additions (built 2026-11-06; block/unblock, /24 and log-line bans and the allow list user-verified 2026-11-11; the overlap swaps are still UNVERIFIED)

- Screen layout: boxes (ports, open-vs-listening, fail2ban jails with BAN RULE, collapsible "what each jail watches", Allow list,
  Bans). Focus stops (`cards.go` `stopDefs`): the collapsible boxes (negative ids), Allow list (2), Bans (1); Tab cycles them in display
  order; up/down at the end of one list continues into the other. Bans are grouped by /24 with a bracket gutter; `B` blocks the
  selected ban's whole /24; enter opens a ban detail (owner, triggering log lines from fail2ban's sqlite DB, history).
- Allow list: `a` (anywhere on the screen) adds an address, prefilled with the session address, `u` removes. Drop-in
  `/etc/fail2ban/jail.d/99-tsa-allow.local`: one `ignoreip` line that repeats jail.local's value, plus a `# tsa: addr | date | note`
  comment per entry; `fail2ban-client -t`, restore on failure, `reload`. No expiry (decided). A new entry shows faded with a spinner
  while the job runs; the first entry takes the focus. `ignoreip` stops fail2ban only; tsa blocks (ipset) still apply.
- Overlap rules (`internal/firewall/overlap.go`, live in both dialogs as you type): adding an address swaps it out of the other list
  when the match is exact or narrower (the dialog says what it also removes; one job, the add first). A wider entry on the other
  list, a hand-made rich rule, or a range jail.local exempts BLOCKS the add (red line, button disabled). The dialogs need the
  firewall data: opened without it they start the load and show a corner spinner, button disabled until it is in.
- Auto-refresh: every 30 s while the Firewall screen or a checking dialog is open (not in demo, not during a job); quiet (old data stays,
  a failed read keeps it) and the selected ban/address stays selected by identity.
- Bans search: `/` on the Bans list filters as you type (text over address, jail, note, owner; an address or range finds every
  ban containing it or inside it); enter keeps the filter, esc clears it, the title shows "Bans (n of m)".
- Decided against/not built: importing ranges from a URL (the one example, a Palo Alto docs page, held 9 ranges: the `b` dialog is
  enough); expiry on allow entries.

### Footers and key hints (built 2026-11-06)

The footer is always two rows (`footerRows`; `chrome` = header + status rows + footer). Hints are `hint{key,label,pri}` built with
`hs("1:key label")` (`hints.go`), priority 0 never dropped, 3 dropped first; they wrap between hints and the lowest priorities go
when there is no room; below 50 columns only priority 0 shows. Keys draw bold and bright (`k()`), labels dim; `enter` and `space`
show as ↵ and ␣. Every dialog, pager, editor and output overlay uses `hintLines`. Order on lists: select, page, top/end, the list's
own keys, shared actions, tab, `r reload`, esc, q, `?`. A toast wraps over both rows. The F1 help page is plain prose and spells keys out.

## Colour schemes and release (built 2026-11-10/11)

- Run as a normal user, `tsa` prints a short banner (name, version) and re-execs itself through `sudo` (same tty, sudo asks for the
  password, the app never sees it). `--demo`/`--root`/`--dry-run` still run unprivileged.
- Allow list: the `a` dialog starts empty with a "Use my IP (x)" button when the login address was detected (none otherwise); an entry
  equal to your address is stored with a fourth `| mine` field in its `# tsa:` comment (not editable). The list's marker column shows
  "● you" for any entry covering the address in use now and "○ yours" for a marked entry that doesn't (an old address of yours).
- Colour schemes (`internal/ui/themes.go`): 11 stock dark schemes, `T` in the menu opens a list with live preview, saved as `theme=`
  in `/etc/tsa/config` (shared key=value file with `icons=`). Custom schemes: `/etc/tsa/themes/*.json`, `{"name", "colors":{key:"#rrggbb"}}`,
  missing keys fall back to Tokyo Night, bad files are skipped with a note; `examples/themes/example.json`.
- Overview: segmented `■` usage bars of equal width, grey unfilled certificate-age segments, braille dot history graphs.
- The new-site dialog has no upload field: a PHP site inherits the php.ini defaults (nginx follows via `tsa-php.conf`), limits are set on the PHP tab.
- Releases (until 2026-12-02): a workflow built and published a binary for each `v*` tag. Dropped before going public: tsa is built locally (`deploy.sh`), and there are no downloadable builds.

## Testing

- Unit tests: vhost parse/render round-trip on `testdata/` (including the managed-block rewrite
  idempotency), cert-output parsing, ini value pairing.
- Real-server write paths are verified by the user in their own tty. Report them as unverified until then.

## Open questions

- Where is the PHP limit currently set (`php --ini`), and do FPM and CLI agree?
- Does anything intentionally rely on the 1 MB nginx body limit? (Unlikely, but check before raising.)
- Whether `btop` should be launchable from inside the app. (Colour theme preference: BUILT, see "Colour schemes".)

## Status (2026-11-03; later work is in the sections above; app is at 0.6.0)

Verified on the real server (by the user): sites settings form (upload fence set/clear, enable/disable, forced and dry-run
cert renewal), the new-site wizard (`n` on Sites; subdomain create with cert issue), subdomain rename with cert issue,
manual vhost edit (HSTS fix on peter-epp.dev), the editor's failed-save handling (text kept, offending line flagged in
red, nginx's error shown above the hints), and the Logs screen including `H`, which added `$host` to `log_format main`
through the diff + safe-write pipeline (access lines now carry the site).

Logs screen, as built: newest first; always one site selected (default: first alphabetically, never an address or
catch-all); `l` opens the log picker (sites, then the server-wide php-fpm and certbot logs); `L` live follow (poll every 2 s), `r` reload; filters for access/error, 2xx-5xx, `d`
for 444 (connection dropped on purpose), text search; alt+arrows page and jump (alt = option on macOS; ctrl+arrows is taken by desktop switching);
Enter opens labelled details. Grouping: a vhost's names and any other subdomain of its main domain sit under that
domain, with a HOST column (`-`, `www`, `api`, ...) that is amber when no vhost defines the hostname; hosts under domains
no vhost covers merge into `(other hosts)`; `_` shows as `(malformed requests)`, `0.0.0.0:443` as `(no vhost)`, bare IPs
as `(by IP)`. Status markers on the site list fade after a few seconds; failed cert renewals persist.

Findings: `peter-epp.dev`, `marina.example.com` and `prairie.example.com` all have wildcard DNS A records pointing at the
server, so scanners reach any made-up subdomain (those hit the default server and get a 444). `prairie.example.com` is no
longer hosted but its DNS still points here: remove its records at name.com (user's call).

Canonical redirect (www to apex, peter-epp.dev) verified 2026-11-11. Still UNVERIFIED on the server: the wizard's failure/cleanup paths, the Firewall overlap swaps, and the
spa-api and laravel templates on a real nginx 1.20.1 (try on a throwaway vhost first).
Deferred: custom-block include file. (PHP ini values via PHP_VALUE: built and verified.)
Left on the server from testing, untouched until the user asks: the `foobaz` site and cert, the `foobar` cert and webroot.

Site types are snippets (static/drupal/laravel/php/spa-api in /etc/nginx/snippets). drupal.conf is the user's own and is never
generated or overwritten.
nginx 1.20.1 has no `add_header_inherit`: a location with its own `add_header` drops the server-level ones, so HSTS must be
repeated there (the spa-api template does; peter-epp.dev's vhost was fixed by hand).

## Future refinements

- Per-site log files: user-verified on all vhosts (2026-11-03). php-fpm and certbot logs: built as picker entries (see Logs above); certbot lines inside a site's own view: decided against.
- Site deletion: BUILT (`D` on Sites), user-verified on a throwaway subdomain (2026-11-05). Open question, left as is for now: the backup of the vhost it keeps in `/var/backups/tsa` (never pruned). A dialog lists what will happen, with a red warning that the
  certificate will be DELETED and a green note that the files will NOT be deleted. Decisions: the vhost is moved into
  `/var/backups/tsa` as `<file>.deleted-<time>` (that is the backup), then `nginx -t` + reload, and if the test fails the vhost
  goes straight back and nothing else is touched; only after that are the site's own `<domain>.access.log*` / `.error.log*`
  (rotated copies too) deleted, then its certificate (`certbot delete`, always; skipped with a note when another vhost uses the
  same cert name), then, only if ticked, the site's directory. The files option is off by default, offered only for a directory
  directly under `/var/www/vhosts` that no other vhost uses (marina.example.com and kennel.example.com share one, so neither can
  delete it), and when ticked you must type the folder name instead of the domain. Otherwise you type the domain. Refuses vhost
  files not named `<domain>.conf[.disabled]` and the catch-all. A failure in a late step (certificate, files) reports failure
  but the vhost stays removed and the list refreshes. Snippets are never deleted. Disabled vhosts can be deleted too.
  Still to decide/offer later: cleaning up the leftover `foobar` test cert and webroot (use this on a throwaway first).
- Mouse support: BUILT and user-verified in Konsole (2026-11-05). Wheel scrolls lists, the diff review, output and editor; clicks select menu items, list rows (double-click opens), dialog buttons, tabs, form fields, radios and checkboxes, and place the editor cursor. Clickable rows carry invisible tags (`mouse.go`: `tag`/`harvest`) and the last drawn dialog position is remembered. Not done: clicks in the editor find bar, drag, right-click. The terminal needs a modifier (Shift in Konsole) for its own text selection. Keyboard stays fully functional.

## Still to build (reviewed 2026-11-11)

Features, none started:
- **Server health history and incident view** (decided 2026-11-11, replaces the SELinux denial viewer: denials are rare on a stable
  box and say little about slowness/outages; revisit only if `ausearch -m avc` shows real noise). Goal: after "it was slow/down at
  X", pick a window and see what happened, instead of digging through logs by hand. Server facts (2026-11-11): no `sysstat`, no
  `$request_time`/`$upstream_response_time` in `log_format main`, journald is volatile (no `/var/log/journal`, history only since
  boot), RAM 765 MB with ~400 MB swap in use, so swap/iowait is the likeliest cause of slowness. Pieces, in build order:
  1. `sysstat` for system metrics (load, run queue, memory, swap in/out, iowait, disk, network; 28 days). Collector interval set to
     1 minute with a timer override. The app reads it with `sadf -d`. Installed and timer enabled by the user 2026-11-11 (interval not yet checked).
  2. Detection only, no install offer (decided 2026-11-11): the health screen checks for `sar`/the collect timer and, if missing,
     shows a note there that sysstat is needed but not installed, for the user to deal with. Never a startup warning or a toast.
     Unit-tested with a stub runner.
  3. BUILT 2026-11-11, user-checked by hand (timer NOT installed yet, waits for a release): `internal/sample`, `tsa --sample`; `tsa --install-sample` / `--remove-sample` write and enable the timer; launching the installed binary as root installs it automatically once (decided 2026-11-11; not from other paths, never after `--remove-sample`) (units in `internal/sample/units.go`); worker count not busy count (no status endpoint); Overview graphs do not read it yet. `tsa --sample` from a systemd timer (every minute, same binary, no daemon): one row of app-level signals sysstat lacks
     (php-fpm active/idle children, nginx active connections, 5xx since last sample) in `/var/lib/tsa/`. Overview graphs read the
     history instead of the in-memory sparklines.
  4. Trigger snapshots, written by the sampler when a threshold trips (php-fpm at max_children, low available memory, load over CPU
     count, 5xx burst, service gone inactive): top processes by memory/CPU, php-fpm status, last nginx error lines, new OOM lines.
     Rate-limited (about one per 10 min).
  5. Setup steps offered in the app: persistent journald (`/var/log/journal`) so OOM kills and restarts survive a reboot, and
     `$request_time $upstream_response_time` added to `log_format` (reuses the `H` diff + safe-write path).
  6. Incident screen: choose a window; per-minute metrics strip on top, merged event timeline below (journal, nginx error, php-fpm,
     snapshots, restarts), automatic "suspects" correlation (for example max_children at 14:02 + 5xx spike 14:02-14:09 + slowest
     URL), and copy-as-text to hand the window to Claude. History starts the day the recorder is installed.
  Setup dialog BUILT 2026-11-12 (`ui/setup.go`), replacing the silent startup actions: once the first screen is up, missing items (persistent journal, sampler timer or its update, `$host` and `$request_time $upstream_response_time` in `log_format main`) are listed in one dialog; ticked ones run as one job, the nginx change then shows its diff (the old `H` key is gone); unticked ones are remembered as declined (`setup_skip` in /etc/tsa/config) and menu key S (or S on Logs) lists everything again. Nothing is required, screens degrade (Health card says "Press S"). The timer item needs the installed copy (/usr/local/bin/tsa); other copies see an information line. Timings: the log parser reads them (optional, old lines unchanged), the sampler records `slow` (>= 2 s) per minute, snapshots list the slowest requests, the health view graphs "Slow" when present. UNVERIFIED on the server.
  sar data BUILT 2026-11-12 (`sample/sar.go`): `LoadSar` runs `sadf -d -U <day file> -- -u -W` for the days in the window (parallel, cached per file mtime), series I/O wait, CPU steal, Swap I/O in the health view, events (I/O wait >= 20 %, steal >= 10 %, swapping >= 200 pages/s, each for 3 min) in the view and on the card; the view says when sysstat is not installed (installing it stays the user's job). UNVERIFIED on the server beyond parsing a real day file.
  Overview card (2026-11-12): up to five graphs, those with data (5xx, Workers, Mem free, I/O wait, Slow); Enter opens the large view with the cursor on the newest event. No window picker on the card by decision (the large view zooms).
  Open: recorder must stay light (tight RAM). "Recording for" on the card and `--remove-sample` BUILT 2026-11-14.
  Decided 2026-11-11: no separate screen. The Overview's Health card shows it: problems only when present (a service not active,
  a certificate expired/expiring/invalid, a site error or missing webroot; disabled sites are no longer mentioned), then 24 h
  graphs (5xx, php-fpm workers, free memory) and the notable events (`sample.Notable`: workers at the limit, memory under 100 MB,
  5xx bursts, load over 2x CPUs, gaps in the data). BUILT (steps 3 and 6 in first form; `--demo` has a made-up incident). The sampler also records MariaDB threads running/connected and row-lock waits (2026-11-11) so history exists for the database screen; the card does not show them yet. Launching the installed binary also rewrites changed units; sampler code changes need no step (the timer starts the installed binary each minute). Still to do:
  the large view is BUILT (`healthview.go`; Enter or `z` on the Overview: windows 1 h/6 h/24 h/7 d/30 d with `+`/`-` or the wheel, a cursor reading every graph, `e`/`E` jump between events, `t` plain text for handing to Claude; the card shows MariaDB too only through it). Trigger snapshots BUILT 2026-11-11 (`internal/sample/snapshot.go`): triggers (php-fpm at its limit 3 min, free memory under 100 MB 2 min, load at 2x CPUs 3 min, 5xx burst, MariaDB silent or lock waits 3 min, nginx/php-fpm master missing) write one text file per episode, at most one per 10 min, kept 30 days, mode 0600. Content: processes by memory and by CPU (read from /proc, no `ps`), the 5xx status/site/request tally, MariaDB processlist, recent nginx and php-fpm error logs, kernel OOM lines. The work adapts to the server: `levelFor` (relaxed / careful / minimal from free memory, load and swap) picks timeouts, line counts, nice level and what to skip, and the file says what was skipped. `tsa --snapshot` forces one. In the health view `◆` marks them and `s` opens the one at the cursor. UNVERIFIED on the server. Still to do: a window picker / drill-down on the card, sar data, the sysstat-missing note, setup steps for journald and
  request timings.
- Databases screen (planned 2026-11-12, decisions made, nothing built). Existing backup = AutoMariaDBBackup root cron 03:00 into `/var/backups/db` (daily/weekly/monthly/fullschema, 0600; `umami/` there is Postgres, ignore). Phases:
  1. BUILT 2026-11-12, user-checked on real data. Two lists (databases, backups) each scroll in their own window; Tab/Enter go into the backups, Esc/← come back, a second Esc reaches the menu. Read-only list: size, tables, charset, users, last-backup age; `internal/db` + real/fixture/demo sources. Server layout VERIFIED 2026-11-12 (read-only): `/var/backups/db/{daily,weekly,monthly}/<db>/` hold `<period>_<db>_<YYYY-MM-DD>_<HH>h<MM>m_<Weekday|weekno|Month>.sql.gz` (parse the date from the name, not mtime); also `fullschema/`, `status/` (not per-DB), `latest/` + `tmp/` (empty), `umami/` (Postgres, skip). Dirs 0750 root with ACLs; files 0600 or 0640. Orphans exist: `daily|weekly/{peter-portfolio,prairie}` have only July dumps and no live DB (show as "no database"), and `mysql` is dumped too. Live DBs now: kennel (62 MB), marina (69 MB) plus system ones (hide information_schema, performance_schema, sys). Existing app users are `@127.0.0.1` with `GRANT ALL PRIVILEGES ON db.*` (so they DO hold GRANT-less ALL; no global grants).
  2. BUILT 2026-11-12, saving user-verified on the server: `s` on the Databases list opens a site picker (✔ = linked; enter toggles), saved by a job script; Sites detail has a "Databases" line with backup age. Site association in `/etc/tsa/databases.json` (manual; never parse settings.php/.env); site view shows its DBs + last backup + "backup now".
  3. BUILT 2026-11-12, user-verified on the server (created testing_db; OSC 52 copy works in Konsole): `n` on the Databases list. Grant is `ALL PRIVILEGES ON db.*` (never includes GRANT OPTION; same as the existing users) instead of an explicit list. SQL with the password goes to a 0600 temp file in /run (`mariadb < file`, removed by the script and by the job cleanup) so it is never in argv or the job output; the script refuses if the DB or the user@127.0.0.1 exists. After it: password dialog (Copy / Link to site / Done). Create DB + user: utf8mb4, user defaults to DB name, host `127.0.0.1` (decided 2026-11-12: matches every existing app user), explicit grant list on `db.*` = all except GRANT OPTION; SQL shown for review; names validated `^[A-Za-z0-9_]+$`; SQL on stdin never argv. Password: tsa GENERATES it and shows it ONCE in the dialog only (never in job output/logs), then forgets it. `c` in that dialog copies it via OSC 52 (no way to detect support or success, so the dialog says "Sent to clipboard" and one help line: c copies (if your terminal allows), or select it yourself (no modifier key named: it differs per terminal); Shift+drag verified in Konsole 2026-11-12).
  4. BUILT 2026-11-13, user-verified on the server (b, staging, scp). CHANGED 2026-11-13 (user): the separate "back up now" `b` is gone; tsa only dumps to export (`e`, on Databases and Sites) or as a safety copy before delete/import. Enter on a backup = download. Staging went to the SUDO_USER's HOME (`~/tsa-transfer`, 700, files 600, via `install -o`) instead of a temp dir: /tmp names can be pre-planted by other users; refuses a symlinked folder. Staging folders are listed in /var/lib/tsa/download-dirs and swept (os.Root, *.sql.gz only, >24 h) by `tsa --sample`. After staging: scp command with Copy (OSC 52). Backup now = tsa's own `mariadb-dump --single-transaction | gzip` (niced, one at a time, free-disk check) into `/var/backups/db/tsa/<db>/` 0600, separate from AutoMariaDBBackup rotation. tsa's dumps are SHORT-LIVED: anything in `/var/backups/db/tsa/` and the download staging dir older than 24 h is deleted (the existing sampler timer does the sweep, only touching files matching tsa's own name pattern); the backup dialog warns of this up front, and the browse list shows time left. Browse lists both trees. "Download" = stage a 0600 copy owned by peter in a temp dir, show the `scp` line (no HTTP).
  5. BUILT 2026-11-13, user-verified on the server (import and export): `e` = dump + stage in ~/tsa-transfer + scp command in one job (no custom name: the file name says db and time). `i` on the list = picker of ~/tsa-transfer uploads (.sql/.sql.gz, regular files via os.Root) then this DB's backups; `i` on a selected backup = restore it. Import = backup first, DROP + CREATE DATABASE (same charset; db-level grants survive), load with `USE`/`CREATE DATABASE` lines stripped so the data lands in this DB; failure says where the previous contents are; name typed to confirm. Import/export: export = same dump with chosen name, whole-DB only; import from a backup/staged `.sql(.gz)` after an automatic backup of the target and typing the DB name to confirm. DB/user deletion not in scope.
  7. Delete database (user request 2026-11-12) BUILT, user-verified on the server 2026-11-13 (Delete only and Backup and delete on testing_db; dump listed in tsa). Note: /var/backups/db/tsa dirs are 700 with no peter ACL (umask 077), unlike the AutoMariaDBBackup dirs; fixed 2026-11-13: DumpScript copies the parent dir ACL onto tsa/ and tsa/<db>/ (getfacl | setfacl --set-file=-), applied again on every dump: `D` on the Databases list. Dialog (like delete-site): contents (tables + size, or "empty"), linked sites (links removed), users dropped = those with privileges on this DB only (others kept, decided 2026-11-12), backup count; tick "Also delete its backups"; type the name; buttons Backup and delete / Delete only / Cancel. Backup and delete runs `db.DumpScript` first into `/var/backups/db/tsa/<db>/` (same 24 h life, decided 2026-11-12) and keeps that dump even with the tick. Script re-checks the DB exists. On an orphan set `D` is item 6 below (backups only, re-checks the DB does NOT exist). The 24 h sweep (`db.Sweep`) runs at the start of every `tsa --sample`.
  6. Delete orphaned backups (user request 2026-11-12): for a backup set whose database no longer exists (shown "(no database)"), a key on that row removes the ENTIRE set: every daily/weekly/monthly dump under `/var/backups/db/<period>/<db>/` plus the emptied directories. Dialog lists exactly what goes (file count, total size, date range) and needs the DB name typed to confirm; refuses if a database of that name exists, re-checking right before deleting; only touches paths built from the validated name under the backup root (no globs/symlink following). Applies to AutoMariaDBBackup's tree only, never umami/ or fullschema/.
  Testing: demo + fixtures + `--dry-run`; write paths only user-verified.
- Umami / Docker status (`docker` needs root, which the app has).
- Overview: latest-backup age (dropped from the Overview build).

Nice to have / deferred:
- Custom-block include file for vhosts (deferred in the site form).
- Mouse: clicks in the editor find bar, drag, right-click.
- Allow-list expiry and URL range import: decided against, listed so they are not re-proposed.

Built 2026-11-14 (unverified on the server):
- `/var/backups/tsa` pruning by `tsa --sample` (`nginx.PruneBackups`, user decision): `.bak-<time>` copies after 30 days, the newest per file always kept; `.deleted-<time>` vhosts after 90 days; only regular files with a parseable time.
- Health card says how long the sampler has been recording (oldest kept sample; "30+ days" once pruning starts). `--remove-sample` is the off switch.

Verification and housekeeping (not features):
- Unverified on the server: wizard failure/cleanup paths, Firewall overlap swaps, spa-api and laravel templates on nginx 1.20.1.
- Test leftovers on the server: `foobaz` site + cert, `foobar` cert + webroot (`phpcheck.php`); delete via `D` when the user says.
- `prairie.example.com` wildcard DNS still points at the server (name.com, user's call).
- Open questions above (php.ini path, 1 MB body limit reliance) are old; confirm they are answered or drop them.
