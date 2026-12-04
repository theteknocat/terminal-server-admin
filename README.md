# Terminal Server Admin

**A full-screen terminal app for looking after one specific AlmaLinux 9 server.** I built it to manage my own VPS (nginx vhosts, TLS certificates, per-site PHP settings, logs, the firewall and MariaDB) without hand-editing config files over SSH, and it only really makes sense on a server set up the way mine is. It isn't a general server admin tool, you probably shouldn't install it on a server you care about, and I'm not promising any support. You're welcome to read it, fork it and bend it to your own server, or turn it into something bigger. It's licensed under the GPL, version 3 or later, so if you pass your version on, it has to stay open source under the same terms.

I made this for me, so use it at your own risk, or fork it and adapt it. It isn't designed for general use, it isn't supported, it comes with no warranty of any kind, and I can't and won't be held liable if you try it and it breaks your server, loses your data or does anything else you didn't want.

[![Buy me a coffee](https://img.shields.io/badge/Buy%20me%20a%20coffee-teknocat-ffdd00?logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/teknocat)
If you got something out of it, you can [buy me a coffee](https://buymeacoffee.com/teknocat).

![The overview screen, running on invented demo data](docs/screenshots/overview.png)

> ### 🤖 AI Disclosure
> **I built Terminal Server Admin with AI, and every line of the code was written by [Claude Code](https://claude.com/claude-code)**
> (Anthropic's AI coding tool). It wasn't one big prompt, though. I decide what the app does and how it should work, check each
> piece as it's built, test the write paths myself on my own server, and decide what stays. There are unit tests for the
> parsers, the script builders and the other risky parts, and the code is checked with `go vet` and `gofmt`. I also have Claude run regular
> audits using Ponytail, which I log in [docs](docs/), starting with a [first partial one](docs/ponytail-audit-2026-12-01.md) and then a [full pass](docs/ponytail-audit-2026-12-02.md) before making this public, and I either fix what
> they find or write it up as a known limit. What it still hasn't had is a review by a human Go developer, and I'm not one myself, so some of the code will probably look like what it is.
> More on [how I work with AI](https://github.com/theteknocat/theteknocat/blob/main/AI.md).

## Please read this first

It runs as root, and it edits real config files and runs real commands, so a bug in it is a privileged bug. Here is what it touches on the server it manages:

- **nginx:** vhost files in `/etc/nginx/vhosts.d/`, the shared snippets in `/etc/nginx/snippets/`, and (only if you let the setup dialog) `log_format` in `nginx.conf`. Every change is backed up to `/var/backups/tsa/` and asks you to confirm first (with a diff when a file's contents change), is checked with `nginx -t` and rolled back if that fails, and only then followed by a `reload`. It never restarts anything.
- **TLS:** it runs `certbot` for dry runs, renewals and new certificates. Changing a domain never deletes the old certificate, but deleting a site deletes its certificate too, unless another vhost still uses it.
- **Firewall:** it adds and removes entries in its own firewalld ipsets and writes its own fail2ban allow-list drop-in under `jail.d/`.
- **MariaDB:** it can create a database and its user, import a dump over an existing database, and drop a database, with a dump taken first (the delete dialog offers "Backup and delete" or "Delete only").
- **Its own files:** `/etc/tsa/`, `/var/lib/tsa/`, an optional systemd timer that records server health once a minute, and an optional journald setting.

It assumes the same layout as my server (AlmaLinux 9, SELinux enforcing, one shared PHP-FPM pool, the vhost and webroot conventions in [`CLAUDE.md`](CLAUDE.md)), and on anything else it is unsupported and may well do the wrong thing. The safe way to look at it is `tsa --demo`, which uses fake data and a fake command runner and can't write anything, or `--dry-run`, which never writes. When you run it for real, the sudo password is typed into sudo, never into the app, and the app never reads or logs credentials.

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

- **To run it for real:** a Linux server laid out like mine. I've only run it on AlmaLinux 9, and it expects Red Hat style PHP paths and service names, along with my own conventions for vhosts and webroots, so Debian or Ubuntu would need code changes. You'll also need systemd, nginx, certbot, PHP-FPM, firewalld, fail2ban, MariaDB and root. `python3` is used to read the fail2ban history, and `sysstat` is optional (it adds I/O wait and CPU steal to the health view).
- **To look at it:** anything with Go on it, and `go run ./cmd/tsa --demo`.

There are no downloadable builds, so if you want to run it you build it yourself. [Building and running it](docs/building.md) has the rest, including the flags and the tests.

## Suggestions and contributing

I'm not looking for pull requests on this one, and I won't be reviewing them or answering issues in any regular way. I'm happy to hear ideas and opinions though, including on [the stack and architecture](docs/tech-stack.md), so if you've got some, [start a discussion](https://github.com/theteknocat/terminal-server-admin/discussions). I can't promise I'll act on them, or reply quickly. If you want something different, forking it is the way to go.

## Licence

Copyright © 2026 Peter Epp. You can redistribute it and change it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the Licence, or (at your option) any later version. It comes without any warranty, and the full text is in [`LICENSE`](LICENSE). It was briefly published under the MIT licence before I switched, and copies taken then keep those terms.
