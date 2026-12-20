#!/bin/sh
set -eu
if [ "${GITHUB_REF_TYPE:-}" = tag ]; then
  bash scripts/verify-tag.sh "$GITHUB_REF_NAME"
  test "$GITHUB_REF_NAME" = "v$(sed -n 's/^const version = "\(.*\)"$/\1/p' internal/client/cli.go)" || { echo "Tag differs from CLI version" >&2; exit 1; }
fi
out=${DOTFILES_BUILD_DIR:-dist}
mkdir -p "$out"
for os in darwin linux; do
  for arch in arm64 amd64; do
    GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -buildvcs=true -mod=readonly -trimpath -ldflags="-s -w" -o "$out/dotfiles-$os-$arch" ./cmd/dotfiles
  done
done
cd "$out"
shasum -a 256 dotfiles-darwin-amd64 dotfiles-darwin-arm64 dotfiles-linux-amd64 dotfiles-linux-arm64 > SHA256SUMS
