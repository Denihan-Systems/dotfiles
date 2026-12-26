# Can Dotfiles rebuild a Mac?

For the implementation that followed this review, see [Workstations](workstations.md). The findings below describe the original release.

Architecture and behavior review of **v2.12.0** at `4722274`, 26 December 2026.

**Keep Go and Laravel Go. Give each Mac one named configuration and make the CLI show what remains to be done.** For full macOS management, let that configuration select an existing nix-darwin flake output. Keep a lighter path for machines using only mise and Homebrew.

Today a successful sync tells you about a revision. It cannot tell you that the Mac has the intended tools, services and preferences. The most important gap is what happens when one device changes how a tool is installed.

## What can go wrong today

I reproduced the following cases using the project's loopback store, temporary home directories and fake executables. The tests approved the plans as `--yes` would. Interactive sync displays removals for review. No real packages were changed.

### 1. A failed installation can still remove software from a second Mac

**High priority.** Both Macs shared the Homebrew formula `tree-sitter-cli`. On A, I selected a private installer for `tree-sitter` that claimed that formula, then made the installer fail. A kept its working formula, but the server had already advanced from revision 2 to 3. B received the selection without the private recipe. It warned that the command was missing, uninstalled the formula and reported revision 3 verified.

[Package planning](../internal/client/brew_sync.go#L166) removes claimed packages from the shared manifest. [Sync](../internal/client/sync.go#L175) publishes before [local software actions](../internal/client/sync.go#L245). [Shared rules](../internal/client/rules.go#L21) correctly omit private recipes, so [a missing recipe](../internal/client/standalone.go#L50) becomes a warning with no verified replacement.

**Fix first.** Record the relationship between the old package and the new tool as data that travels with the declaration. Never share the install command. Each device must independently verify the replacement before removing its own copy. A missing recipe should leave the old package installed and the transition pending. Until clients understand that relationship, retain the shared formula and require a separate reviewed retirement. Changing the order on A alone cannot protect B.

### 2. A file-only sync clears the Homebrew-to-mise warning

**High priority.** With a matching `nix:` tool in the main mise config, B initially refused the removal. I ran a file-only sync, skipped tool installation and retried regular sync. It removed the formula. With the same declaration in `conf.d/team.toml`, the first regular sync removed it immediately.

[The guard](../internal/client/brew_sync.go#L267) looks only at the main config in this run's incoming writes and matches names. A package name can also differ from its executable. Persist pending transitions across pulls, file-only syncs, restarts and retries. Check the resolved provider, expected version and actual executable on the destination. A missing lock, unresolved tool or conflicting owner should block retirement.

### 3. An unrelated install failure can leave a machine short of tools

[Homebrew actions](../internal/client/brew_sync.go#L242) follow sorted package identities, with formula removals grouped at the first deletion. When I replaced a formula with a later-sorting name and failed the install, the old package was already gone. Install and verify additions before removals. If two packages cannot coexist, show a separate, explicit replacement step with recovery instructions. Preserve grouped formula removals for dependent packages.

### 4. A retry can accept an unusable executable

A private helper wrote an executable that failed `--version`, then exited unsuccessfully. The next full sync marked the revision applied. A focused `standalone --apply` still failed verification. [The retry check](../internal/client/standalone.go#L89) runs only during focused repair when no other migration is needed. Keep a local pending record before starting an install and clear it only after verification. A preview should report that state without executing the binary.

### 5. A bundled updater can target a different copy

I selected bundled Codex, installed two fake copies and put the other copy first on `PATH`. `update codex` ran that other copy. [Private managed updaters](../internal/client/catalog.go#L354) bind the installation path. Bundled self-updaters use command lookup and [reject Homebrew paths](../internal/maintenance/update.go#L383), which still allows other copies. Use the selected destination consistently for installation, checks, updates and verification. Keep discovery by command name for explicitly unmanaged updates.

**Precaution for v2.12.0.** During migrations, use `dotfiles sync --manual-packages -n`, then `dotfiles sync --manual-packages` after review. Keep that mode on every affected Mac until its replacement works in a fresh shell. Inspect the next full preview for removals. File-only sync cannot undo a removal that already happened.

## What to keep

| Area | Assessment |
| --- | --- |
| CLI and server | Only the server imports Laravel Go. The [build checks](../scripts/check.sh) enforce this. [Laravel Rust](https://laravel.com/rust) could host the HTTP service, but the installation decisions above all happen in the CLI. No measured server constraint justifies a port. |
| Files and settings | Keep [three-way reconciliation](../internal/client/reconcile.go), per-file checks, explicit resets, conflict review and the push-only daemon. Use them for editable files. A missing declared package should prompt repair, while a missing editable file still needs review. |
| Storage and recovery | Keep [per-account append-only storage](../server/storage/history.go), quota checks and client-side history verification. A lagging device fetches intermediate revisions [one at a time](../internal/client/sync.go#L282). Measure long offline catch-up before changing the protocol. Each file is limited to 1 MiB and the [serialized snapshot](../internal/client/store.go#L124) to 4 MiB. Check lock dependencies against both limits before publication. |
| Releases and operations | Keep signed tags, independently verified release bundles, local rollback and isolated Compose tests. Add the disposable-key bundle test to CI. The regular Go coverage run missed the signing entry point and both process entry points. |

## One configuration per host

The following is a **proposed interface**. These commands and fields do not exist in v2.12.0. The example shows one entry point that references native configuration files so the same package or preference only needs to be declared once.

```toml
[profiles.common]
mise = ".config/mise/config.toml"
standalone = ["codex", "personal-helper"]

[hosts.pro]
profile = "common"
darwin = ".config/system#pro"

[hosts.neo]
profile = "common"
darwin = ".config/system#neo"
```

Bind the host locally. A shared edit must never switch a machine's identity or grant permission to run privileged code. Keep credentials, trusted recipe approvals and local installation records outside the shared declaration.

1. **Resolve the catalog.** Keep the five [bundled tools](../internal/client/catalog.toml) and support existing private `[installers]` entries. Add a private catalog independent of sync credentials. Extend the existing offline `standalone --catalog` with an explicit effective view showing source, selection, destination, updater and missing recipes. Reject ambiguous labels, commands, shims and package claims. A second Mac should be able to import and approve a reviewed recipe separately.
2. **Separate sharing from applying.** Keep existing sync behavior for existing users. For a host that opts into declarative management, sync transfers reviewed inputs. Local software discoveries become suggestions. Only explicit adoption changes the declaration. Give each tool, file, service and preference one owner. Flag overlap with nix-darwin or Home Manager before applying.
3. **Plan locally.** A proposed `dotfiles plan --host neo` would show additions, drift, blocked actions, removals and privileged steps. Distinguish unknown state from a match. Show which inputs changed before evaluating newly received code. Bind approval to the input digests, host and observed state. Replan if any change.
4. **Apply and verify.** A proposed `dotfiles apply --host neo` would run prerequisites, build replacements, verify them and retire old providers last. Record completed steps locally under the maintenance lock. After interruption, inspect actual state before retrying. Report file revision and machine status separately. Keep version bumps and updates explicit.

## Where Nix fits

| Owner | Use it for | Boundary |
| --- | --- | --- |
| [mise Nix backend](https://mise.jdx.dev/dev-tools/backends/nix.html) | Locked `nix:` CLI tools in mise's private store | The existing `dotfiles mise tools` checks the global lock. Use `mise lock --global --sidecars --json` to propose exact dependency files for review instead of maintaining a changing list by hand. |
| [mise Nix profile manager](https://mise.jdx.dev/bootstrap/packages/nix.html) | Packages in an existing user's Nix profile | `dotfiles mise nix-profile` requires Nix. Removing a declaration leaves the installed package behind. |
| [nix-darwin](https://github.com/nix-darwin/nix-darwin) | Host packages, services and [system preferences](https://nix-darwin.github.io/nix-darwin/manual/index.html) | Add an opt-in adapter for a reviewed, locked flake. Separate evaluation, build and privileged activation. Record the selected [system generation](https://github.com/nix-darwin/nix-darwin/blob/master/pkgs/nix-tools/darwin-rebuild.sh). Rolling it back does not restore arbitrary vendor installs or editable files. |

For Macs without system Nix, reuse [mise bootstrap](https://mise.jdx.dev/bootstrap.html) selectively. Its JSON plan omits tools, macOS defaults and launch agents. Some templates can execute commands even during planning. Keep inspection of untrusted inputs separate from provider evaluation. Never run a blanket bootstrap from pull or the daemon.

## How to qualify the first release

Start with the five failure cases above. Then test a fresh second Mac with a shared profile, one host-specific service and a missing private recipe. It must keep the old tool, explain what is missing and resume after local approval. Interrupt it after installation, change the lock during review, and retry. A second unchanged apply must perform zero mutations. Removing a managed tool locally must produce a repair plan without changing the other Mac.

Require a disposable macOS environment with Nix for the final build, switch and rollback test. Include a Linux run that skips Darwin actions. Document the remaining bootstrap prerequisites, including access to the private key, administrative approval and any interactive app sign-ins.

## Verification and limits

- Go 1.27.5 on Apple Silicon macOS. Repository checks passed, including formatting, dependency checks, vet and race tests. A fresh combined coverage profile measured 2,763 of 3,370 statements (82.1%).
- The isolated Docker Desktop test passed authentication, upload and readback. The server built locally. The signed commit and tag verified, all four macOS and Linux client builds passed checksums, and a disposable SSH key signed and verified a temporary release bundle.
- Five additional behavioral probes ran through a temporary Go test overlay. They reproduced the behavior described above. They are separate from the normal suite and coverage figure.
- With mise 2026.12.18 and a temporary home, the real CLI rejected a missing lock and unavailable system Nix. The bootstrap JSON plan returned one unknown resource for the unavailable profile package. No live Nix activation, real package migration, second physical Mac, hosted CI or production service was exercised.
