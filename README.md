<p>
  <a href="https://github.com/Denihan-Systems">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset=".github/brand/denihan-systems-white.png">
      <img src=".github/brand/denihan-systems-black.png" width="240" alt="Denihan Systems">
    </picture>
  </a>
</p>

# ⌘ Dotfiles

**Encrypted configuration sync for Macs on a Tailscale network.**

Choose the files and settings you want to share, preview the changes with `dotfiles sync -n`, then run `dotfiles sync` on each Mac. The CLI encrypts each revision locally. A self-hosted Laravel Go service stores a separate history for each user.

This repository contains the software. Keep configuration files, signing keys, backups and snapshot history outside the checkout.

[Install on another Mac](#connect-another-mac) · [Set up your first client](#choose-what-to-track) · [Run the server](#host-and-develop)

[Homebrew sync](#sync-homebrew-changes) · [Standalone migration](#standalone-clis-and-homebrew-migration) · [Tracking rules](#share-tracking-rules) · [CLI updates](#cli-updates) · [Software updates](#software-updates) · [Connect another Mac](#connect-another-mac) · [Tracking](#choose-what-to-track) · [Recovery](#conflicts-and-recovery) · [Enrollment](#enroll-tailnet-users) · [Hosting](#host-and-develop)

```console
$ dotfiles sync -n
Dotfiles  ·  sync
  ↑ Update ~/.config/zed/settings.json · line 4 · 1 → 1 lines · 1162 → 1162 bytes
  Revision 8 · 1 outgoing · 0 incoming
  Preview only. No changes made.
```

## Sync Homebrew changes

Install or uninstall normally with Homebrew, then run `dotfiles diff` or `dotfiles sync`. For example, removing a formula on one Mac produces a plan like this.

```console
$ dotfiles sync
  ↑ 1. Uninstalled formula tree-sitter-cli locally
  Share Homebrew changes? [all / numbers e.g. 1,3 / local / cancel] (all)
```

Press Enter to share every change. Enter numbers to share just those changes and keep the others local, or enter `local` for none. Review and approve the combined plan. On the second Mac, run `dotfiles sync`. It shows the corresponding `Homebrew will uninstall formula tree-sitter-cli` and runs Homebrew on approval. `--yes` shares all newly detected changes and applies the incoming plan without prompting. Preview first when unsure.

- Track `.config/workstation/software.toml` in `files`. The first full sync installs missing selections, remembers existing extras locally and honors removals from a previously verified manifest. An upgrade cannot reliably distinguish an earlier local uninstall from an incomplete setup. Later syncs compare requested formulae and casks against the last successful inventory on this Mac. Versions, dependency-only formulae and arbitrary install scripts stay outside sync.
- Local-only decisions survive subsequent syncs. Reinstalling a locally removed package brings it back in line with the shared selection. Use `packages add` or `packages remove` to change the shared selection explicitly. The next sync reconciles the result. Independent local and remote Homebrew changes merge by package. Conflicting manual manifest edits stop for review.
- No forced removal, dependency bypass, cask zap or automatic dependency cleanup. If Homebrew refuses a change, fix the reported issue and retry sync. Completed actions stay in place. Review pending changes with `dotfiles diff`.
- Use `dotfiles sync --manual-packages` for one file-only pass or set top-level `manual_packages = true` for this Mac. Returning to automatic sync reconciles pending changes. Push, pull, restore and the daemon never run package commands. Run a full sync after pull to reconcile Homebrew.

## Standalone CLIs and Homebrew migration

Run `dotfiles standalone` to audit the local machine without connecting to the service. Run `dotfiles standalone --apply` to review and repair only these tools. An approved `dotfiles sync` also handles the migration. `dotfiles diff` previews it. After the first installation, open a new login shell and run `dotfiles doctor` to verify the installation.

Choose how to manage each tool in your own config. For example, Vite+ and Proton Pass CLI support all three setups.

- **Existing standalone install** — Leave the tool out of both `[standalone]` and the shared Homebrew manifest. The native updater still runs when the executable is on PATH.
- **Homebrew** — Leave the tool out of `[standalone]` and share its formula like any other package.
- **Managed migration** — Add only the corresponding `[standalone]` rule below. Review the plan before approving replacement of a Homebrew install.

The Vite+ settings file can sync independently. If v2.5.1 removed a wanted formula from your shared list, review `dotfiles diff` on a Mac with the formula installed and share it again.

If a cask install stops during extraction, inspect `brew list --cask --full-name` and `brew info --cask <name>` before retrying. A pre-existing app and a stale staging link are separate problems. Avoid force installs or manually deleting Homebrew files. `dotfiles sync --manual-packages` lets you receive files while you resolve the cask.

The following entries in the private config enable built-in Homebrew migrations. Use the exact labels and command names.

```toml
[standalone]
vite-plus = "vp"
proton-pass-cli = "pass-cli"
laravel = "laravel"
mise = "mise"
```

| Tool | Verified destination | Source |
| --- | --- | --- |
| Vite+ | `~/.local/share/vite-plus/bin/vp` | [Official installer](https://www.viteplus.dev/guide/) pinned by SHA-256. Refreshes shims, installs Node LTS and current Bun, then retires the matching [Homebrew package and tap](https://www.viteplus.dev/guide/homebrew). |
| Proton Pass CLI | `~/.local/bin/pass-cli` | Stable binary selected by platform and checked against the [vendor manifest](https://proton.me/download/pass-cli/versions.json). The Proton Pass desktop app stays in place. |
| Laravel CLI | `~/.laravel/bin/laravel` | [Release installer](https://github.com/laravel/cli-releases/releases) with a matching SHA-256 and PATH editing disabled. |
| mise | `~/.local/bin/mise` | [Release installer](https://github.com/jdx/mise/releases) with a matching SHA-256. |

The plan checks both the user executable and installed Homebrew package names. Standalone ownership wins over an obsolete shared package entry. Sync removes that entry from the shared manifest. The CLI verifies the replacements by absolute path and checks the inventory again before invoking any Homebrew uninstalls. A matching old Cellar link can be moved aside during installation. Other unexpected links stop the repair. No tap is trusted automatically. No force, zap or dependency cleanup flags are used.

If a check fails, the working Homebrew copy stays installed. Fix the cause and retry. A signed manifest or a completed vendor install can survive a later failure. A user can also install directly with the vendor, then run the audit again. Use `--manual-packages` for file-only sync. Push, pull, daemon and restore never run vendor installers.

### Add another standalone program

Other labels, including Tailscale, report command availability. To automate a single executable from a trusted HTTPS download, add a machine-local installer. Use the correct binary and publisher SHA-256 for this machine. The binary must support `--version` on standard output. Archives and custom shell commands are unsupported.

```toml
[standalone]
example = "example"

[installers.example]
command = "example"
url = "https://example.org/releases/example-darwin-arm64"
sha256 = "REPLACE_WITH_THE_64_LOWERCASE_HEX_DIGITS"
brew = ["formula owner/tap/example"]
```

Merge the label into the existing standalone table. Each installer targets `~/.local/bin/<command>`. The optional `brew` list names exact formulae or casks to remove only after verification. Custom download locations, digests and removal authorizations stay local, even with shared tracking rules. Review them on each machine and keep credentials out of URLs. This is initial installation and migration. Continue using the vendor’s own update command for custom tools.

## Share tracking rules

On the source Mac run `dotfiles sync --sync-config`. On the second Mac preview `dotfiles sync --sync-config -n` and run it again without `-n` to join. This saves `sync_config = true` locally. Thereafter a normal sync shares the file selection, review list, selected settings, discovery preference and standalone tool checks. The encrypted snapshot contains this selection under `#tracking`. The endpoint, encryption key, signing identity, package automation switch and local decisions stay on each Mac. A new Mac still needs the private config once.

Incoming selection edits may reformat TOML and remove comments. Concurrent rule changes stop sync. Compare `dotfiles export --path '#tracking' --out rules.json` with the private config and reconcile the selections before retrying. Set `sync_config = false` to opt out locally. Restart a running daemon after config edits. Use the same CLI version on both Macs before sharing rules.

## CLI updates

For an existing installation, connect to Tailscale and run:

```sh
"$HOME/.local/bin/dotfiles" self-update --check
"$HOME/.local/bin/dotfiles" self-update --yes
"$HOME/.local/bin/dotfiles" version
```

The version offered comes from your store's signed release bundle. Moving a Git repository, deploying a new storage server or creating a tag does not update that bundle. If the store offers an older version, ask its maintainer to [publish the CLI release](#publish-a-cli-release). For manual installation use [Denihan Systems releases](https://github.com/Denihan-Systems/dotfiles/releases/latest) and verify the binary against the checksum for the same tag. Keep your private configuration and signing keys in place.

Starting with v2.4.0, `sync`, `push`, `pull` and `restore` check compatibility on the first request to the private store. A current client makes no extra request. The service offers the GitHub Actions binaries approved for that deployment. Sync never builds source or needs a GitHub login.

```console
$ dotfiles sync
  ↑ CLI 2.4.2 → 2.4.3 · available
  Install the signed CLI update? [y/N] y
  ↓ Downloading dotfiles 2.4.3
    [█████████░░░░░░░░░]  50%  3.5 MiB / 7.0 MiB  ·  1.8 MiB/s  ·  2.0s
```

From v2.4.2, downloads handled by dotfiles show a live progress bar on terminal stderr. Unknown sizes show bytes received, speed and elapsed time. Redirected stderr gets a start line and a final summary. Verification follows the download. External installers control their own output.

- Accept to install and restart the original command with the same arguments. The new process reads the latest snapshot and computes a fresh plan. Approving the upgrade leaves package and file prompts in place.
- Enter, EOF or a decline keeps the installed binary. Compatible clients continue. If the server requires a newer version, the command stops before applying the sync plan. A failed install also stops the command. Run `dotfiles self-update` to retry.
- `dotfiles sync --yes` approves the CLI upgrade **and** sync plan. Use `--skip-update` to skip optional upgrades on a particular invocation. Neither flag bypasses the minimum. Dry runs, diff, status, doctor and daemon never install an update. Restart an existing daemon after upgrading.
- `dotfiles self-update --check` verifies the signed release and displays versions. Use `dotfiles self-update` to install with confirmation or `dotfiles self-update --yes` for only the CLI. This command accepts new TOML fields so it can recover when a newer machine shared new options. It never changes the config.
- Older clients require a one-time install from [Releases](https://github.com/Denihan-Systems/dotfiles/releases). Follow the binary step in [Connect another Mac](#connect-another-mac) and keep your config and sync state. Clients without a pinned release key or with another installation path should continue using manual release installs.

Starting with v2.5.0, set top-level `release_public_key` to the maintainer’s Ed25519 SSH public key without a comment. Verify it with the maintainer through a trusted channel. This lets each user keep a separate snapshot signing key or disable snapshot signing. When omitted, the CLI uses the enabled snapshot signing key as before. Upgrade older clients before adding this field. Neither key setting travels with shared tracking rules.

The client verifies the manifest with the pinned SSH public key in a separate signing namespace. It checks the platform SHA-256 and runs a version probe before atomically replacing the regular executable at `~/.local/bin/dotfiles`. Symlinks and downgrades are refused. A failed restart restores the original executable. For a later regression, the previous version is at `~/.local/bin/.dotfiles-rollback`. Stop the daemon, check its version and the server minimum before restoring it. The service cannot sign releases. It can withhold updates or deny requests.

## Software updates

Run `dotfiles update` on each Mac to update installed software and clean caches without a confirmation prompt. Use `-n` to preview the plan first. Updates run vendor commands from your home directory and work without your sync config or the tailnet.

```sh
dotfiles update -n                 # Offline plan, no vendor commands
dotfiles update --check            # Ask supported vendors about available updates
dotfiles update                    # Update all available tools, then clean caches
dotfiles update vp pass-cli        # Update these two tools, then clean caches
dotfiles update tools -v           # Show the global mise upgrade output
dotfiles update tools --no-cleanup # Update global mise tools and skip cleanup
```

The terminal shows the current step while it runs. The summary keeps recognized version changes and warnings, plus recent output if a command fails. Use `-v` for the full plan and vendor logs. Existing scripts can still pass `-y` or `--yes`.

Steps marked `(standalone)` use the native updater. These steps skip executables that resolve to a Homebrew Cellar or Caskroom. Steps run in the order below. A full run skips unavailable tools. A specifically requested step must be available. An update failure stops the run, leaves completed steps in place and prints a retry command. `--check` continues through failures and returns a nonzero status if a check fails. It uses locally available Homebrew metadata and can refresh vendor caches. A step without a read-only check is labeled and skipped. A check cannot guarantee that a later install will succeed.

| Step | What it updates |
| --- | --- |
| `mise` | Standalone mise and its plugins via `mise self-update`. A manual update uses a zero release-age delay. Daily automatic checks retain your normal settings. |
| `tools` | Global mise tools via `mise upgrade --global --minimum-release-age 0s --no-prune`. Requests set to `latest` follow new major versions. Explicit ranges and project pins stay intact. |
| `brew` | Homebrew and its metadata via `brew update` |
| `formulae`, `casks` | Installed, unpinned Homebrew software, including local-only installs. Normal Homebrew exclusions apply. |
| `search` | The installed Search cask, which declares automatic updates and needs a separate greedy upgrade |
| `vp` | Standalone Vite+, its shims, Node LTS, current Bun and global Vite+ packages. Keeps project manifests and runtime pins intact. |
| `pass-cli` | Proton Pass CLI via its built-in updater on its existing release track |
| `laravel` | Standalone [Laravel CLI](https://github.com/laravel/cli-releases/releases) using the latest stable vendor installer with shell PATH edits disabled |
| `skills` | Global skills via `skills update --global`. The skills CLI itself belongs to the mise tools step. |
| `rust` | Rustup and installed toolchains |
| `container` | [Apple Container](https://github.com/apple/container/releases). A newer signed package is saved in Downloads, signature-checked and opened in Installer. Finish the installation there. |

Laravel and Apple Container use the official GitHub release metadata and require a matching SHA-256 digest. Existing downloads are never replaced. Use `dotfiles standalone` to audit installation methods before updating. Apps such as Tailscale use their own update controls. The dotfiles binary itself is distributed through signed Git tags and GitHub Releases.

### Cleanup and retries

`dotfiles cleanup` previews the cache commands. `dotfiles cleanup --apply` runs them, or select one with `dotfiles cleanup uv --apply`. The steps cover mise cache pruning, Homebrew cleanup, the Bun package cache, uv cache pruning and npm cache verification. Vite+ task caches are project-specific. Run `vp cache clean` inside a Vite+ workspace when needed. Homebrew cleanup can remove older package versions. Cache removal may require downloading packages again. No dependency autoremove or mise tool pruning runs. `dotfiles purge` is a preview of project artifacts using Mole.

Both full and targeted updates run all available cache cleanup steps once after the updates succeed. Use `--no-cleanup` to skip this. Previews, version checks and failed updates skip cleanup. Retry a failed step with a command such as `dotfiles update casks -v`. Updates, installs and sync writes share a lock. Vendor upgrades remain separate from CLI compatibility checks.

## Connect another Mac

1. Connect to Tailscale with the account allowed to reach the service. Download the matching standalone binary and SHA256SUMS from the same trusted release. Apple Silicon uses `dotfiles-darwin-arm64`. The binary is a command-line program. No build tools, checkout, Node or Bun are needed to sync.
2. Transfer **only** `~/.config/dotfiles/config.toml` privately from your other Mac. This is the decryption and access key. Keep a separate secure backup. Never put it in a repo, issue, shared folder or chat. Leave the other Mac’s local state behind.
3. From the download directory, verify and install the binary. Substitute the actual location of your transferred config. Keep any existing config safe before installing.

```sh
grep '  dotfiles-darwin-arm64$' SHA256SUMS | shasum -a 256 -c - &&
  install -d "$HOME/.local/bin" &&
  install -m 755 dotfiles-darwin-arm64 "$HOME/.local/bin/dotfiles"
install -d -m 700 "$HOME/.config/dotfiles"
install -m 600 /private/path/config.toml "$HOME/.config/dotfiles/config.toml"
~/.local/bin/dotfiles pull -n
~/.local/bin/dotfiles pull
```

An identical file can be adopted. A different existing file stops the whole plan before writes, even with `--yes`. Compare it first. Move the files you want to replace to a private backup directory outside the tracked paths, preserving their relative paths. Run pull again. The CLI never moves preexisting files to Downloads automatically.

4. Install Homebrew through its own installer if needed. Run `dotfiles diff` to preview software changes and `dotfiles sync` to apply them. Review the standalone plan before approving sync. If you use signed revisions, make sure your SSH agent has the matching key. Run `dotfiles doctor` and `dotfiles sync -n` before the first sync.

### Migrating an existing setup

Back up the checkout and private configuration separately. Stop existing sync jobs. Install the client in a separate directory and use `dotfiles pull -n` to review conflicts. Keep the old checkout until you verify the new client's history and a clean sync preview. Avoid sharing shell history, device-specific settings, agent sockets or credentials.

## Commands

| Command | Effect |
| --- | --- |
| `dotfiles sync -n` / `status` / `diff` | Preview directions, package names, changed spans, recognizable JSON/TOML field names and conflicts without writes |
| `dotfiles sync` | Review one plan, sign outgoing files and apply incoming ones |
| `dotfiles push` / `pull` | Only send / receive. Pending changes remain on the other side |
| `dotfiles doctor -v` | Show config path, signing mode, revisions, installed tools and every tracked resource |
| `dotfiles daemon --interval 30s` | Run push-only in this terminal until Ctrl-C. No login service |
| `dotfiles history --limit 5` | List revision times and changed paths |
| `dotfiles export --path .zshrc --out /private/path/remote` | Write a private copy to a new file. Add `--revision 3` for history |
| `dotfiles restore latest -n` | Preview recovery of missing files and incoming changes |
| `dotfiles restore 3` | Stage the selected revision locally. Review with sync before publishing |
| `dotfiles self-update [--check]` | Install or check the signed CLI release |
| `dotfiles update --check` | Check available versions without installing |
| `dotfiles update [STEP ...]` | Run all or selected updates and clean caches |
| `dotfiles cleanup` / `purge` | Preview cache cleanup / project artifacts |
| `dotfiles standalone` / `standalone --apply` | Audit or repair vendor installations independently of file sync |
| `dotfiles packages -v` | Inspect software, standalone binaries and missing packages |
| `dotfiles packages add formula jq` | Add a formula to the local shared selection. Run sync to publish |
| `dotfiles packages remove cask example` | Remove from the selection. Automatic sync proposes uninstalling it |
| `dotfiles packages install` | Review and install missing selections via Homebrew |
| `dotfiles help sync` | Show flags for a command |

For commands that read the private config, use `--config PATH` after the command to choose another file. Use `-n` or `--dry-run` for a preview and `-y` or `--yes` to accept a reviewed plan. Sync, restore and install default to declining confirmation on EOF. Errors exit nonzero. Sync never initiates bulk upgrades or dependency pruning. Review the package plan before accepting it.

## Choose what to track

For a new user with **no existing history**, run `dotfiles init --endpoint https://dotfiles.example.ts.net`. Edit the generated private TOML. TOML supports comments, lists and tables so the choices are readable without a CLI. Select signing and [enroll the account](#enroll-tailnet-users) before the first push. Use optional tracking rule sync for future selection changes.

```toml
endpoint = "https://dotfiles.example.ts.net"
key = "keep-the-generated-random-key"
discover = true
files = [".zshrc", ".config/zed/settings.json", ".config/workstation/software.toml"]
review = [".zshrc", ".config/workstation/software.toml"]

[signing]
enabled = true
public_key = "ssh-ed25519 REPLACE_WITH_PUBLIC_KEY_WITHOUT_COMMENT"

[standalone]
laravel = "laravel"
mise = "mise"
```

- Each path is relative to HOME. No globs. Omit `.zshenv` to leave it local. To stop tracking a path, remove it from both `files` and `review`. Normal sync keeps the existing remote copy. Removing a file locally never requests a shared deletion.
- Whole files are exact UTF-8 text, including comments, removals and trailing newlines. This includes **all** Zed settings. Keep tokens and private machine settings out of tracked files. Add sensitive paths to `review` so the daemon stops for foreground review. A daemon also stops publishing when a new resource, conflict or Zed tool permissions need review. It checks local content before contacting the service, stays offline while idle and never applies incoming files. Restart the daemon after editing the private config. Signing may prompt through the SSH agent.
- An optional `[settings]` table maps paths to a list of keys for individual single-line `key = value` entries. Comments on separate lines and unselected settings stay local. Sectioned files, duplicate selected keys and multiline values are unsupported. Use whole-file ownership only when every value is safe to share.
- Discovery remembers candidate filenames under `~/.config` on the first successful foreground sync. Later syncs report newly seen files once, without collecting their contents. Discovery skips Raycast extensions, bundled Herdr assets, Vite+ activation scripts, backup files, locks and generated caches. After a staged pull it learns the destination Mac’s existing files silently. It shows ten names and a count for larger batches. Previews never acknowledge them. Scanning skips links, hidden files, common caches, sensitive paths, generated mise locks and deep trees. Add a path manually to share it.
- The optional software manifest is a generated TOML file with `Formula` and `Cask` string arrays. Use `packages add` and `remove` to edit it. Include tap-qualified names when needed. Standalone entries map labels to commands. Built-in and locally pinned installers participate in automatic sync. Other labels are health checks.

### Remove previously shared entries

Use the authoritative Mac with the complete selection. First edit its private config and preview `dotfiles sync --drop-untracked -n`. Check **every** path marked Untrack. Then run `dotfiles sync --drop-untracked` and approve the plan. This publishes a new signed snapshot without those entries. It retains local files and immutable older revisions. It refuses unseen changes and first-run removal. With a partial selection, ordinary sync is safer because it retains entries needed by other Macs. Machines with rule sync enabled receive the selection on sync. Otherwise transfer the revised private config privately.

## Conflicts and recovery

Each resource is compared with its last verified local digest and the latest authenticated snapshot. Independent resources converge together. Identical edits converge without a new revision. Concurrent edits to the same file or flat setting stop for review. For ordinary text, add `--merge` to export to produce a three-way merge in a new file using `diff3`. Review it before copying it back. Overlapping edits, structured formats and sensitive files require manual comparison.

1. Run `dotfiles history` and `dotfiles export --path .config/zed/settings.json --out ./remote.jsonc` in a private scratch directory. Compare in your editor and keep a copy of any work you might need.
2. Merge manually and run `dotfiles sync --resolve local:.config/zed/settings.json -n` to preview uploading your result. Choose `remote:` to replace your conflicting copy instead. Repeat the flag for each conflict. Remove `-n` to proceed. If you made both copies identical, a normal sync suffices.
3. If a write fails or the service is offline, fix the reported problem and retry. Writes are atomic per file. Already verified files can advance independently. A published revision can survive an interrupted apply. Restore refuses local edits and never publishes. Files absent in a selected historical revision are left alone.
4. Keep `~/.local/state/dotfiles-v2` private. It contains last received, published and applied revisions, digests and discovery names. A damaged baseline, divergent history or rollback stops sync. Preserve state and files before recovery. With genuinely lost state, pull into an empty home and compare. A fresh client trusts its first authenticated head.

## Host and develop

The Go module contains two executables. Their code lives in these directories.

| Directory | Purpose |
| --- | --- |
| `cmd/dotfiles/` | CLI entry point |
| `internal/client/` | Command handling, sync, package management and signed CLI releases |
| `internal/maintenance/` | Vendor updates, cache cleanup and the shared operation lock |
| `internal/terminal/` | Output filtering and download progress |
| `internal/protocol/` | Wire format and validation shared by client and server |
| `server/` | Laravel Go storage service and its Dockerfile |

Tests live alongside the code they exercise. The Compose files at the root run the server with an optional signed CLI bundle.

Build with Go 1.27 or newer and OpenSSH. Run `./scripts/check.sh` for both applications and `./scripts/check-docker.sh` for an isolated Compose test with disposable data. Build the client with `go build -o dist/dotfiles ./cmd/dotfiles` or all four client targets with `./scripts/build.sh`. Build the server with `go build -o dist/dotfiles-server ./server`. Tests use temporary homes, a disposable SSH agent, fake Homebrew and loopback HTTP. GitHub Actions tests macOS and Linux, builds four binaries with SHA-256 checksums on main and uploads a release on a version tag.

### Publish a CLI release

The maintainer sets the version in `internal/client/cli.go`, signs the commit and matching `vX.Y.Z` tag and pushes both. Wait for Actions to publish the release. Review the workflow and signed source. On a trusted Mac with a clean checkout of the tag, run the following with the correct tag and supported minimum.

```sh
(
  set -eu
  tag=v2.5.6
  git verify-tag "$tag"
  test "$(git rev-parse "$tag^{commit}")" = "$(git rev-parse HEAD)"
  test -z "$(git status --porcelain)"
  out=$(mktemp -d)
  gh release download "$tag" --repo Denihan-Systems/dotfiles --dir "$out"
  go build -buildvcs=true -o dist/maintainer ./cmd/dotfiles
  dist/maintainer sign-release --dir "$out" --minimum 2.3.1
  echo "$out"
)
```

Only the maintainer builds the signing tool locally. It inspects the four Go binaries for matching clean source revision and platforms, checks SHA256SUMS, then signs the versions and hashes with the configured SSH agent. Keep the signing key and config off CI and the host. Build metadata and checksums alone do not prove provenance. Trust the publishing workflow and review the assets before signing.

Deploy the resulting bundle to promote the release. Keep the minimum low for compatible changes. Raise it **before** enabling an incompatible snapshot format. Requests without version headers are treated as legacy 2.3.1 clients. Below the minimum the store returns HTTP 426 for reads and writes. Authenticated release downloads remain available.

### Enroll tailnet users

Each person has one independent encrypted history at the same HTTPS origin. Use a device signed in to the person's own Tailscale account. For a new user, install the CLI, run `dotfiles init --endpoint https://dotfiles.example.ts.net`, choose files and signing settings, then run `dotfiles server-key`. Give the operator only the exact Tailscale login and the resulting 64-character digest through a trusted channel. Keep the TOML and SSH private key on that person's devices. For an existing history, reuse the original private config.

The operator maintains a root-only `/etc/dotfiles.env` (mode 600) outside the checkout. Replace the example origin, logins and digest placeholders. Keep the JSON array on one line, single-quoted as shown.

```dotenv
APP_URL=https://dotfiles.example.ts.net
DOTFILES_USERS='[{"login":"alice@example.com","auth_sha256":"ALICE_DIGEST"},{"login":"bob@example.com","auth_sha256":"BOB_DIGEST","quota_bytes":2147483648}]'
```

- Match the exact `Tailscale-User-Login` forwarded by [Tailscale Serve](https://tailscale.com/docs/features/tailscale-serve#identity-headers). Serve strips incoming identity headers. Tagged client devices lack user headers. The API requires a loopback peer, one enrolled login and that user's bearer token on every snapshot and release request. Restrict local access to the server host and grant service access only to intended tailnet users. Never use Funnel.
- Every client keeps its own key. The server uses the digest as a fixed directory name under `/data/users/`. Login changes can retain the same digest after the operator verifies the identity. Duplicate logins or digests prevent startup. Adding another Mac for the same person needs no new entry.
- Add or remove a row and recreate the service with the same Compose files. Removal revokes access on restart and preserves the user's history. Stop the service to disable every account. There is no public registration or first-request claim.
- The default quota is 1 GiB per account. Each revision counts at least 4 KiB. Set a larger positive `quota_bytes` to allow more writes after HTTP 507. Reads remain available. Monitor free space, inodes and backups across accounts.
- After enrollment, the new user reviews `dotfiles push -n` on their source Mac, then runs `dotfiles push`. Follow [Connect another Mac](#connect-another-mac) for subsequent devices.

### Migrate the original store

1. Record the current verified revision with `dotfiles history` and confirm that `dotfiles server-key` matches the original `DOTFILES_AUTH_SHA256`. Stop the old Compose service before starting the new writer. Back up the entire data directory, original environment file and deployment separately from the client key.
2. **Keep the original `DOTFILES_AUTH_SHA256` line** in the environment file and put that same digest in the original owner's `DOTFILES_USERS` row. This variable selects the old flat layout only. It grants no access without enrollment. Omit it for fresh installations. Never reassign it to a different key.
3. Reuse `/srv/dotfiles/data` unchanged. The matching account continues reading and appending `/data/1.sealed`, `/data/2.sealed` and so on. Other accounts start in separate directories. Startup rejects unmapped flat files, gaps and invalid revision entries. No re-encryption, renumbering or client reset is needed.
4. Start the new Compose project below. If the old server offered updates, use the release overlay from the first start to retain the minimum client version. Verify the original history and preview sync **before** allowing new writes. Confirm each additional user sees their own history.
5. For rollback, stop the new writer first. The old image can serve only the original flat history with the original digest. Restrict the tailnet grant to that owner before restarting it. Preserve the entire current directory, including all new users' subdirectories. Restoring an older backup can discard newer revisions.

### Run the Laravel Go server

The [server](server/main.go) started from `laravel new server --go` in a temporary directory. The API uses the scaffold's bootstrap and routes with [Laravel Go](https://laravel.com/go/docs/installation) v0.4.0, a beta pinned in `go.mod`. Its stateless middleware authenticates requests and preserves the existing `/v1` protocol. The filesystem stores opaque snapshots. It needs no frontend, database, sessions or Laravel encryption key. A directory lock enforces one new server per local data directory. Use a filesystem that supports advisory locks, hard links and directory sync.

The [Dockerfile](server/Dockerfile) builds the server from Go source for the target architecture. The [Compose service](compose.yaml) runs it as 48043:48043 with a read-only root, dropped capabilities and a writable data mount. On Linux, host networking keeps the listener on `127.0.0.1:18943` for the host's Tailscale proxy. There are no published Docker ports. Use a recent Docker Engine and Compose v2.24.4 or newer.

From a reviewed checkout on the Linux host, run as an operator with access to Docker and the environment file. Create the data directory only for a fresh store. For existing stores check that UID 48043 can read and write the directory and read each revision.

```sh
# Fresh installation only
install -d -m 700 -o 48043 -g 48043 /srv/dotfiles/data

# For signed client updates, set COMPOSE_FILE as described below first.
docker compose config --quiet
docker compose up -d --build --wait
docker compose ps
curl -fsS http://127.0.0.1:18943/up
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18943/v1/0  # expect 401
```

Define a private [Tailscale Service](https://tailscale.com/docs/features/tailscale-services) for TCP 443, approve a tagged service host and limit grants to enrolled users. On the host run `tailscale serve --service=svc:dotfiles --https=443 127.0.0.1:18943`. Set `APP_URL` to the actual HTTPS service origin. Keep the client endpoint unchanged when migrating an existing service. On the Mac verify with `dotfiles history` and `dotfiles sync -n`. For HTTP 401 check the client device's Tailscale login and compare the registered digest with `dotfiles server-key`.

**Signed client updates** use a separate [Compose overlay](compose.releases.yaml). Stage the four verified client binaries, SHA256SUMS and signed release.json in a dedicated directory readable by UID 48043, outside the repository. Keep the bundle immutable while mounted. The server checks all artifact hashes at startup. Each client checks the signature against its independently pinned public key.

```sh
export COMPOSE_FILE=compose.yaml:compose.releases.yaml
export DOTFILES_RELEASE_DIR=/srv/dotfiles/releases
(cd "$DOTFILES_RELEASE_DIR" && sha256sum -c SHA256SUMS)
docker compose up -d --build --wait
```

Keep both variables set for subsequent management commands. To publish another bundle, point `DOTFILES_RELEASE_DIR` at a fresh verified directory and run `docker compose up -d --force-recreate --wait`. Verify from a client with `dotfiles self-update --check`. The server and client versions can now advance independently. The base Compose file alone disables updates and minimum-version enforcement.

**Without Docker**, build `go build -o dist/dotfiles-server ./server`. Supply the same environment, plus absolute `DOTFILES_DATA` and optional `DOTFILES_RELEASES` directories. Run the binary with no arguments, or use `route:list` to inspect the API. Only `127.0.0.1` is supported. Set `SERVER_PORT` to change the default port. The former `dotfiles serve` command has been removed.

Each upload is a complete gzip-compressed AES-256-GCM snapshot. A domain-separated HMAC derives distinct encryption and bearer keys. Optional OpenSSH signatures bind revision number, previous blob digest and contents. Use a fresh history for a key or signing-mode change. The server accepts only the next numbered blob and cannot verify client signatures. Anyone with both a matching device identity and bearer token could append garbage to that account. File size is limited to 1 MiB, the serialized snapshot to 4 MiB and each upload to 8 MiB. The secret filter is a heuristic. Review selections carefully.

### Optional central authorization

The base service works independently. If you run a shared authorization service on the same Linux host, append `compose.tailnet.yaml` to `COMPOSE_FILE`. Set `TAILNET_SOCKET_DIR` to the service’s protected socket directory. The store needs read-only access to the directory and permission to connect to `auth.sock` as group 48043. Never mount the container engine socket.

For each request, the store checks the loopback proxy, Tailscale identity and bearer token first. It sends only `{"login":"alice@example.test"}` as JSON to `POST /dotfiles/authorize` over the Unix socket. Only HTTP 204 authorizes access. A timeout, denial or unavailable endpoint blocks the request. This works with unattended clients. No browser, extra CLI token or snapshot migration is required.

A standalone installation can use `TAILNET_ACCESS_FILE` for a local JSON policy keyed by Tailscale subject, for example `{"userid:123":"alice@example.test"}`. This is a second restriction if both settings are enabled. It never bypasses a failed live check. Keep enrollment data and credentials outside Git.
