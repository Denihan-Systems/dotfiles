#!/bin/sh
# Exercise the production image without the host network or any host data.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
export DOTFILES_ENV_FILE="$work/server.env" DOTFILES_DATA_DIR="$work" DOTFILES_RELEASE_DIR="$work"
project="dotfiles-test-$(basename "$work" | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9')"
compose_test() {
  docker compose -p "$project" -f compose.yaml -f "$work/test.yaml" "$@"
}
cleanup_test() {
  compose_test down --rmi local --volumes
  rm -f "$work/server.env" "$work/test.yaml"
  rmdir "$work"
}
trap cleanup_test EXIT
cat > "$work/test.yaml" <<'YAML'
services:
  store:
    network_mode: none
    restart: "no"
    volumes: !reset []
    tmpfs:
      - /data:uid=48043,gid=48043,mode=700
YAML
token=$(printf '%064d' 1)
digest=$(printf %s "$token" | shasum -a 256 | cut -d ' ' -f 1)
cat > "$work/server.env" <<ENV
APP_URL=https://files.example.test
DOTFILES_USERS='[{"login":"test@example.test","auth_sha256":"$digest"}]'
ENV
docker compose -p "$project" -f compose.yaml -f compose.releases.yaml config --quiet
compose_test up -d --build --wait --wait-timeout 45
id=$(compose_test ps -q store)
probe() {
  docker run --rm --network "container:$id" --cap-drop ALL --read-only \
    curlimages/curl@sha256:7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c \
    -sS -H 'Host: files.example.test' -H "Authorization: Bearer $token" "$@"
}
url=http://127.0.0.1:18943/v1
login='Tailscale-User-Login: test@example.test'
test "$(probe -o /dev/null -w '%{http_code}' "$url/0")" = 401
test "$(probe -H "$login" -X PUT --data-binary "$token" -o /dev/null -w '%{http_code}' "$url/1")" = 204
test "$(probe -H "$login" "$url/0")" = "$token"
