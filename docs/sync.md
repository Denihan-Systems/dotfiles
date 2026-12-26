[Dotfiles](../README.md) / Sync and recovery

# Sync and recovery

Run `dotfiles sync -n` on any [configured device](getting-started.md) to preview the plan. An up arrow (`↑`) marks a local change to publish. A down arrow (`↓`) marks an incoming change. Check the paths and any software actions, then run `dotfiles sync` and type `y` to apply the plan.

On a [bound workstation](workstations.md), sync always skips package changes. Use `dotfiles plan` and `dotfiles apply` to manage that device separately.

## Choose a command

| Command | Effect |
| --- | --- |
| `dotfiles diff` or `dotfiles status` | Show the same preview as `dotfiles sync -n`. Add `-v` to see unchanged paths. |
| `dotfiles sync` | Send and receive changes, including any enabled [tracking rules](configuration.md#share-tracking-rules) and [software actions](software.md). |
| `dotfiles sync --manual-packages` | Sync files, including the software manifest, without applying package changes or running standalone installers. |
| `dotfiles push` | Upload local changes. Leave incoming changes pending. |
| `dotfiles pull` | Apply incoming changes. Leave local edits pending. |
| `dotfiles migrate -n` | Preview [retirement of legacy tracking](configuration.md#migrate-from-t3-code-tracking) separately from regular sync. |
| `dotfiles doctor -v` | Show the config path, signing mode, revision counters, software checks, and a detailed file preview. |

Use `-n` or `--dry-run` with sync, push, pull, and restore to preview. These commands can also offer a [signed CLI update](releases.md#update-the-cli). Use `--skip-update` to skip an optional update. **`--yes` approves both the update and the plan**, including package changes during a full sync. Conflicts still stop the operation.

## How Dotfiles decides what changed

For each tracked file or setting, the CLI compares your local copy and the latest server copy with the last version verified on this device.

- If only one side changed, the edit goes to the other side.
- If both sides made the same edit, the copies already agree.
- If both sides changed the same item differently, the plan stops for review. Edits to separate items can travel in opposite directions in one sync.

Publishing creates a numbered revision containing the complete encrypted snapshot. The CLI checks that the latest revision still matches the plan before applying incoming changes. Each file is written atomically. An interruption can leave a published revision or earlier file changes in place. Preview again before retrying.

For a whole file, `chmod u+x` and `chmod u-x` produce a sync change even when the text stays the same. The preview shows `Owner execute u+x` or `Owner execute u-x`. Review incoming scripts before enabling execution. Dotfiles treats the text and executable bit as one unit, so a local permission change can conflict with a remote text edit. Resolving the conflict selects both from the same side.

## Handle an existing file

On the first pull, Dotfiles can adopt an identical copy. If only the owner execute bit differs, use [conflict resolution](#resolve-a-conflict) to choose the mode. If the text differs, Dotfiles reports `preexisting` and stops before writing any files. There is no shared starting point for that path yet.

In a private directory outside your tracked paths, export the server copy and compare it with your local file.

```sh
dotfiles export --path .config/git/ignore --out remote-ignore
diff -u "$HOME/.config/git/ignore" remote-ignore
```

Export writes a new plaintext file and refuses to overwrite an existing one. The comparison prints file contents, so keep its output private.

To receive the server copy, move the local file to a private backup outside the tracked path. Run `dotfiles pull -n`, then `dotfiles pull`. Reapply any local edits you want to keep and preview the next sync.

## Resolve a conflict

When Dotfiles reports `conflict`, use the [export and diff commands](#handle-an-existing-file) to compare the copies. Leave the tracked file in place. For a manual merge, edit the tracked file to contain the result you want. If the files now match, run a normal sync. Otherwise, choose one direction.

| Desired result | Preview |
| --- | --- |
| Publish your local version, including a manual merge | `dotfiles sync --resolve local:.config/git/ignore -n` |
| Replace your local version with the server copy | `dotfiles sync --resolve remote:.config/git/ignore -n` |

Repeat `--resolve` for each conflict in the same command. Use the exact resource name, such as `'local:.config/editor/preferences.conf#theme'` for a single setting. Review the full plan, then repeat the command without `-n`.

For supported whole text files, `export --merge` uses `diff3` to combine non-overlapping edits into a separate review file. It needs a verified common version and uses the latest server revision.

```sh
dotfiles export --merge --path .zshrc --out merged.zshrc
```

Inspect the result before copying it back. If the format is unsupported, the edits overlap, or the base version is unavailable, export without `--merge` and compare manually.

## Recover files

List recent revisions with `dotfiles history --limit 10`. Choose the smallest recovery action that fits.

| Goal | Command |
| --- | --- |
| Inspect one tracked file from revision 3 | `dotfiles export --revision 3 --path .config/git/ignore --out ignore-v3` |
| Preview recovery of missing files and pending downloads | `dotfiles restore latest -n` |
| Preview the tracked files as they were at revision 3 | `dotfiles restore 3 -n` |

Substitute a revision from your history. Restore can change **multiple files**. It refuses unsynced local edits and leaves items absent from the selected revision alone. Remove `-n` to apply the restore locally. It never publishes, runs package installers, or rewinds the server. To share a restored version, review `dotfiles sync -n` and approve a new sync.

The restored file gets the owner execute bit recorded in the selected revision. Revisions created before 2.8.0 have no executable markers, so restoring from them clears that bit. Exports for manual comparison always start with mode `600`.

## Publish in the background

After a successful sync, run `dotfiles daemon --interval 30s` in a terminal. The default interval is 30 seconds and the minimum is 5 seconds. Stop it with Ctrl-C. Restart after editing your private config or updating the CLI.

The daemon checks locally and stays offline while nothing has changed. It only pushes. New items, owner execute changes, paths on the `review` list, changes involving `tool_permissions`, and conflicts require foreground review. The daemon never applies downloads or runs installers. SSH signing may prompt through your agent.

## Troubleshooting

| Message | What to check |
| --- | --- |
| `missing` | A previously tracked local item is gone. Use `restore latest -n` to recover it or [stop tracking it](configuration.md#stop-tracking-a-path). |
| `removed` | The server no longer includes the item. Review history and the other devices' tracking rules. |
| HTTP 401 | Check the Tailscale login, registered `dotfiles server-key` digest, and any [additional access policies](server.md#optional-access-policies). |
| HTTP 409 or `head changed` | Another device published during review. Run a new preview. |
| HTTP 426 | [Update the CLI](releases.md#update-the-cli) to the server's minimum version or newer. |
| HTTP 507 | The account reached its quota. Ask the operator to check storage and [increase the quota](server.md#manage-accounts-and-storage). |
| SSH signature failure | Verify the configured public key and signing mode. For uploads check `ssh-add -l` and `SSH_AUTH_SOCK`. |

Keep `~/.local/state/dotfiles-v2` private. It contains verified revision and file digests, discovery names, and package state. If you see a rollback, divergent history, or an invalid baseline, preserve both the state and your local files. Compare the last verified revision with another device and the operator's backups before resuming. Deleting state removes the history check. A fresh client trusts the first authenticated revision it receives.
