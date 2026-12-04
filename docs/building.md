# Building and running it

This is for you if you've read the [README](../README.md), safety notes included, and want to build it or fork it. There are no downloadable builds.

## Building

You need Go 1.27 or newer (the `go.mod` says 1.27.2). The result is one static binary and nothing else needs installing on the server.

```text
go run ./cmd/tsa --demo                   # try the UI on fake data, anywhere
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o tsa ./cmd/tsa
```

On my server it lives at `/usr/local/bin/tsa`, with a symlink at `/usr/bin/tsa` because sudo on AlmaLinux 9 doesn't look in `/usr/local/bin`, and I start it with `sudo tsa`. There's also a `deploy.sh` that builds it and copies it up to my server, which you'd have to point somewhere else.

## Running

```text
sudo tsa                 # manage the live server (must be root)
tsa --demo               # fake data and fake command output
tsa --root testdata      # read vhosts and certificates from a fixture directory
tsa --dry-run            # never write anything
tsa --version
```

In `--demo`, renewing `misc.peter-epp.dev` always fails, enabling `kennel.example.com` fails `nginx -t`, and changing a domain to one containing `bad` fails the DNS and certbot checks, so you can see each error flow. The sampler and snapshot commands (`--sample`, `--install-sample`, `--snapshot` and friends) are described in [`PLAN.md`](../PLAN.md).

## Tests

```text
go vet ./... && go test ./...             # the UI tests take a minute or so
```

CI runs those, plus a `gofmt` check and a build, in an AlmaLinux 9 container.

## Where to look next

[The tech stack and why](tech-stack.md) explains the language, the libraries and the main architectural choices. [`PLAN.md`](../PLAN.md) has the roadmap and the design decisions, and [`CLAUDE.md`](../CLAUDE.md) is the working notes I give Claude Code, which is the most detailed description of the code and of how the server is laid out. The sites and addresses in the fixtures and the demo are examples, apart from my own `peter-epp.dev` and `ai-for-dummies.info`.
