[Dotfiles](../README.md) / Software

# Software

All software features are optional. Use [Homebrew sync](#share-homebrew-packages) to share a package list, [standalone tools](#standalone-tools) to check or install individual executables, and [local updates](#update-installed-software) to upgrade software on one device. To upgrade Dotfiles itself, use [`dotfiles self-update`](releases.md#update-the-cli).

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

### Custom installers

You can add a tool in your private config without rebuilding Dotfiles. Pick an unused label and executable name. For a tool you already have on `PATH`, use just the following fields. Merge the selection into your existing `[standalone]` table.

```toml
[standalone]
example = "demo"

[installers.example]
command = "demo"
update = ["self-update --yes"]
check = ["self-update --check"]
```

Run `dotfiles update demo -n` to preview. A full update includes the step while the label is selected. Each string is one invocation of `demo` with space-separated arguments. Dotfiles runs them in order without shell expansion or quoting. Only supply `check` for a command you have verified is read-only. Omit it to skip checks.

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
dotfiles update tools --no-cleanup # Upgrade global mise tools only
dotfiles update                    # Run available updates, then clean caches
```

Specify one or more step names to narrow the run. A full run skips unavailable tools. An explicitly selected step must be available. Use `-v` for full command output.

| Steps, in run order | Scope |
| --- | --- |
| `mise`, `tools` | mise itself and global mise tools. Both use a zero minimum release age. Global upgrades skip pruning. |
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

Successful updates, including targeted updates, run **all available cleanup steps** unless you pass `--no-cleanup`. Cleanup can remove older Homebrew versions and cause future downloads.

- `dotfiles cleanup` previews the steps for mise, Homebrew, Bun, uv, and npm.
- `dotfiles cleanup --apply` runs them. Select a single step with `dotfiles cleanup uv --apply`.
- `dotfiles purge` previews project artifacts using Mole. It has no apply mode.
