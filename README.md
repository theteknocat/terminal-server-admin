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
  left and webroot health, with a detail pane. Enable/disable, view, and edit in `$EDITOR` with a diff review
  before anything is written.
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

In `--demo`, renewing `misc.peter-epp.dev` always fails so you can see the error flow.

### Keys

| Key | Action |
|---|---|
| `↑` `↓` | Move in the menu / list |
| `enter` | Open section / act on selected item |
| `tab`, `esc` | Switch between menu and content |
| `e`, `v`, `E` | Sites: enable/disable, view config, edit config (`$EDITOR`, then diff review) |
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

Overview, sites (enable/disable/view/edit) and certificates are working. Next: per-site PHP settings, the
add-site wizard, and logs. Real write paths are verified on the server by hand.
