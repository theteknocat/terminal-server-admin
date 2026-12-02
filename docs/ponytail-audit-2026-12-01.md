# Ponytail audit, 2026-12-01 (v0.9.1)

Whole repo, assumed load: one admin running the TUI on one server, plus a once-a-minute sampler timer.
Read in depth: script builders (`internal/db/dump.go`, `internal/nginx/ops.go`, `internal/firewall/ban.go`), `sys/run.go`, `sample/sample.go`, `cmd/tsa/main.go`. Not read line by line: most of `internal/ui/` (about 10k lines), `logs/pager.go`, `healthview.go`. `go vet` and `gofmt` clean; `go test ./...` passes (UI package 88 s).

Checked and fine: names and users that go into shell/SQL scripts are validated first (`db.DeleteSpec.Validate` runs before `DeleteScript`, `ImportScript` validates its own inputs, shell values go through `sq`). No secrets, tokens or credentials in the tree or history.

No Must fix findings.

## Should fix
None.

## Nice to have
1. **Sampler state file is written in place** (`internal/sample/sample.go`, `countLogs`). A kill mid-write leaves a broken `state.json`; the next run then treats every log as new and counts up to `maxRead` of each as one minute, a false spike. Fix: write `state.json.tmp`, then `os.Rename`. Status: FIXED.
2. **Dead helpers** `jsonUnmarshal` / `jsonMarshal` (`sample.go:282-283`), no callers anywhere. Fix: delete. Status: FIXED.
3. **`sq` defined twice** (`nginx/ops.go:12`, `firewall/ban.go:78`), identical. Fix: one shared copy. Status: SKIPPED (needs a new shared package to save one line).
4. **No tests for the script runner** (`internal/sys/run.go`), found to hide a real bug. A script that printed one line over 1 MB made the line scanner stop, the read end of the pipe was closed, and the script died with "broken pipe" part way through, with no explanation in the output. Fixed: lines are read with `bufio.Reader.ReadLine`, an over-long line keeps its first 64 KB and the rest is dropped, and the script keeps running. Added `internal/sys/run_test.go` (lines and `\r` progress, exit code, over-long line). `cmd/tsa` still has no tests; it is flag parsing and the root check, so skipped. Status: FIXED.

Lean: about -5 lines, 0 dependencies.
