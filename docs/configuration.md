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

Starting with Dotfiles 2.7.0, use `[json_settings]` for keys in a JSON object. Upgrade participating devices before adopting these shared rules. Each selected value syncs independently, including the entire subtree if it is an object or array. Unselected values stay local. Applying changes can reformat the JSON. Comments, trailing commas and duplicate keys at any depth are unsupported.

For example, select two independent preferences from an editor's JSON file.

```toml
[json_settings]
".config/editor/preferences.json" = ["fontSize", "wordWrap"]
```

### Nested JSON and optional resets

Upgrade all devices to 2.10.0 before sharing these rules. A leading slash selects a path through JSON objects. A key such as `editor.size` still names a literal top-level key. Use `/editor/size` for the nested value. Each segment accepts letters, digits, dots, plus signs, underscores and hyphens. Select either a parent or individual children. Arrays sync as a single value.

```toml
# Put this top-level list before any tables.
reset_settings = [".config/editor/preferences.json#/editor/size"]

[json_settings]
".config/editor/preferences.json" = ["/editor/size", "/editor/theme", "editor.size"]
```

Use `reset_settings` only for keys where removing the assignment intentionally restores an application default. It accepts exact tracked IDs from either settings table. Deleting a previously synced key from an existing file then removes it from the snapshot and unchanged peers. An empty assignment and JSON `null` remain values. A competing edit requires conflict resolution. The daemon leaves resets for foreground review. Missing files still require recovery.

### Migrate from T3 Code tracking

Dotfiles 2.10.0 retires the built-in T3 Code integration. Stop any older daemons. On the paired device with current shared rules, run the following commands. Repeat on each upgraded device before resuming sync.

```sh
dotfiles migrate -n
dotfiles migrate
```

This removes the old flags and selections for the two preferences files and keybindings from your private config and, when enabled, shared rules. The TOML can be reformatted and comments removed. Migration leaves application files, other selections, pending edits, packages and historical revisions alone. Preview again after an interruption.

Old clients skip shared rules during one-way sync and can interpret removed overrides as resets. **Only after every client has upgraded and migrated**, retire the inactive entries from one paired device that verified them. The CLI cannot check offline clients. A store enforcing a minimum version of 2.10.0 can block old clients.

```sh
dotfiles migrate --prune -n
dotfiles migrate --prune
```

Pruning stops on unseen changes and leaves other untracked resources alone. Avoid `sync --drop-untracked` for this migration.

## Config reference

| Field | Purpose |
| --- | --- |
| `endpoint` | HTTPS origin of the store, without a path or trailing slash. Local tests can use `http://127.0.0.1:PORT`. |
| `key` | Random 32-byte secret stored as 64 lowercase hexadecimal characters. Keep the same key on all devices using this history. |
| `files` | List of whole files to sync. Review the sample paths generated by `init`. |
| `review` | Tracked paths that require a foreground sync before publication. For a selected setting, use its file path here. |
| `discover` | Suggest newly seen filenames under `~/.config`. Enabled by `init`. |
| `sync_config` | Share tracking rules during a full sync. Off by default. |
| `manual_packages` | Skip automatic Homebrew changes and standalone migrations on this device. Off by default. |
| `release_endpoint` | Optional local [CLI release origin](releases.md#use-an-organization-release-server). Defaults to `endpoint`. |
| `release_public_key` | Optional Ed25519 public key used to [verify CLI updates](releases.md#update-the-cli). |
| `[signing]` | Enable SSH signatures for snapshots and define the verification key. |
| `[settings]` | Map flat file paths to individual keys. |
| `[json_settings]` | Map JSON object files to literal keys or nested paths. |
| `reset_settings` | Propagate removal of these selected keys from existing files. Defaults to none. |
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

- **Shared** fields are `files`, `review`, `settings`, `json_settings`, `reset_settings`, `discover`, and `standalone`.
- **Local** fields include the store and release endpoints, secret key, signing and release keys, `manual_packages`, and custom installers and update commands. Local Homebrew choices stay on each device.

Adopting changes can reformat TOML and remove comments. If rules conflict, export the shared selection to a new file in a private directory. Compare it with the local fields, reconcile the choices, then preview again.

```sh
dotfiles export --path '#tracking' --out rules.json
```

Set `sync_config = false` locally to stop sharing rules on that device. Each new device still needs a private config.

## Stop tracking a path

Remove a whole file from `files` and `review`. For individual settings, remove the keys from `[settings]` or `[json_settings]` and any matching IDs from `reset_settings`. If no keys remain for the path, remove its entry and any matching `review` item. With shared rules, make the edit on one device. The preview lists each added or removed key as `path#key`, even if it is absent locally.

Ordinary sync preserves the last shared copy for other devices. Deleting a local file alone produces a missing-file warning.

To remove entries from the **next snapshot**, use a device that has already synced and still tracks everything you want to keep. Review every line labeled `Untrack`. This option covers **all** ordinary untracked entries, including individual settings. Use the separate migration command for retired T3 resources.

```sh
dotfiles sync --drop-untracked -n
dotfiles sync --drop-untracked
```

The command requires a nonempty selection and refuses to drop entries with unseen changes. Local files and older revisions remain intact. Update the other devices' selections as well, either manually or through shared rules.
