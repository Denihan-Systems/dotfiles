[Dotfiles](../README.md) / Getting started

# Getting started

Use this guide to install the CLI and publish your first file, or [connect a device to an existing history](#connect-another-device). Enroll once per person and reuse the same private config on that person's devices.

For sync, sign in to Tailscale with the account your server operator will enroll. You need the server's HTTPS address. If you're also the operator, [choose the server address](server.md#plan-the-deployment) first. You can generate the enrollment digest before the server is running.

## Install the CLI

Download `SHA256SUMS` and the binary for your device from the **same [release](https://github.com/Denihan-Systems/dotfiles/releases/latest)**. Run `uname -sm` to identify your platform.

| Platform | `uname -sm` | Binary |
| --- | --- | --- |
| macOS, Apple silicon | `Darwin arm64` | `dotfiles-darwin-arm64` |
| macOS, Intel | `Darwin x86_64` | `dotfiles-darwin-amd64` |
| Linux, ARM64 | `Linux aarch64` | `dotfiles-linux-arm64` |
| Linux, x86-64 | `Linux x86_64` | `dotfiles-linux-amd64` |

In the download directory, set `asset` to the filename from the table. The following commands verify the download and install it for your user. On Linux you can substitute `sha256sum -c -` for `shasum -a 256 -c -`.

```sh
asset=dotfiles-darwin-arm64
grep "  ${asset}$" SHA256SUMS | shasum -a 256 -c - &&
  install -d "$HOME/.local/bin" &&
  install -m 755 "$asset" "$HOME/.local/bin/dotfiles"
```

Check for an `OK` result. Add the install directory to your shell's search path, then verify that the CLI starts.

```sh
export PATH="$HOME/.local/bin:$PATH"
dotfiles version
```

If needed, add the `export` line to your shell's startup file for future sessions. You can also [build from source](development.md#build-from-source).

## Start a new history

Only run these steps for a new account. To read existing revisions you need the original config.

### 1. Create your private config

Replace the example address with the HTTPS origin of your server. Leave off the trailing slash and any path.

```sh
dotfiles init --endpoint https://dotfiles.example.ts.net
```

This creates `~/.config/dotfiles/config.toml` with a random key and a sample file selection. It won't overwrite an existing file. Back up the config privately, outside version control and the paths you sync. Anyone who obtains the key can decrypt your snapshots.

### 2. Choose a first file

Open the config in your editor. Keep the generated `endpoint` and `key`. Replace the existing `files` and `review` lines with paths relative to your home directory. For example, to share only your global Git ignore file, use these two lines **above** the `[signing]` table.

```toml
files = [".config/git/ignore"]
review = [".config/git/ignore"]
```

Choose an existing file and read it before sharing. If you want to try the example and don't have a Git ignore file yet, create one with a comment. The command leaves an existing file untouched.

```sh
mkdir -p "$HOME/.config/git"
(set -C && printf '%s\n' '# Git' > "$HOME/.config/git/ignore")
```

The `review` list prevents the [daemon](sync.md#publish-in-the-background) from automatically publishing this file.

Encryption is automatic. If you also want to sign snapshots with an SSH key, [configure signing](configuration.md#sign-snapshots) before your first upload.

### 3. Enroll with the server

```sh
dotfiles server-key
```

Give the operator your exact Tailscale login and the 64-character digest printed by the command through a trusted channel. Keep your config and any SSH private key on your own devices. If you run the server, use the digest to [create the account](server.md#enroll-users).

### 4. Publish and verify

Once the operator has enabled access, preview the upload.

```sh
dotfiles push -n
```

Look for `↑ Create` next to the file you chose. An empty server starts at revision 0. If all paths say `Absent`, check that your files exist and the paths are relative to `$HOME`.

```sh
dotfiles push
dotfiles history --limit 1
```

Type `y` to approve the plan. The first upload creates revision 1. Check that the history lists the expected path.

## Connect another device

1. [Install the CLI](#install-the-cli) and sign in to Tailscale with the same enrolled account.
2. Transfer `~/.config/dotfiles/config.toml` privately from a working device or secure backup. Keep the destination's existing config safe if it has one. Leave `~/.local/state/dotfiles-v2` on the original device. Each device builds its own sync state.
3. Place the config at the same path under the new home directory. The CLI requires a regular file with private permissions. For signed histories, install OpenSSH and make the signing key available to your SSH agent before publishing edits.

```sh
chmod 600 "$HOME/.config/dotfiles/config.toml"
dotfiles history --limit 1
dotfiles pull -n
```

Compare the latest revision with the one on your working device. Review incoming paths. Identical files can stay in place. If you see `preexisting`, [compare and back up the local file](sync.md#handle-an-existing-file) before continuing.

```sh
dotfiles pull
dotfiles sync -n
```

A pull receives files without installing packages or standalone tools. If you enabled [software sync](software.md), review the separate package actions in the sync preview. Use `dotfiles sync --manual-packages -n` for a file-only preview.

## Everyday use

Run `dotfiles sync -n` to preview and `dotfiles sync` to apply changes on each device. If you want new file selections to follow you, opt in to [sharing tracking rules](configuration.md#share-tracking-rules). For connection or file errors, see [troubleshooting](sync.md#troubleshooting).
