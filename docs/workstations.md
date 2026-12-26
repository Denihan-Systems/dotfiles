[Dotfiles](../README.md) / Workstations

# Rebuild a workstation

Use a shared declaration to select software for each machine. The host name, trusted installers, installation records and approvals stay on that machine. You can use these commands without a sync account. Start with a preview on a test machine.

## Define your hosts

Create `~/.config/workstation/workstation.toml`. This small example needs Homebrew and works with the bundled catalog.

```toml
[profiles.common]
formula = ["jq"]
standalone = ["codex"]

[hosts.pro]
profile = "common"
formula = ["shellcheck"]

[hosts.neo]
profile = "common"
cask = ["firefox"]
```

A host can use one profile. Its lists add to the profile lists. A host can override the profile's `darwin` output and `firewall` setting. Other boolean features enabled by a profile apply to all its hosts. Put host-specific features on individual hosts. For a single machine, skip the profile and put everything under one host.

Preview, choose the local host, then review and apply.

```sh
dotfiles plan --host neo
dotfiles host neo
dotfiles plan
dotfiles apply
dotfiles plan
```

`host neo` writes only a local binding in `~/.config/dotfiles/host` and takes the maintenance lock. Use `dotfiles host` to inspect it. An explicit `apply --host neo` checks the binding. It cannot change it. Changing hosts preserves each host's records. To return to legacy software sync, move the binding to a private backup and carefully review `dotfiles sync -n` first.

**On a bound host, sync transfers files and tracking rules only.** Review any existing standalone selections and Homebrew manifest before opting in. List the tools you want in your workstation declaration. The former shared selections and package inventory do not automatically become part of it. Use `plan` and `apply` in place of the legacy `packages` and `standalone --apply` commands. Updates, lock bumps and cleanup stay separate.

For two devices, add `".config/workstation/workstation.toml"` and each additional input to the existing `files` list in the [private sync config](configuration.md). Install the new CLI on both first. On a new machine, use `pull -n` and `pull` with the required tracking rules, or file-only sync to join shared rules. Review the inputs before binding and applying. File sync still uses three-way reconciliation. A verified revision tells you which files arrived. Run `plan` separately to check software.

## Add a trusted recipe locally

`dotfiles catalog` shows the bundled catalog alongside local recipes, including selections with a missing recipe. Filter by label, command, source, destination or updater, for example `dotfiles catalog codex`. The equivalent detailed standalone view is `dotfiles standalone --catalog --effective`. The original `standalone --catalog` always works independently of private files.

To add a recipe without a sync account, create `~/.config/dotfiles/catalog.toml` with mode `600`. This example expects an existing private executable helper.

```toml
[installers.personal-helper]
command = "demo"
install = ["~/.config/dotfiles/manage-demo", "install"]
update_command = ["~/.config/dotfiles/manage-demo", "upgrade"]
version_prefix = "Demo "
```

Add `"personal-helper"` to the host's `standalone` array. For a local selection independent of the shared declaration, put `[standalone]` with `personal-helper = "demo"` in the private catalog. Existing private config recipes and [pinned downloads](software.md#custom-installers) work too. Define each recipe once. Duplicate recipe labels, executable or shim names, and Homebrew claims are rejected.

Review and install private helpers and recipes separately on every machine. A shared selection cannot supply installer arguments. A missing recipe blocks workstation apply. An update-only recipe can maintain an existing command outside the workstation workflow. A workstation selection needs a way to install it.

## Add mise and macOS resources

To delegate locked CLI tools, set `mise = ".config/mise/config.toml"` in a profile or host. Keep the actual tool declarations in that native file and its `conf.d` fragments. Select `"mise"` in `standalone` to bootstrap the bundled version, or provide mise on PATH. Review proposed Homebrew migrations first. Use a recent mise with the commands below. The development checks used 2026.12.18.

