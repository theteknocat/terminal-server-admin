# Terminal Server Admin

**A full-screen terminal app for looking after one specific AlmaLinux 9 server.** I built it to manage my own VPS (nginx vhosts, TLS certificates, per-site PHP settings, logs, the firewall and MariaDB) without hand-editing config files over SSH, and it only really makes sense on a server set up the way mine is. It isn't a general server admin tool, you probably shouldn't install it on a server you care about, and I'm not promising any support. You're welcome to read it, fork it and bend it to your own server, or turn it into something bigger, as long as it stays open source under the MIT licence.

![The overview screen, running on invented demo data](docs/screenshots/overview.png)

> ### 🤖 AI Disclosure
> **I built Terminal Server Admin with AI, and every line of the code was written by [Claude Code](https://claude.com/claude-code)**
> (Anthropic's AI coding tool). It wasn't one big prompt, though. I decide what the app does and how it should work, check each
> piece as it's built, test the write paths myself on my own server, and decide what stays. There are unit tests for the
> parsers, the script builders and the other risky parts, and the code is checked with `go vet` and `gofmt`. I also have Claude run regular
> audits using Ponytail, which I log in [docs](docs/), starting with the [first one](docs/ponytail-audit-2026-12-01.md), and I either fix what
> they find or write it up as a known limit. What it still hasn't had is a review by a human Go developer, so some of the code will probably look like what it is.
> More on [how I work with AI](https://github.com/theteknocat/theteknocat/blob/main/AI.md).

## Please read this first

It runs as root, and it edits real config files and runs real commands, so a bug in it is a privileged bug. Here is what it touches on the server it manages:

- **nginx:** vhost files in `/etc/nginx/vhosts.d/`, the shared snippets in `/etc/nginx/snippets/`, and (only if you let the setup dialog) `log_format` in `nginx.conf`. Every change is backed up to `/var/backups/tsa/`, shown to you as a diff, checked with `nginx -t`, rolled back if that fails, and only then followed by a `reload`. It never restarts anything.
- **TLS:** it runs `certbot` for dry runs, renewals and new certificates. Changing a domain never deletes the old certificate, but deleting a site deletes its certificate too, unless another vhost still uses it.
- **Firewall:** it adds and removes entries in its own firewalld ipsets and writes its own fail2ban allow-list drop-in under `jail.d/`.
- **MariaDB:** it can create a database and its user, import a dump over an existing database, and drop a database, with a dump taken first (the delete dialog offers "Backup and delete" or "Delete only").
- **Its own files:** `/etc/tsa/`, `/var/lib/tsa/`, an optional systemd timer that records server health once a minute, and an optional journald setting.

It assumes the same layout as my server (AlmaLinux 9, SELinux enforcing, one shared PHP-FPM pool, the vhost and webroot conventions in [`CLAUDE.md`](CLAUDE.md)), and on anything else it is unsupported and may well do the wrong thing. The safe way to look at it is `tsa --demo`, which uses fake data and a fake command runner and can't write anything, or `--dry-run`, which never writes.

## What it does

- **Overview:** a health card (failed services, expiring certificates, recent incidents), live load, memory, swap and disk with history, and a zoomable health view over the last 6 hours to 30 days, with an incident snapshot written when something goes wrong.
- **Sites:** every vhost with its type, certificate, webroot and state, a per-site settings form (domain, docroot, site type, canonical host, upload size, logs), a built-in editor, a wizard for new sites, and enable, disable and delete. It only manages the blocks it marks with `# tsa:begin/end` and leaves hand-written config alone.
- **Certificates:** parsed from `certbot certificates`, with dry-run, renew and force-renew.
- **PHP settings:** per-site `PHP_VALUE` overrides in a shared FPM pool.
- **Logs:** access and error logs merged into one list, with filters, search, live follow, and a detail view per entry.
- **Firewall:** ports against what is actually listening, fail2ban jails, blocking and allowing addresses with notes, and lookups on an address.
- **Databases:** schemas, users and backups, with create, delete, export and import.

Everything runs inside the app, with the output in an overlay (`o`), and it never hands the terminal over to another program. Press `?` for the in-app help.

![The Sites screen](docs/screenshots/sites.png)

![The merged access and error logs](docs/screenshots/logs.png)

![The Firewall screen](docs/screenshots/firewall.png)

## Requirements

- **To build:** Go 1.27 or newer (the `go.mod` says 1.27.2). The result is one static binary and nothing else needs installing on the server.
- **To run it for real:** AlmaLinux 9 with systemd, nginx, certbot, PHP-FPM, firewalld and fail2ban, MariaDB, and root. `python3` is used to read the fail2ban history, and `sysstat` is optional (it adds I/O wait and CPU steal to the health view).
- **To look at it:** anything that runs Go, with `go run ./cmd/tsa --demo`.

## Build and run

```text
go run ./cmd/tsa --demo                   # try the UI on fake data, anywhere
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o tsa ./cmd/tsa
```

On my server it lives at `/usr/local/bin/tsa` and I start it with `sudo tsa`. The sudo password is typed into sudo, never into the app, and the app never reads or logs credentials. I attach a Linux binary to each release because that's how I get it onto the server, so you can download it if you want to, but please read the section above before you run it as root on anything real.

```text
sudo tsa                 # manage the live server (must be root)
tsa --demo               # fake data and fake command output
tsa --root testdata      # read vhosts and certificates from a fixture directory
tsa --dry-run            # never write anything
tsa --version
```

In `--demo`, renewing `misc.peter-epp.dev` always fails, enabling `kennel.example.com` fails `nginx -t`, and changing a domain to one containing `bad` fails the DNS and certbot checks, so you can see each error flow. The sampler and snapshot commands (`--sample`, `--install-sample`, `--snapshot` and friends) are described in [`PLAN.md`](PLAN.md).

## Development

```text
go vet ./... && go test ./...             # the UI tests take a minute or so
```

```text
cmd/tsa/            entry point and flags
internal/ui/        Bubble Tea app: layout, screens, dialogs, data sources
internal/nginx/     vhost parser, managed blocks, safe-write scripts
internal/certs/     expiry probe and `certbot certificates` parser
internal/logs/      nginx access and error log parsers and reader
internal/firewall/  firewalld, fail2ban and ban/allow scripts
internal/db/        MariaDB queries, backups, dump and import scripts
internal/sample/    the health sampler, snapshots and sysstat reader
internal/sys/       command runner, system metrics, demo data
internal/shq/       the one shell quoter used by every root script
testdata/           fixture vhosts, certificates and logs
```

[`PLAN.md`](PLAN.md) has the roadmap and the design decisions, and [`CLAUDE.md`](CLAUDE.md) is the working notes I give Claude Code, which is the most detailed description of how the server is laid out. The sites and addresses in the fixtures and the demo are examples, apart from my own `peter-epp.dev` and `ai-for-dummies.info`.

## Contributing

I'm not looking for contributions to this one, and I won't be reviewing pull requests or answering issues in any regular way. Forking it is the way to go if you want something different.

## Licence

MIT, see [`LICENSE`](LICENSE).
