[Dotfiles](../README.md) / CLI releases

# CLI releases

A [GitHub release](https://github.com/Denihan-Systems/dotfiles/releases) provides downloadable binaries and checksums. Your operator can choose which version to offer through the storage server by deploying a signed bundle. Publishing a tag or rebuilding the server leaves that choice unchanged.

## Upgrading to 3.0.0

Version 3.0.0 adds [workstation profiles](workstations.md), a searchable catalog with private recipes, and checks that verify replacement tools before retiring Homebrew packages. Existing sync configurations and encrypted histories remain compatible. The storage server needs no schema migration.

Upgrade each device before binding it. Preview incoming files with `dotfiles sync --manual-packages -n`. Review any conflicts, then use `dotfiles sync --manual-packages` to receive the shared declaration. Preview with `dotfiles plan --host NAME`. Select the matching local host with `dotfiles host NAME` only after reviewing its software. An existing binding carries over. Once bound, use `dotfiles sync` for files and `dotfiles plan` and `dotfiles apply` for local software and settings.

## Update the CLI

The updater can only replace the running regular executable at `~/.local/bin/dotfiles`. If the server has no bundle, you have no trusted verification key, or you installed elsewhere, follow the [manual installation steps](getting-started.md#install-the-cli) or use your original installer. Preserve the private config and sync state.

For signed updates, get the maintainer's Ed25519 SSH public key through a trusted channel and confirm it independently. Add it above the first table in your [private config](configuration.md), without a trailing key comment.

```toml
release_public_key = "ssh-ed25519 REPLACE_WITH_PUBLIC_KEY_DATA"
```

If this field is absent, the CLI falls back to the enabled snapshot signing key. A separate release key lets each user choose their own snapshot signing settings. Verification requires OpenSSH with `ssh-keygen -Y` support.

Once the key is configured, check for updates and install the offered version.

```sh
dotfiles self-update --check
dotfiles self-update
dotfiles version
```

The first command verifies the release manifest and compares versions. The second asks for confirmation before installing a newer version. Use `dotfiles self-update --yes` to approve the CLI update alone.

### Updates during sync

The server can advertise an available version and a minimum supported version. On `sync`, `push`, `pull`, or `restore`, accepting an upgrade restarts the original command with its arguments and computes a fresh plan. You still review the plan unless you passed `--yes`.

- Decline an optional update or use `--skip-update` to continue with a compatible version.
- If an upgrade is required, the command stops before applying changes until you install a compatible version. Neither `--yes` nor `--skip-update` bypasses the minimum.
- Previews, diagnostics, and the daemon never install updates. Restart any running daemon after upgrading.

The updater verifies the manifest signature, platform checksum, and executable version before replacing the binary. It refuses downgrades and symlinks. A failed restart restores the old executable. For a later problem, the previous binary is at `~/.local/bin/.dotfiles-rollback`. Check its version against the server minimum before using it.

## Use an organization release server

By default the CLI uses your sync server for signed updates. To choose a separate release origin, put these settings above the first table in your private config. Obtain the organization's Ed25519 release key independently.

```toml
release_endpoint = "https://updates.example.org"
release_public_key = "ssh-ed25519 REPLACE_WITH_ORGANIZATION_RELEASE_KEY"
```

The override is local to this device. It affects `dotfiles self-update` and the update checks during sync. Snapshots continue to use `endpoint`. Vendor tools run their usual commands during `dotfiles update`.

Serve the signed bundle over HTTPS at these routes, with no redirects. The CLI sends no store bearer token to another origin, so the release server must permit these reads, for example over an organization's private network.

| GET route | Content |
| --- | --- |
| `/v1/release` | Signed `release.json` produced by `sign-release` |
| `/v1/release/VERSION/PLATFORM` | Corresponding binary, for example `/v1/release/2.7.0/darwin-arm64` serves `dotfiles-darwin-arm64` |

Publish the binaries before switching the manifest. Test with `dotfiles self-update --check`. The CLI verifies the signature and downloaded checksum and never falls back to another source. The sync store's minimum client version still applies. If the release origin is behind that minimum, publish a compatible signed build there before syncing. Remove `release_endpoint` and restore the original trusted release key to return to the default.

## Prepare a signed bundle

These steps are for maintainers distributing the CLI through a storage server.

1. Update the version in [cli.go](../internal/client/cli.go), sign the commit, and create a matching signed `vX.Y.Z` tag. Push the commit and tag. The [build workflow](../.github/workflows/build.yml) publishes the four binaries and `SHA256SUMS` on a matching version tag.
2. Review the workflow, tagged source, and published assets. On a trusted workstation, check out the tag in a clean working tree. Configure the release public key in your private config and make the matching private key available through the SSH agent. Keep both the config and private key off CI and the server.
3. Run the following from the repository root with Go, Git, OpenSSH, and the GitHub CLI. Set `minimum` to the oldest compatible client version. Raise it before deploying an incompatible snapshot format.

```sh
(
  set -eu
  tag=$(git describe --tags --exact-match HEAD)
  minimum=2.3.1
  git verify-tag "$tag"
  test "$(git rev-parse "$tag^{commit}")" = "$(git rev-parse HEAD)"
  test -z "$(git status --porcelain)"
  work=$(mktemp -d)
  out="$work/bundle"
  mkdir "$out"
  gh release download "$tag" --dir "$out"
  go build -buildvcs=true -o "$work/maintainer" ./cmd/dotfiles
  "$work/maintainer" sign-release --dir "$out" --minimum "$minimum"
  echo "$out"
)
```

The signing tool checks the platform and clean Git revision embedded in each binary, compares the checksums, and signs the version, minimum, and hashes in `release.json`. These checks depend on a trusted build workflow. The final line prints the bundle directory.

## Serve a signed bundle

Copy the four binaries, `SHA256SUMS`, and `release.json` to a new directory outside the checkout. Make it readable by UID `48043`. On the Linux server, select the [release overlay](../compose.releases.yaml) alongside the base Compose file and any existing overlays.

```sh
export COMPOSE_FILE=compose.yaml:compose.releases.yaml
export DOTFILES_RELEASE_DIR=/srv/dotfiles/releases/current
(cd "$DOTFILES_RELEASE_DIR" && sha256sum -c SHA256SUMS) &&
  docker compose up -d --build --force-recreate --wait
```

Keep the same variables set for management commands. Leave the mounted directory unchanged. For later releases, point `DOTFILES_RELEASE_DIR` at a fresh verified directory and recreate the service.

The server checks binary hashes at startup. Clients verify the signature against their configured public key. Test from an enrolled device with `dotfiles self-update --check`.

Without the overlay, the base deployment offers no CLI updates or minimum-version enforcement. With a bundle, clients below the minimum receive HTTP 426 for snapshot requests. The server treats clients without a version header as version `2.3.1`. Authenticated release downloads remain available for upgrades.

### Local release qualification

For a local build from a clean signed tag, use `GITHUB_REF_TYPE=tag GITHUB_REF_NAME=$(git describe --tags --exact-match HEAD) DOTFILES_BUILD_DIR="$out" ./scripts/build.sh` in place of the download step. The tag build verifies the tag and commit against the approved signers. Check the hashes and use the same maintainer signing and deployment procedure. Never publish an unsigned store manifest.
