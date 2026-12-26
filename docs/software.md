[Dotfiles](../README.md) / Software

# Software

For declarative software management, see [Workstations](workstations.md). The sync and package commands below describe machines without a local host binding.

Software management is optional. Start with a preview to see what Dotfiles would do on this device.

| I want to… | Start here |
| --- | --- |
| [Update installed software](#update-installed-software) | `dotfiles update -n` |
| [Install a standalone tool](#standalone-tools) | `dotfiles standalone --catalog` |
| [Add my own tool](#custom-installers) | Define a recipe in `~/.config/dotfiles/config.toml` |
| [Share Homebrew packages](#share-homebrew-packages) | Track `.config/workstation/software.toml` |
| [Install locked mise tools](#use-mise-across-devices) | `dotfiles mise tools` |
| [Clean caches](#clean-caches) | `dotfiles cleanup` |
| [Update Dotfiles itself](releases.md#update-the-cli) | `dotfiles self-update --check` |

The [bundled catalog](../internal/client/catalog.toml) defines what ships with the CLI. **You can update an installed tool without opting into installation.** Adding a bundled tool to `[standalone]` also enables installation and migration from Homebrew.

## Use mise across devices

Run `dotfiles mise` to list the available actions. You need a recent mise on `PATH`, such as [2026.12.18](https://github.com/jdx/mise/releases/tag/v2026.12.18). Commands run from your home directory with `--no-hooks --no-env` and automatic installation disabled. Review incoming mise files as code before using them. Syncing the files does not run these actions.

| Preview | What adding `--apply` does |
| --- | --- |
| `dotfiles mise tools` | Check global locks, then install missing tools with `mise install --locked` |
| `dotfiles mise bump` | Re-resolve global versions with `mise lock --global --bump` |
| `dotfiles mise macos` | Run the macOS defaults step for the active configuration |
| `dotfiles mise nix-profile` | Apply only the Nix manager in `[bootstrap.packages]` |

### Capture more macOS settings

On the source Mac, print suggestions for selected groups or omit the groups to check all six.

```sh
dotfiles mise capture finder keyboard
dotfiles mise capture
```

Capture reads a [fixed list of keys](../internal/maintenance/preferences.go) for the Dock, Finder, keyboard, trackpads, clock and screenshots. It prints TOML for stored values that mise does not already manage. It skips missing keys, unsupported types, arbitrary strings and entries that differ from an existing declaration. A stored value may still be an OS default. Review the choices, especially separate built-in and Bluetooth trackpad settings.

1. Copy the tables and lines you want into a new private `~/.config/mise/conf.d/desktop.toml`. Keep the table headers. When adding more later, merge keys into existing tables. Redirecting capture over a file that mise already reads would truncate it before inspection.
2. Run `dotfiles mise macos` on the source Mac. Captured values should already match. Add `".config/mise/conf.d/desktop.toml"` to `files` in your [private config](configuration.md), then review `dotfiles sync -n` before syncing.
3. Sync on the receiving Mac. Run `dotfiles mise macos` and review **all** proposed changes before running `dotfiles mise macos --apply`. The step includes existing [power and host settings](https://mise.jdx.dev/bootstrap/macos-host.html) and any system preferences you configured. Some can require administrator privileges.

Capture is a one-time export. Update the TOML to change a shared preference. Removing a line leaves its last value on each Mac. Some changes need an app relaunch. See [macOS defaults](https://mise.jdx.dev/bootstrap/macos-defaults.html) for individual dictionary entries, host scope and Dock applications.

### Share locked tools, including Nix

For command-line tools on Apple Silicon macOS or Linux x64, try the [experimental Nix backend](https://mise.jdx.dev/dev-tools/backends/nix.html). It uses mise's private store and works without system Nix. Choose a tool you do not already manage elsewhere. Merge the following keys into the corresponding tables in your private `~/.config/mise/config.toml`.

```toml
[settings]
experimental = true

[tools]
"nix:jq" = "latest"
```

For two Apple Silicon Macs, resolve the new tool on one Mac and inspect the [lockfile and dependency files](https://mise.jdx.dev/dev-tools/mise-lock-reference.html#native-dependency-sidecars).

```sh
mise lock --global --platform macos-arm64 nix:jq
mise lock --global --sidecars
dotfiles mise tools
```

Add `".config/mise/config.toml"`, `".config/mise/mise.lock"` and the individual files in any referenced sidecar directories to `files`. Discovery skips locks. Review new paths when versions change. Preview and sync the files together, then on the receiving device run `dotfiles mise tools` and `dotfiles mise tools --apply`. The lock check runs offline. The install preview can still contact the Nix index.

For a deliberate version change, preview `dotfiles mise bump` before running `dotfiles mise bump --apply` on one device. Review the lock and run `mise lock --global --sidecars` again. Update the file selection for any versioned paths that changed. Run `dotfiles update tools` to install the locked versions. Review the sync plan before sharing.

When moving a tool from Homebrew, verify the replacement before uninstalling the old formula. On a second device with shared rules enabled, preview with `dotfiles sync --manual-packages -n`, then run `dotfiles sync --manual-packages` to sync the rules, locks and files while keeping Homebrew tools installed. Review outgoing changes too. One-way `pull` skips new tracking rules.

Run `dotfiles mise tools` and `dotfiles mise tools --apply`. Check the executables in a new login shell before running `dotfiles sync -n` and approving Homebrew removals with `dotfiles sync`. If you haven't joined shared rules yet, add `--sync-config` to both file-only commands and review the selections before joining.

If you already use a [Nix user profile](https://mise.jdx.dev/bootstrap/packages/nix.html), you can instead put `"nix:jq" = "latest"` under `[bootstrap.packages]` and use `dotfiles mise nix-profile`. This requires Nix 2.24+ with `nix-command` and `flakes`. The profile follows its Nix source. Removing a declaration leaves the package installed.

For a project that already has a flake, [mise 2026.12.18](https://github.com/jdx/mise/releases/tag/v2026.12.18) also supports `mise nix lock --check` in that project. This checks the project's `flake.lock` offline, independently of the global `mise.lock`.

## Share Homebrew packages

Install Homebrew on each participating device. Add `".config/workstation/software.toml"` to the existing `files` list in your [private config](configuration.md). Dotfiles calls this file the software manifest. Use `packages add` to create it and choose a first package.

```sh
dotfiles packages add formula jq
dotfiles packages -v
dotfiles sync -n
```

The manifest contains `Formula` and `Cask` arrays of package names. You can use tap-qualified names. Versions and dependencies installed solely for other packages stay out of the selection.

Run `dotfiles sync` to review and approve the plan. On another device, track the same manifest and run `dotfiles sync -n` followed by `dotfiles sync`. The first full sync installs missing selections and keeps existing extras local. It can also apply removals from a previously verified manifest.

### Change the selection

Once the first inventory is saved, install or uninstall packages normally with Homebrew. Dotfiles compares the current list with the last successful inventory on that device. For example, after you uninstall a shared formula, sync asks which changes to share.

```console
  ↑ 1. Uninstalled formula jq locally
  Share Homebrew changes? [all / numbers e.g. 1,3 / local / cancel] (all)
```

Press Enter to share all listed changes, enter numbers to select a subset, or enter `local` to keep them all on this device. The CLI remembers local choices. Review the combined plan before confirming. If you share the removal, the next full sync on another device can propose uninstalling the formula there.

Previews assume you will share all newly detected changes. `--yes` shares them all and approves the resulting plan without prompting.

| Command | Effect |
| --- | --- |
| `dotfiles packages add cask firefox` | Add a cask to the local manifest. |
| `dotfiles packages remove formula jq` | Remove a formula from the local manifest. |
| `dotfiles packages install -n` | Preview missing selections. Omit `-n` to review and install them locally. |
| `dotfiles diff` | Preview changes to the shared list and local installations. |

Adding or removing a manifest entry takes effect locally right away. Run a full sync to publish it and reconcile installations. Independent inventory changes can combine by package. Conflicting manual edits to the manifest require [file conflict resolution](sync.md#resolve-a-conflict).

### Sync files only

Use `dotfiles sync --manual-packages` for one run or set `manual_packages = true` above the first TOML table on this device. The manifest still syncs as a file. Automatic package changes and standalone migrations resume on the next full sync with automation enabled.

Push, pull, restore, and the daemon never run package commands or vendor installers. If Homebrew refuses a change, resolve the reported issue and preview again. Dotfiles leaves completed actions in place and doesn't force removals, bypass dependency checks, or run `brew autoremove`.

## Standalone tools

### 1. Find the tool

Run `dotfiles standalone --catalog` to see the tools your CLI can install directly. This works offline without a config. Each line shows the TOML entry to copy, the installation path and the update command.

For example, the Proton Pass CLI has the label `proton-pass-cli` and the executable `pass-cli`. Use the label on the left in TOML and the executable in `dotfiles update pass-cli -n`.

### 2. Choose what Dotfiles should manage

**Migrating can uninstall matching Homebrew packages.** To keep a tool under Homebrew management, leave it out of `[standalone]`. If you only want to upgrade an existing installation, start with [the update preview](#update-installed-software).

To enable installation, add the entry to your [private config](configuration.md). If you already have a `[standalone]` table, add just the line below the header to that table.

```toml
[standalone]
proton-pass-cli = "pass-cli"
```

A label with no bundled or [private recipe](#custom-installers) only checks whether the command is on `PATH`.

### 3. Preview, apply and verify

1. Run `dotfiles standalone`. Review the destinations, any commands to run and any proposed Homebrew removals. This preview does not contact the sync server.
2. Run `dotfiles standalone --apply` to review and approve the local changes. Dotfiles verifies the replacement by its full path before removing matching packages.
3. Open a new login shell. For this example, run `command -v pass-cli` and check that it points to `~/.local/bin/pass-cli`. If another copy takes priority, put the destination directory earlier on `PATH`.

A full `dotfiles sync` can also perform the migration. Bundled selections in the sync config can remove matching entries from the shared Homebrew manifest. Private recipes and catalog-only selections keep the shared fallback for other devices. Use [file-only sync](#sync-files-only) to defer those actions. Vite+ migration also refreshes executable links, installs Node LTS and Bun, and can remove the old Homebrew tap.

### Codex CLI

Add `codex = "codex"` to your existing `[standalone]` table for automatic installation. Dotfiles verifies the SHA-256 of the [OpenAI installer](https://chatgpt.com/codex/install.sh) before running it with `CODEX_NON_INTERACTIVE=1`. A changed installer stops setup until the pin is reviewed. Dotfiles checks for `codex-cli` in the version output before removing the [Homebrew CLI cask](https://formulae.brew.sh/cask/codex). The desktop app is separate.

If you already installed the [Codex CLI](https://learn.chatgpt.com/docs/codex/cli), no config change is needed for updates. Put `~/.local/bin` first on `PATH`. Run `dotfiles update codex -n` to preview or `dotfiles update codex --no-cleanup` to run just `codex update`. Codex manages its own downloads during updates and may restart its background server, interrupting active work. The CLI has no read-only update check, so `--check` skips it. Normal output hides successful installer events. Use `-v` to see the raw Codex log.

## Custom installers

You can keep [private recipes in a separate catalog](workstations.md#add-a-trusted-recipe-locally) without sync credentials. Use a private recipe for a tool you want to manage yourself. You can do this without rebuilding Dotfiles. To add a tool for everyone who installs the CLI, follow [Add default software support](development.md#add-default-software-support).

Choose **one** example below. Both use the label `example` and the executable `demo`. Replace them with your own unused names. The label in `[installers.example]` must match the key in `[standalone]`, and both commands must match. Merge entries into existing TOML tables to avoid duplicate headers.

- [Use a helper](#private-install-and-update-commands) if a local script handles setup or needs arguments containing spaces.
- [Use the tool's own updater](#self-updaters-and-pinned-downloads) if the tool updates itself. You can also provide a verified download for the first installation.

For each standalone tool, shared tracking rules include only the label and command. Keep helpers and recipes private on each device. The CLI reserves bundled labels and update names.

### Private install and update commands

This example assumes you already have an executable helper at `~/.config/dotfiles/manage-demo`. It must accept `install`, `upgrade` and `check` as separate actions.

```toml
[standalone]
example = "demo"

[installers.example]
command = "demo"
install = ["~/.config/dotfiles/manage-demo", "install"]
update_command = ["~/.config/dotfiles/manage-demo", "upgrade"]
check_command = ["~/.config/dotfiles/manage-demo", "check"]
path = ".local/bin/demo"
version_prefix = "Demo "
```

Each array contains the executable followed by individual arguments. Use an absolute path or `~/` for the executable. Arguments are literal, including spaces, dollar signs and shell punctuation. The helper runs from your home directory. Keep helpers private, review their contents and use only trusted executables. Commands can run during a full sync or update. Arguments appear in previews, so keep credentials out of them.

- `dotfiles standalone` shows the proposed installation. `dotfiles standalone --apply` can run the helper with a minimal environment and verifies the resulting executable with `--version`. The default destination is `~/.local/bin/<command>`. Do not combine `install` with a download URL, digest, script or installer environment.
- `dotfiles update demo -n` previews the updater. `dotfiles update demo` runs it for the installed tool. Use the executable name when selecting a step. The updater inherits the normal maintenance environment.
- `dotfiles update demo --check` runs the optional read-only check. Omit `check_command` when the tool lacks a read-only check.

### Self-updaters and pinned downloads

If `demo` is already on `PATH` and supports these commands, this is the entire recipe.

```toml
[standalone]
example = "demo"

[installers.example]
command = "demo"
update = ["self-update --yes"]
check = ["self-update --check"]
```

Run `dotfiles update demo -n` to preview. A full update includes the step while the label is selected. Use either `update` or `update_command`, and either `check` or `check_command`. Each string in `update` or `check` is one invocation of `demo` with space-separated arguments. Dotfiles runs them in order without shell expansion or quoting. Only supply `check` for a command you have verified is read-only. Omit it to skip checks.

For automatic installation, add these fields under the same `[installers.example]` table. Replace the URL and digest with values for a trusted, reviewed vendor script.

```toml
url = "https://example.org/install.sh"
sha256 = "REPLACE_WITH_64_LOWERCASE_HEX_DIGITS"
script = "sh"
env = ["DEMO_NON_INTERACTIVE=1"]
path = ".demo/bin/demo"
version_prefix = "Demo "
brew = ["formula owner/tap/demo"]
```

- For a **direct executable**, omit `script` and `env` and use the binary's HTTPS URL and SHA-256. Archives and URLs with credentials, queries or fragments are unsupported.
- For a **script**, select `sh` or `bash`. The checksum covers the script. Review what it downloads and changes before trusting it to run as your user. The optional `env` list supplies literal installer flags in a minimal environment.
- The default destination is `~/.local/bin/<command>`. An optional home-relative `path` must end in `bin/<command>`. For scripts, set this to the location the vendor writes. Dotfiles verifies that executable with `--version` and uses it for updates even if another copy is first on `PATH`. The optional `version_prefix` must match the start of standard output.
- The optional `brew` list authorizes removal of the exact named packages after verification. Omit `update` and `check` for install-only tools.

## Update installed software

Start with a preview. Built-in updates work without a sync config or a connection to your server.

```sh
dotfiles update -n
```

Look for the step names on the left. Use one or more names to narrow the plan. For example, `dotfiles update formulae casks -n` previews just the Homebrew formula and cask upgrades.

**Updates run immediately without asking for confirmation.** Choose one command for the action you want.

| Command | What happens |
| --- | --- |
| `dotfiles update --check` | Ask vendors about available versions. This can refresh caches. Steps without a read-only check are skipped. |
| `dotfiles update tools` | Check the global mise lock and install missing locked tools. |
| `dotfiles update --no-cleanup` | Run all available update steps and keep caches. |
| `dotfiles update` | Run all available updates, then [clean caches](#clean-caches) if all updates succeed. |

Dotfiles runs vendor commands from your home directory. A full update skips unavailable tools. A named step must be available. If a private config exists, Dotfiles validates it and includes selected private recipes. Pass `--config PATH` to choose a different config.

| Steps, in run order | Scope |
| --- | --- |
| `mise`, `tools` | Update mise itself, then check the global lock and install missing locked tools. Use `dotfiles mise bump` to preview new versions. |
| `brew`, `formulae`, `casks` | Homebrew metadata and installed formulae and casks |
| `search` | Separate greedy upgrade for the Search cask |
| `vp` | Standalone Vite+, shims, Node LTS, Bun, and global packages |
| `pass-cli`, `codex` | Proton Pass CLI and Codex CLI |
| Custom executable names | Selected local recipes in label order |
| `laravel` | Laravel CLI |
| `skills`, `rust` | Global skills and Rust toolchains |
| `container` | Apple Container on macOS. Finish the verified package installation in Installer. |

### If an update fails

Updates stop at the first failure. Completed steps stay in place. Read the error, fix the cause, then retry the failed step with verbose output, for example `dotfiles update formulae -v`. Run another preview to see what remains. Version checks continue through errors.

Use `-q` to hide successful step labels or `-v` to see the full vendor output.

## Clean caches

A successful full update runs all available cleanup steps unless you pass `--no-cleanup`. Targeted updates skip cache cleanup by default. Add `--cleanup` to run all available cleanup steps after a targeted update. Cleanup can remove older Homebrew versions and cause future downloads.

- `dotfiles cleanup` previews the steps for mise, Homebrew, Bun, uv, and npm.
- `dotfiles cleanup --apply` runs them. Select a single step with `dotfiles cleanup uv --apply`.
- `dotfiles purge` previews project artifacts using Mole. It has no apply mode.
