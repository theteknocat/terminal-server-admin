# terminal-server-admin

A TUI for managing nginx vhosts, TLS certs and per-site PHP settings on ONE AlmaLinux 9 VPS.
Full plan: `PLAN.md` (read it first). Server facts below were verified 2026-10-14; re-verify before
relying on anything that could have drifted.

Source of truth for the server is the sibling project `/var/home/peter/Server Management`
(`server-config.md`, `selinux-config.md`, `add-site.sh`).
Read those instead of re-deriving. If server state changes, update them there.

## Access model (shapes the whole design)

- `ssh peter` works from this workstation (key auth; sshd listens on a non-standard port). User `peter`
  is in `wheel` + `webuser`. Nothing needs the SSH tool's non-interactive root.
- Root `sudo` needs an INTERACTIVE PASSWORD. Passwordless only: `sudo -u webuser <cmd>` and a read-only
  root allowlist (`tail/cat/grep/zgrep /var/log/nginx/*`, `firewall-cmd --state|--list-all`,
  `systemctl status mariadb|firewalld`, `certbot certificates`, `cat|ls /etc/letsencrypt/live/*`).
- So the TUI runs ON THE SERVER in a real SSH tty, installed at `/usr/local/bin/tsa` and launched as
  `sudo tsa` (user types the password once). Installed as `/usr/local/bin/tsa` plus a symlink `/usr/bin/tsa`: sudo's `secure_path` on AlmaLinux 9 omits `/usr/local/bin`, so without the link `sudo tsa` says "command not found". It runs AS ROOT and does its own privileged work directly
  (no per-command `sudo`). Refuses non-root unless `--dry-run`/`--root`. NEVER `sudo -S`, never
  store/ask for the password in the app. It is a full management TUI, not read-only.
- Claude's SSH sessions can only exercise READ paths. Anything needing real sudo must be tested by the
  user in their own terminal. Don't claim a write path works unless the user ran it.
- `peter` is not in the `docker` group.

## Server layout