| Option | Effect |
| --- | --- |
| `mise` | Check the global lock and install missing versions with `install --locked`, including [private-store Nix tools](software.md#share-locked-tools-including-nix). |
| `nix_profile = true` | Inspect and apply Nix packages from `[bootstrap.packages]`. Requires system Nix. Removing a declaration leaves its package installed. |
| `macos = true` | Inspect and apply mise macOS preferences, including any configured host settings. |
| `launch_agents = true` | Inspect and apply the user's mise LaunchAgents. Only enable this on hosts that should load those agents. |

The last three options require `mise`. The macOS-specific actions are skipped on Linux. The planner checks declared commands for collisions. It reports native lock sidecar files to consider syncing. Review those paths and the lock together. Sync accepts text up to 1 MiB per file and 4 MiB per serialized snapshot. Versions change only through an explicit update or lock bump.

A new or changed set of inputs produces a static preview. Inspect the listed files before using `dotfiles plan --evaluate` or approving evaluation during `apply`. [mise templates can run commands](https://mise.jdx.dev/bootstrap.html) during inspection. After a verified apply, ordinary plans may evaluate unchanged inputs. Provider queries can access the network and populate caches. The CLI does not run a general bootstrap task. `apply --yes` approves evaluation and local changes, including reviewed package removals. Use it only with trusted inputs. It never confirms a nix-darwin switch or rollback.

## Enable the macOS firewall

Add `firewall = true` to a host or shared profile to enable the macOS application firewall. This works independently of mise and requires no system Nix installation. On a host managed by nix-darwin, use its [application firewall module](https://github.com/nix-darwin/nix-darwin/blob/master/modules/networking/applicationFirewall.nix) instead.

`plan` reads the current state without elevation. If the firewall is off, `apply` asks for separate confirmation even with `--yes`, runs the system firewall tool with administrator privileges and verifies the result. Existing app rules, stealth mode and block-all settings stay untouched.

Omit the option to leave the firewall unmanaged. Set `firewall = false` on a host to opt out of an inherited setting. Neither action turns off an enabled firewall. Linux skips the check.

## Use nix-darwin

On a Mac with system Nix, flakes, an existing nix-darwin generation and a `darwin-rebuild` that supports `--sudo`, add a host entry such as the following.

```toml
[hosts.studio]
darwin = ".config/system#studio"
external = ["command git", "file .gitconfig", "service example"]
```

The suffix selects `darwinConfigurations.studio.system`. Supply a self-contained flake directory under `~/.config`. Dotfiles stages only regular `*.nix` files and the root `flake.lock` in a temporary directory. Keep secrets out of those files. Git metadata, symlinks, relative dependencies outside that directory and non-Nix assets are unsupported. Select each required file for sync.

Use `external` for resources already owned by nix-darwin, Home Manager or another manager. Supported entries start with `command`, `file`, `formula`, `cask`, `service` or `preference` followed by a space and the name. Use home-relative file paths, mise agent names and `domain/key` preferences. Declare overlaps explicitly. Dotfiles cannot infer every executable or side effect from arbitrary Nix modules. Choose a single owner for macOS defaults. Combining `macos = true` with `darwin` is rejected.

1. Review the flake, then run `dotfiles plan --host studio --evaluate`. This compares the locked output with the running system.
2. Bind with `dotfiles host studio`. Use `dotfiles apply --activate` to build and review the privileged switch. With plain `apply`, a changed system is built but activation and removals remain pending. Earlier local installation steps may already have completed.
3. Confirm the specific switch interactively. Dotfiles rechecks the inputs and generation, then calls [darwin-rebuild](https://github.com/nix-darwin/nix-darwin/blob/master/pkgs/nix-tools/darwin-rebuild.sh) with lock updates disabled. The active system path must match the approved build.
4. Use `dotfiles rollback` to review restoring the previous recorded generation. It leaves synced files, Homebrew and standalone installs alone. Change the declaration before the next apply if you want to retain that earlier configuration.

## Recovery and removal

- A workstation removes Homebrew packages it installed and subsequently dropped, or packages explicitly claimed by selected standalone migrations. Unrelated extras and existing unclaimed installations stay local. Removing a standalone selection stops management and leaves the binary in place.
- Additions must appear in the inventory before removals start. For a Homebrew-to-mise transition, the lock, inputs, installed version and executable must be available locally. For a different command name, add a mapping to the private catalog on each affected machine before migrating.

```toml
[handoffs.ripgrep]
tool = "nix:ripgrep"
command = "rg"
```

- Private standalone migrations retain the shared Homebrew fallback. Retire that entry separately after all devices have replacements. For legacy sync, use `sync --manual-packages` and `mise tools --apply` during a mise transition. A file-only sync cannot prove that an install succeeded.
- On failure, inspect `plan`, resolve the reported prerequisite and rerun `apply`. The CLI rechecks observed state under the maintenance lock. A failed installer can leave a broken executable. Inspect and move it to a private backup before retrying if verification fails. Do not delete the state directory to clear a warning.
- This is a sequence of verified operations. An interruption can leave completed steps in place. Login prompts, application sign-in, administrator approval, Homebrew installation and initial Nix setup remain local responsibilities.
