#!/usr/bin/env bash
set -euo pipefail
tag=${1:?signed version tag required}
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
test "$(git rev-parse HEAD)" = "$(git rev-parse "$tag^{}")"
git -c gpg.ssh.allowedSignersFile=.github/release.allowed_signers verify-commit HEAD
git -c gpg.ssh.allowedSignersFile=.github/release.allowed_signers verify-tag "$tag"
