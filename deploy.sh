#!/bin/sh
# Build the release binary and copy it to the server; prints the one command to run there (it needs your sudo password).
# usage: ./deploy.sh [ssh-host]   (default: peter)
set -eu
host=${1:-peter}
out=$(mktemp -d)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$out/tsa" ./cmd/tsa
scp -q "$out/tsa" "$host:/tmp/tsa.new"
sum=$(sha256sum "$out/tsa" | cut -d' ' -f1)
rm -rf "$out"
echo "copied to $host:/tmp/tsa.new (sha256 $sum)"
echo "install it, in a terminal on the server:"
echo "  sudo install -m 0755 -o root -g root /tmp/tsa.new /usr/local/bin/tsa && sudo restorecon -v /usr/local/bin/tsa && rm /tmp/tsa.new"
