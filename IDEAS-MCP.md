# Future idea: AI access to tsa (MCP) and a service/daemon split

Status: idea only, nothing decided or started. Written 2026-11-12.

## Goal

Let an AI agent (Claude Code) diagnose the server through controlled, typed tools instead of
arbitrary shell commands, without `sudo` passwords. The tsa sampler/snapshot data is the valuable
part: Plesk's monitoring doesn't expose anything an agent can use.

## Options considered

| Option | Verdict |
|---|---|
| A. Read-only `tsa mcp` stdio server run as `peter` over SSH | **Do first, if at all.** No daemon, no root, no new listener |
| B. Root daemon on a unix socket, TUI and MCP both clients | Later, only if writes via MCP or `sudo`-free TUI are wanted |
| C. HTTP/REST + PHP front end with own auth (Plesk style) | Skip. Large scope, web-reachable root broker, 765 MB box |

HTTP only matters if an agent cannot use SSH (e.g. a claude.ai-hosted connector needs public HTTPS
plus OAuth). Claude Code can launch `ssh peter tsa mcp` as a stdio MCP server, SSH key being the auth.

## A. Read-only `tsa mcp` (first slice)

- The sampler already writes `/var/lib/tsa/samples-*.jsonl` and `/var/lib/tsa/snapshots/snap-*.txt`.
  Make them group-readable (a `tsa-read` group, or `peter`) and `tsa mcp` needs no root for them.
- Candidate tools: `health_summary(since)`, `list_snapshots`, `get_snapshot`, `site_status`,
  `cert_expiry`, `search_logs(site, status, since)`.
- Log search is the gap: `/var/log/nginx` is root-only. Either use the existing sudoers allowlist or
  have the sampler pre-digest what is needed. A typed tool is stricter than sudoers globs
  (`grep` with a wildcard path can usually be coaxed into reading other files).
- Deploys easily to other (work) servers: one binary reading local data.
- **Redact before exposing.** Snapshots hold the MariaDB processlist and log excerpts, which can
  contain query text, tokens, emails. Credentials must never be shown (project rule).

## B. Root daemon (only if needed)

- `tsa --daemon` under a systemd unit, as root. Listens on `/run/tsa.sock`, mode `0660 root:tsa-admin`.
- Auth by `SO_PEERCRED` (kernel-supplied caller uid) plus POSIX group: no passwords, no TCP.
- TUI becomes an unprivileged client; MCP shim talks to the same socket.
- **Trade-off:** group membership becomes passwordless root-equivalent for whatever the API exposes.
  Today a stolen SSH key still hits the sudo password. Accept this knowingly.
- Mitigations: typed operations only (reload nginx, renew cert, ban IP), never "run command";
  AI writes are two-step (daemon returns diff/plan, human approves in the TUI) because logs contain
  attacker-controlled text and can prompt-inject an agent; audit log with caller uid.
- The editor's "write vhost" endpoint is close to arbitrary root file write: treat as most sensitive.
- SELinux Enforcing: a custom root service may be confined differently from interactive `sudo tsa`;
  expect policy work. Resident daemon costs some RAM on a swap-full box (small Go process, likely fine).
- Precedent: the sampler already runs under a systemd timer.

## Suggested order

1. A (read-only MCP) when diagnostics via an agent is actually wanted.
2. B only if writes via agent, or dropping `sudo tsa`, becomes a real need.
3. C not planned.
