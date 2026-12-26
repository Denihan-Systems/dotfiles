[Dotfiles](../README.md) / Software

# Software

All software features are optional. Use [Homebrew sync](#share-homebrew-packages) to share a package list, [standalone tools](#standalone-tools) to check or install individual executables, and [local updates](#update-installed-software) to upgrade software on one device. To upgrade Dotfiles itself, use [`dotfiles self-update`](releases.md#update-the-cli).

## Use mise across devices

Use `dotfiles mise` to check and apply one part of your home setup. Use a recent mise on `PATH` such as [2026.12.18](https://github.com/jdx/mise/releases/tag/v2026.12.18). Commands run from your home directory with `--no-hooks --no-env` and automatic installation disabled. Review incoming mise files as code before using them. Syncing the files does not run these actions.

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

A `[standalone]` entry maps a label to a command. Most labels only check whether a command is available on `PATH`. Run `dotfiles standalone --catalog` to list the bundled tools, destinations and update steps without a config or network connection. Selecting a catalog entry enables installation and migration from Homebrew. Add only the tools you want Dotfiles to manage this way.

```toml
[standalone]
codex = "codex"
mise = "mise"
```

| Built-in entry | Destination |
| --- | --- |
| `codex = "codex"` | `~/.local/bin/codex` |
| `mise = "mise"` | `~/.local/bin/mise` |
| `laravel = "laravel"` | `~/.laravel/bin/laravel` |
| `proton-pass-cli = "pass-cli"` | `~/.local/bin/pass-cli` |
| `vite-plus = "vp"` | `~/.local/share/vite-plus/bin/vp` |

Run `dotfiles standalone` to inspect the plan without contacting the sync server. Use `dotfiles standalone --apply` to review and apply it locally. A full sync also includes these actions.

**Migration can uninstall matching Homebrew packages.** Managed tools take precedence over the Homebrew list. A full sync removes matching entries from the shared manifest. The CLI verifies replacements by absolute path before removing packages. Vite+ setup also refreshes shims, installs Node LTS and Bun, and can remove the old Homebrew tap. Open a fresh shell and run `dotfiles doctor` to check which executables are active.

To leave a tool under Homebrew management, omit its standalone entry. To manage installation yourself, leave it out of both lists. The separate `update` command still looks for supported tools on `PATH`.

### Codex CLI

Add `codex = "codex"` to your existing `[standalone]` table for automatic installation. Dotfiles verifies the SHA-256 of the [OpenAI installer](https://chatgpt.com/codex/install.sh) before running it with `CODEX_NON_INTERACTIVE=1`. A changed installer stops setup until the pin is reviewed. Dotfiles checks for `codex-cli` in the version output before removing the [Homebrew CLI cask](https://formulae.brew.sh/cask/codex). The desktop app is separate.

If you already installed the [Codex CLI](https://learn.chatgpt.com/docs/codex/cli), no config change is needed for updates. Put `~/.local/bin` first on `PATH`. Run `dotfiles update codex -n` to preview or `dotfiles update codex --no-cleanup` to run just `codex update`. Codex manages its own downloads during updates and may restart its background server, interrupting active work. The CLI has no read-only update check, so `--check` skips it. Normal output hides successful installer events. Use `-v` to see the raw Codex log.

### Private install and update commands

Define a standalone tool directly in the private config. Merge its selection into the existing `[standalone]` table. For example, suppose you have an executable helper at `~/.config/dotfiles/manage-demo` that handles installation, updates and version checks.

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

Shared tracking rules carry only the label and executable name. Each device supplies its own helper and private recipe. See [the built-in update and cleanup steps](../internal/maintenance/steps.toml) for the default order. New private tools need no Go changes or rebuild.

### Self-updaters and pinned downloads

You can add a tool in your private config without rebuilding Dotfiles. Pick an unused label and executable name. For a tool you already have on `PATH`, use just the following fields. Merge the selection into your existing `[standalone]` table.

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

Recipes stay local when you share tracking rules. Other devices receive only the label and command and need their own recipe for custom automation. Catalog labels and built-in update names are reserved. See the [bundled catalog](../internal/client/catalog.toml) for examples. Tools with specialized release verification or setup can also have Go handlers.

## Update installed software

**`dotfiles update` runs without a confirmation prompt.** Built-in updates work without a sync config or a connection to your server. If a private config exists, Dotfiles validates it and includes selected local updates. Use `--config PATH` to select another private config. It runs vendor commands from your home directory and can upgrade local-only software.

```sh
dotfiles update -n                 # Preview without running vendor commands
dotfiles update --check            # Query supported version checks
dotfiles update tools              # Verify and install global locked tools
dotfiles update                    # Run available updates, then clean caches
```

Specify one or more step names to narrow the run. A full run skips unavailable tools. An explicitly selected step must be available. The default output labels each successful step and highlights changes and warnings. It suppresses progress bars and repeated messages. On failure it also shows the last few lines of context. Use `-q` to hide successful step labels or `-v` for full vendor output.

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

Version checks can refresh vendor caches. Steps without a check are skipped. Checks continue through errors, while updates stop at the first failure. Completed steps remain in place. Retry a failed step with a command such as `dotfiles update formulae -v`.

## Clean caches

A successful full update runs all available cleanup steps unless you pass `--no-cleanup`. Targeted updates skip cache cleanup by default. Add `--cleanup` to run all available cleanup steps after a targeted update. Cleanup can remove older Homebrew versions and cause future downloads.

- `dotfiles cleanup` previews the steps for mise, Homebrew, Bun, uv, and npm.
- `dotfiles cleanup --apply` runs them. Select a single step with `dotfiles cleanup uv --apply`.
- `dotfiles purge` previews project artifacts using Mole. It has no apply mode.