- OS AlmaLinux 9, SELinux **Enforcing** (nginx + php-fpm both run as `httpd_t`). RAM 2 GB (upgraded 2026-11-14; ran at ~3 GB by the host's mistake for a while; was 765 MB with swap ~full and dnf hanging): still no heavy runtimes, no big deps on the server. `python3` is 3.9.
- nginx (hand-edited, no generator): `/etc/nginx/vhosts.d/<domain>.conf`, shared snippets
  `/etc/nginx/snippets/{ssl.conf,drupal.conf}`. `/etc/nginx/vhosts.d/` is root:root 755; some conf files
  are owned by `peter`, others by root (and `stats.peter-epp.dev.conf` is mode 600 root, unreadable to
  peter) -> handle unreadable files gracefully. Disabled vhost convention: `<domain>.conf.disabled`.
- Vhost pattern (see `add-site.sh`): port-80 block with ACME `location ^~ /.well-known/acme-challenge/`
  rooted at `/var/www/vhosts/<site>/acme-challenge`, 301 to https; 443 block with
  `/etc/letsencrypt/live/<domain>/{fullchain,privkey,chain}.pem`, `include snippets/ssl.conf`, HSTS.
  PHP via `fastcgi_pass unix:/run/php-fpm/www.sock`.
- TLS: `certbot certonly --webroot -w <root>/acme-challenge -d ...`; renewal by systemd
  `certbot-renew.timer` (twice daily). A `systemctl reload nginx` deploy hook exists for stats only.
  `/etc/letsencrypt/live` is not readable by peter (use the allowlisted `sudo certbot certificates`, or
  dial 127.0.0.1:443 with SNI to read the served cert's expiry without root).
- PHP 8.3 (Remi modular), standard paths: `/etc/php.d/`, `/etc/php-fpm.d/www.conf`, service `php-fpm`
  (`/etc/php.ini` assumed, not checked — confirm with `php --ini`). ONE shared pool `www`, user/group `webuser`, `pm=dynamic`, max_children 6 (checked 2026-11-04).
  **Single pool is a deliberate decision — never split per site.**
- firewalld + fail2ban 1.1.0 (`banaction = firewallcmd-rich-rules`, jails incl. web ones from `jail.d/tsa-web.local`, filter `tsa-probes`); tsa's own files: ipsets `tsa-block`/`tsa-block6`, `/etc/tsa/bans.json`, `jail.d/99-tsa-allow.local`. Reload only, never restart fail2ban. See `server-config.md` in the sibling project.
- MariaDB 11.3.1 (`mariadb` as peter via unix_socket). Docker CE + Umami in `/opt/umami` (root only).
- Webroots: `/var/www/vhosts/<name>/`, owned `webuser:webuser`, dirs must stay 0755 (nginx 403s otherwise;
  never leave `umask 077` active).

## Sites (web root / notes)

| Domain | Webroot | Notes |
|---|---|---|
| peter-epp.dev | `/var/www/vhosts/portfolio-site/` | static `dist/` + Slim 4 API (`api/public/index.php`), PHP |
| marina.example.com | `/var/www/vhosts/drupal-multisite/docroot` | Drupal 11 multisite, uses `snippets/drupal.conf` |
| kennel.example.com | same multisite docroot | DISABLED (`.conf.disabled`) on purpose — not cleanup debt |
| ai-for-dummies.info | `/var/www/vhosts/ai-for-dummies/` | static; owned by a SEPARATE project session — don't edit its vhost unless asked |
| misc.peter-epp.dev | `/var/www/vhosts/misc/` | static file host |
| stats.peter-epp.dev | proxy to 127.0.0.1:3000 | Umami (Docker); vhost unreadable to peter |

marina.example.com and kennel.example.com share one docroot AND `snippets/drupal.conf` but have separate
vhost files — relevant to per-site PHP settings (see PLAN.md).

## Rules for this project

- Credentials live only in `.env` files on the server. The TUI must never read, display or log them.
- Every write to nginx config: backup -> write -> `sudo nginx -t` -> on failure restore + show error ->
  only then `sudo systemctl reload nginx`. Show a diff and require confirmation first.
- Never test destructive/write paths against production vhosts without the user present. Develop against
  a fixture dir (`--root`) and a `--dry-run` flag; verify on the server read-only first.
- Don't restart php-fpm/nginx/anything speculatively; `reload` only, and only after validation.
- Dev process: after EVERY code change, build the release binary (as `deploy.sh` does) and scp it to `peter:/tmp/tsa-test` (chmod 755) so the user can test at once. For tiny changes, or ones that can't plausibly affect tests, ASK before running `go test ./...` (UI tests ~70 s) instead of running it.
- Close any browser/test server you start. No Claude/Anthropic attribution in commits.

## Code layout (Go, Bubble Tea v2 (`charm.land/...`); `go run ./cmd/tsa --demo` to judge the UI with fake data)

- `cmd/tsa/main.go` flags: `--demo` (fake data + fake runner), `--root DIR` (fixtures in `testdata/`), `--dry-run`. Refuses non-root otherwise.
- `internal/ui/`: `app.go` model/keys/jobs/modals, `view.go` layout (header, 2-row status strip, sidebar+content, footer, dialog, output overlay), `screens.go` Overview/Sites/Certs content, `form.go` per-site settings dialog, `editor.go` built-in editor, `help.go` help page, `pager.go` viewer/diff review, `source.go` data sources (real/fixture/demo), `theme.go` colours + `frame`/`overlay` helpers, `themes.go` built-in colour schemes (`setTheme` reassigns the `c*` vars; `T` in the menu opens the picker with live preview) + custom schemes from `/etc/tsa/themes/*.json` (`{"name","colors":{key:"#rrggbb"}}`, missing keys fall back to Tokyo Night; example in `examples/themes/`, a partial theme) + `/etc/tsa/config` key=value reader/writer shared with the icons choice.
- Commands run IN the TUI via `sys.Runner` (streamed output, `o` toggles the output overlay); never `tea.ExecProcess` (no `$EDITOR` handoff either; editing is the built-in editor: `editor.go` + `editbuf.go` (own line buffer drawing only visible rows, nginx/ini highlighting) + `editfind.go` (find/replace)). Demo: renewing `misc.peter-epp.dev` always fails.
- `internal/nginx` vhost parser, `managed.go` (form's engine: tsa fences incl. the per-server-block `logs` fence = per-site log files, renamed with the site; `php` fence = per-site PHP_VALUE settings; names/root/cert rewrites, `BuildPlan`; refuses damaged/multi-block files), `snippets.go` site-type snippets + templates, `ops.go` safe-write + staged `SaveScript`, `newsite.go` new-site vhost (`BuildNewSite`: skeleton run through `Apply`) + `NewSiteScript`; UI `newsite.go` is the `n` dialog, `internal/logs` nginx access/error parsers + file/rotation/tail reader (`Feed`), UI `logs.go` is the Logs screen (merged list, filters, live poll, detail pager, `H` adds $host to log_format), `internal/certs` expiry probe + `certbot certificates` parser, `internal/sys` runner/metrics/demo, `internal/shq` (`shq.Quote`, the one shell quoter for every root script; never hand-quote), `internal/clean` (`clean.Text`: anything written by outsiders, logs, snapshots, lookups, job output, goes through it before it is drawn).
- `ui/healthview.go` is the zoomable health modal (Enter on the Overview; windows 6 h-30 d; whole history held in `hv.all`, windows are slices; ←/→ past an edge scrolls back (`hv.end`, zero = live), `end` goes live; Enter = `logs.Window` 5xx/error/slow lines at the cursor; panes under it are frozen in `a.under`; `s` opens an incident snapshot, `◆` marks them); `sample/snapshot.go` writes `/var/lib/tsa/snapshots/snap-*.txt` when a trigger trips (levelFor/profileFor scale the work to the server's load and free memory; `tsa --snapshot` forces one); `internal/sample` + `tsa --sample`: one JSON row/min of load, mem, swap, php-fpm workers, 80/443 conns, requests, 5xx and MariaDB (running/connected threads, row-lock waits; `db:-1` = no answer in 5 s) (access-log offsets in `state.json`) in `/var/lib/tsa/samples-YYYYMMDD.jsonl`, 30 days; `--install-sample`/`--remove-sample` manage the systemd timer (units are constants in `units.go`; `TimerState` says ok/missing/stale/off, `/etc/tsa/sampler-off` is made by `--remove-sample`); `journal.go` `SetupJournal` (`--setup-journal`); request timings (`$request_time`, optional `Entry.ReqTime`) feed `Row.Slow` and snapshots; `sample/sar.go` reads sysstat (`sadf -d -U` per day file, two at a time and cached by mtime) for I/O wait, CPU steal and swap activity, shown in the health view and as events on the card. `ui/setup.go` is the setup dialog: after the first screen it lists what the server lacks (journal, sampler timer, log format via `nginx.AddToLogFormat`), ticked items run as one job then the nginx diff; declines are `setup_skip` in /etc/tsa/config; menu key S reopens; nothing is required. Plan: PLAN.md "Still to build".
- Firewall screen (`internal/firewall/`: `firewall.go`/`snapshot.go` parsers + `Gather` (firewall-cmd, ss, fail2ban-client, notes file), `ban.go` ipset block/unblock scripts + notes (`/etc/tsa/bans.json`), `allow.go` fail2ban allow-list drop-in `jail.d/99-tsa-allow.local` + script, `overlap.go` ban-vs-allow rules, `search.go` Bans filter, `lookup.go` RDAP/Team Cymru, `history.go` fail2ban sqlite via python3; UI `firewall.go` screen + keys + auto-refresh (`fwStore`, 30 s), `ban.go` Block dialog, `allow.go` allow dialog/jobs + live checks (`ckResult`), `bandetail.go`, `fwsearch.go`). Details and rules in PLAN.md ("Firewall" sections).
- Databases screen: `internal/db` (`Gather` = MariaDB schema/user queries + AutoMariaDBBackup tree `/var/backups/db/{daily,weekly,monthly}/<db>/`, file names parsed for dates, orphans = backups without a DB; `links.go` = `/etc/tsa/databases.json` db -> site domains), UI `databases.go` (two scrolling lists, Tab between them, `s` links a site, `n` creates DB+user (`dbcreate.go`, `db/create.go`; password only via a /run temp file, shown once, `c` = OSC 52 copy), `D` deletes a DB or an orphan backup set (`dbdelete.go`, `db/dump.go`: DumpScript/DeleteScript into `/var/backups/db/tsa/<db>/`, `db/sweep.go` removes tsa dumps >24 h from `tsa --sample`), enter on a backup stages it in the sudo user's `~/tsa-transfer` and shows scp (`dbbackup.go`, `db/download.go`, swept likewise), `e` export = dump + stage (also on Sites), `i` import/restore (`dbimport.go`, `db.ImportScript`); Sites `d` links a DB, detail shows linked DBs). Phases in PLAN.md.
- UI building blocks: `cards.go` boxed layout + focus stops (`stopDefs`, Tab cycles, collapsible boxes, ids negative); `hints.go` key hints (`hs("1:key label")`, priorities, `hintLines`, `k()` key style; footer is always 2 rows, never hand-write hint strings); `modal` in `app.go` can hold text inputs with a `live` check and a `corner` indicator; dialogs that check against firewall data call `loadFirewallIfMissing`.
- Bubble Tea v2: space is `"space"`; paste is `tea.PasteMsg`, which `app.go` turns into a key named `"paste"` so it can't fire shortcuts. Dialog handlers match on `keyName(msg)` and hand text inputs `forInput(msg)`. `App.View()` wraps `render()` (tests call `render()`).
- Gotchas: jobs need a `target` or `onOK` is skipped; selections on the Bans list index `a.visBans()` (filtered), never `a.fw.Bans`; footer/hint text is styled per hint, so tests must `ansi.Strip` before matching; UI tests take about 70 s. Deploy: `./deploy.sh` builds the release binary, copies it to `peter:/tmp/tsa.new` and prints the `sudo install ... /usr/local/bin/tsa` line the user runs in their own tty (the version is `var version` in `cmd/tsa/main.go`, shown by `--version` and at the foot of the menu).
- Tests: `go test ./...` (layout fills screen at several sizes, demo renew flow, parsers).
