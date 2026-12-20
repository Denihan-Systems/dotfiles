#!/bin/sh
set -eu
test -z "$(gofmt -l cmd internal server)"
go mod verify
go mod tidy -diff
go vet ./...
# Ensure the web framework stays out of client builds.
deps=$(go list -deps ./cmd/dotfiles)
if printf '%s\n' "$deps" | grep -q '^go\.laravel\.com$'; then
  echo "The client imports the Laravel server" >&2
  exit 1
fi
go test -race -coverpkg=./... ./...
