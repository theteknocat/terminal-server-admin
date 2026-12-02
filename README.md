# Terminal Server Admin

A full-screen terminal UI for the routine chores on a single AlmaLinux 9 VPS: nginx vhosts, TLS certificates
and (soon) per-site PHP settings. One static Go binary, installed system-wide, run as root.

Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and
[Lip Gloss](https://github.com/charmbracelet/lipgloss). Scope is deliberately small: this one server,
nginx + certbot + PHP-FPM. It is not a Webmin replacement.

## Features

- **Overview**: health card (failed services, expiring certs, missing webroots), live CPU/memory/swap/disk
  bars with sparklines, system info, and a soonest-expiry certificate list.
- **Always-on status strip**: service chips (nginx, php-fpm, mariadb, docker, fail2ban, certbot timer) plus
  uptime, load, memory, swap and disk.
- **Sites**: every vhost with enabled/disabled state, type (static / PHP / proxy / redirect), certificate days
  left and webroot health, with a detail pane. A per-site **settings form** (domain with `www.` always included and the config file renamed to match,
  docroot, site type (Static / Drupal / Laravel / Custom PHP / SPA + PHP API, each a snippet under `/etc/nginx/snippets/` that the vhost includes), canonical host: serve both / 301 www→bare / 301 bare→www (a separate redirect server block, as add-site.sh writes), max upload size, certificate status with
  renew-on-save and automatic issue/extend when the names change), plus enable/disable, config viewer and a
  built-in editor. It manages only `# tsa:begin/end` blocks in the HTTPS server block plus a few well-known directives
  (`server_name`, server-level `root`, `ssl_certificate*` paths); a missing type snippet is created once from a
  template and never overwritten; hand-written routing shows as "Custom" and isn't switched and leaves the rest of a hand-written vhost
  alone; a header comment explains the fences. Damaged fences, custom lines inside a fence, or several HTTPS
  blocks are flagged with the offending line instead of being rewritten. **`n` adds a new site** (the add-site.sh flow: webroot, HTTP-only vhost, certbot dry run + issue, then the full vhost with the chosen type and canonical host; a failure removes the new vhost).
  Every save shows a diff review first.
- **Certificates**: parsed from `certbot certificates`; dry-run renew, renew, force renew (extra warning),
  and renewal timer.
- **Everything runs inside the TUI**: confirmation dialogs with buttons, a spinner / ✔ / ✖ on the row, an
  error dialog on failure, and a scrollable live output overlay (`o`). The UI never hands the terminal over
  to a subprocess.

## Requirements

- Go 1.27+ to build (nothing needed on the server; it is a static binary).
- To manage a server: AlmaLinux 9 with nginx, certbot and systemd. Run as root.

## Build and install

```text
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o tsa ./cmd/tsa
scp tsa myserver:/tmp/tsa
ssh -t myserver 'sudo install -m755 -o root -g root /tmp/tsa /usr/local/bin/tsa && sudo tsa'
```

## Usage

```text
sudo tsa                 # manage the live server (must be root)
tsa --demo               # fake data + fake command output, to try the UI anywhere
tsa --root testdata      # read vhosts/certs from a fixture directory
tsa --dry-run            # never write anything
tsa --version
```

In `--demo`, renewing `misc.peter-epp.dev` always fails, enabling `kennel.example.com` fails `nginx -t`, and
changing a domain to one containing `bad` fails DNS/certbot, so you can see each error flow.

### Keys

| Key | Action |
|---|---|
| `↑` `↓` | Move in the menu / list |
| `enter` | Open section / act on selected item |
| `tab`, `esc` | Switch between menu and content |
| `enter`, `v`, `space` | Sites: settings form, view config, enable/disable |
| `?` / `F1` | Help: managed blocks, adding custom config (with an example), what gets flagged |
| `e` | In the config viewer: built-in editor, then `ctrl+s` for a diff review |
| `R`, `F` | Certificates: renew / force-renew the selected certificate |
| `d`, `t` | Dry-run renew / show renewal timer |
| `o` | Show the running (or last) command's output |
| `r` | Refresh |
| `q` | Quit |

## Safety model

- Runs as root, so a bug is privileged. Writes are guarded: backup, show a diff, confirm, validate with
  `nginx -t`, restore on failure, and only then `systemctl reload nginx`. Never a restart.
- Certificate renewal chains `certbot renew && nginx -t && systemctl reload nginx`, so a bad config is never
  reloaded.
- Enable/disable and edits go through one pipeline: backup to `/var/backups/tsa/`, write, `nginx -t`, restore the
  backup if it fails, reload only if it passes. The scripts are tested against fake `nginx`/`systemctl`.
- A domain/www change runs a staged save like `add-site.sh`: HTTP-side first, DNS pre-check, certbot dry run, then the
  real issue, rename, final write, `nginx -t`, reload; every failure restores the backup. The old certificate is
  never deleted. Tested against fake `nginx`/`systemctl`/`certbot`.
- Writes are disabled under `--dry-run` and `--root`.
- Credentials live in `.env` files on the server; the app never reads, shows or logs them, and never
  handles the sudo password.

## Development

```text
go run ./cmd/tsa --demo   # iterate on the UI with fake data
go vet ./... && go test ./...
```

Layout:

```text
cmd/tsa/            entry point and flags
internal/ui/        Bubble Tea app: layout, screens, dialogs, output overlay, data sources
internal/nginx/     lightweight vhost parser
internal/certs/     expiry probe and `certbot certificates` parser
internal/sys/       command runner, system metrics, demo data
testdata/           fixture vhosts and certbot output copied from the server
```

See [`PLAN.md`](PLAN.md) for the roadmap and design decisions.

## Status

Overview, sites (enable/disable/view/edit) and certificates are working. The logs screen (merged access and error logs with filters, live follow and entry details) is built and awaiting a first run on the real server. Next: per-site PHP settings. The new-site wizard is built but not yet run on the real server. Real write paths are verified on the server by hand.
