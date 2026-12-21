[Dotfiles](../README.md) / Configuration

# Configuration

Edit `~/.config/dotfiles/config.toml` to choose what this device shares. Run `dotfiles sync -n` after changes and restart any running [daemon](sync.md#publish-in-the-background). To use another private config, pass its path after the command, as in `dotfiles diff --config "$HOME/.config/dotfiles/other.toml"`.

[Create a config](getting-started.md#start-a-new-history) with `dotfiles init`. Keep its generated key. The CLI rejects unknown fields, symlinked configs, and configs readable or writable by other users. Use mode `600`.

## Choose files and settings

This example shares a whole Git ignore file and two preferences from a separate file. Replace the existing `files`, `review`, and `discover` lines in your generated config. Keep `endpoint` and `key` at the top. Put all top-level fields before the first TOML table.

```toml
files = [".config/git/ignore"]
review = [".config/git/ignore"]
discover = true

[settings]
".config/editor/preferences.conf" = ["theme", "tab_width"]
```

### Whole files

Each entry in `files` names a regular file relative to your home directory. Use exact paths without `~/`, wildcards, or directory names alone. The CLI rejects linked files, symlinked parent directories, duplicate paths, and many sensitive paths. It syncs UTF-8 text up to 1 MiB per file, including comments and trailing newlines.

Starting with Dotfiles 2.8.0, whole files sync the owner's execute permission along with their contents. New files arrive as `700` for executables and `600` otherwise. On existing files, only the owner execute bit changes. Read, write, group, and other permissions stay local. Syncing individual settings leaves file permissions alone.

Upgrade both devices and run `dotfiles sync` first on the device with the executable scripts. Older snapshots have no executable markers, so the preview shows `↑ Owner execute u+x` for each existing executable. Approve the changes, then sync the other device. Older clients ignore these markers and cannot apply them. No server upgrade or new history is required.

Review the entire file before adding it. The CLI checks for common credential patterns, but it can miss secrets. Keep passwords, tokens, private keys, shell history, and machine-specific values out of shared files. Treat incoming shell startup files as code that can run the next time you open a terminal.

### Individual settings

Use `[settings]` for flat files with one `key = value` assignment per line. Suppose `preferences.conf` contains these lines.

```ini
theme = dark
tab_width = 4
workspace = /path/on/this/device
```

The first two values sync independently. The workspace path stays local. If one device changes the theme and another changes the tab width, both edits can apply together.

The CLI takes the trimmed text after the first `=`, including any inline comment. Keep private comments on separate lines. Section headers and duplicate selected keys cause errors. Avoid multiline values and nested formats. Use either `files` or `[settings]` for a given path.

A single setting appears in a plan as `.config/editor/preferences.conf#theme`. Quote that entire name when using it with `export` or `--resolve`.

### Selected JSON preferences

Starting with Dotfiles 2.7.0, use `[json_settings]` for top-level keys in a JSON object. Upgrade participating devices before adopting these shared rules. Each selected value syncs independently, including the entire subtree if it is an object or array. Unselected values stay local. Applying changes can reformat the JSON. Comments, trailing commas and duplicate top-level keys are unsupported.

For example, select two independent preferences from an editor's JSON file.

```toml
[json_settings]
".config/editor/preferences.json" = ["fontSize", "wordWrap"]
```

### T3 Code overrides

Starting with Dotfiles 2.9.0, use the built-in T3 Code selection to share portable changes without publishing defaults. Upgrade participating devices before adopting the shared rules. Quit T3 Code before applying incoming changes so it cannot save stale values over them.

On the first device, preview the switch and review the changes. The second command asks for confirmation. Both are full file syncs, so check unrelated changes too.

```sh
dotfiles sync --t3-code --manual-packages -n
dotfiles sync --t3-code --manual-packages
```

Approval saves `t3_code = true` in your private config. The switch replaces previous selections for the two preference files and the whole keybindings file. It retires verified legacy defaults and bookkeeping entries from the next snapshot. It preserves local files and older revisions. Unseen changes or unsupported selections stop migration. Never combine this with `--drop-untracked`. With [shared rules](#share-tracking-rules), preview and run ordinary `dotfiles sync` on the other devices. Otherwise use the switch on each one. Restart any daemon after changing rules.

**What travels**

- Dotfiles compares the two JSON preference files in `~/.t3/userdata` with [reviewed T3 Code 0.1.17 defaults](../internal/client/t3_defaults.go). A saved default contributes no entry, even if you chose it explicitly. A change to a supported preference becomes a separate override on the next sync. Unknown settings stay local. Recheck the defaults when T3 changes them. Dotfiles does not query the running app.
- Portable choices include appearance, editor, chat, voice, browser, automatic pull, thread behavior and source control preferences. For built-in Codex and Claude Agent instances only their enabled switches travel. Disabled agent MCP servers travel together as names. They only affect matching names. Connections, credentials, profiles, usage consent, microphones, paths, window placement, project overrides and onboarding records stay local.
- The optional top-level `t3_automation = true` also selects automatic provider updates, default runtime permissions and worktree cleanup on merge or deletion. Review the effects on every environment before opting in. Other cleanup settings stay local.
- Keyboard changes are one ordered patch against the built-in shortcuts. This preserves explicit unassignments. Different edits to that patch on two devices require a choice. The patch must match the CLI's shortcut baseline.
- To share a custom theme separately, [export it from T3 Code](https://t3.codes/docs/appearance) and put it in `~/.t3/userdata/themes/`. Add its exact path relative to home to both `files` and `review`. Check for an existing imported copy first. Dotfiles leaves browser storage and the active theme alone.

**Resets and recovery**

Resetting an override withdraws it on the next full sync. The other device reverts only if it still has the previously synced value. A competing edit causes a conflict. For example, use `dotfiles sync --resolve 'remote:.t3/userdata/client-settings.json#chatWidth'` to accept the shared choice. A missing server key can mean a reset because T3 omits defaults. A missing previously synced file or missing customized client field stops the sync. Inspect it and use `dotfiles restore latest -n` to preview recovery.

The daemon requires foreground review for new overrides, resets, server preferences and shortcut edits. It can publish edits to existing client overrides under the usual review rules.

## Config reference

| Field | Purpose |
| --- | --- |
| `endpoint` | HTTPS origin of the store, without a path or trailing slash. Local tests can use `http://127.0.0.1:PORT`. |
| `key` | Random 32-byte secret stored as 64 lowercase hexadecimal characters. Keep the same key on all devices using this history. |
| `files` | List of whole files to sync. Review the sample paths generated by `init`. |
| `review` | Tracked paths that require a foreground sync before publication. For a selected setting, use its file path here. |
| `discover` | Suggest newly seen filenames under `~/.config`. Enabled by `init`. |
| `sync_config` | Share tracking rules during a full sync. Off by default. |
| `t3_code` | Share [portable T3 Code overrides](#t3-code-overrides). Off by default. |
| `t3_automation` | Include provider updates, runtime mode and two worktree cleanup switches. Requires `t3_code`. Off by default. |
| `manual_packages` | Skip automatic Homebrew changes and standalone migrations on this device. Off by default. |
| `release_endpoint` | Optional local [CLI release origin](releases.md#use-an-organization-release-server). Defaults to `endpoint`. |
| `release_public_key` | Optional Ed25519 public key used to [verify CLI updates](releases.md#update-the-cli). |
| `[signing]` | Enable SSH signatures for snapshots and define the verification key. |
| `[settings]` | Map flat file paths to individual keys. |
| `[json_settings]` | Map JSON object files to selected top-level keys. |
| `[standalone]` | Map tool labels to executable names for availability checks or [managed installations](software.md#standalone-tools). |
| `[installers.NAME]` | Define [local installation, update and check commands](software.md#custom-installers) for a standalone tool. |

Discovery learns existing filenames silently, then reports new candidates on later runs. It skips common caches, generated files, hidden entries, and sensitive paths. It reads names only and never adds a file to your selection. Previews leave suggestions pending.

## Sign snapshots

Encryption works with signing disabled, the default. With signing enabled, clients verify that each revision was signed with the matching SSH private key. Decide before publishing. Changing the encryption key, signing mode, or signing key requires a new history.

To enable signing, edit the existing table. Replace the placeholder with the Ed25519 public key, including its type and omitting any trailing comment.

```toml
[signing]
enabled = true
public_key = "ssh-ed25519 REPLACE_WITH_PUBLIC_KEY_DATA"
```

All devices need the same verification key and an OpenSSH version with `ssh-keygen -Y` support. Publishing also requires access to the matching private key through an SSH agent. Check the agent with `ssh-add -l`. Keep the private key off the server.

## Share tracking rules

By default each device chooses its own paths. To keep selections in sync, run these commands on the device with the desired rules, then repeat them on each device joining the shared selection.

```sh
dotfiles sync --sync-config -n
dotfiles sync --sync-config
```

Check whether the preview proposes sharing or adopting rules. Approval saves `sync_config = true` locally. Future full syncs include the rules in an encrypted entry named `#tracking`. Push, pull, restore, and the daemon skip rule changes.

- **Shared** fields are `files`, `review`, `settings`, `json_settings`, `t3_code`, `t3_automation`, `discover`, and `standalone`.
- **Local** fields include the store and release endpoints, secret key, signing and release keys, `manual_packages`, and custom installers and update commands. Local Homebrew choices stay on each device.

Adopting changes can reformat TOML and remove comments. If rules conflict, export the shared selection to a new file in a private directory. Compare it with the local fields, reconcile the choices, then preview again.

```sh
dotfiles export --path '#tracking' --out rules.json
```

Set `sync_config = false` locally to stop sharing rules on that device. Each new device still needs a private config.

## Stop tracking a path

Remove a whole file from `files` and `review`. For individual settings, remove the keys from `[settings]` or `[json_settings]`. If no keys remain for the path, remove its entry and any matching `review` item. With shared rules, make the edit on one device. The preview lists each added or removed key as `path#key`, even if it is absent locally.

Ordinary sync preserves the last shared copy for other devices. Deleting a local file alone produces a missing-file warning.

To remove entries from the **next snapshot**, use a device that has already synced and still tracks everything you want to keep. Review every line labeled `Untrack`. This option covers **all** untracked entries, including individual settings.

```sh
dotfiles sync --drop-untracked -n
dotfiles sync --drop-untracked
```

The command requires a nonempty selection and refuses to drop entries with unseen changes. Local files and older revisions remain intact. Update the other devices' selections as well, either manually or through shared rules.
