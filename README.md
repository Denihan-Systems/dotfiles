<p>
  <a href="https://github.com/Denihan-Systems">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset=".github/brand/denihan-systems-white.png">
      <img src=".github/brand/denihan-systems-black.png" width="240" alt="Denihan Systems">
    </picture>
  </a>
</p>

# Dotfiles

Dotfiles syncs configuration files and individual settings across your macOS and Linux devices. You choose what to share, preview changes in the terminal, and decide when to apply them.

Each time you publish changes, the command-line tool saves a complete snapshot of your selection. It encrypts the snapshot on your device and sends it to a self-hosted server over Tailscale. Everyone using the server has a separate key and revision history.

**[Get started](docs/getting-started.md)** · [Connect another device](docs/getting-started.md#connect-another-device) · [Host a server](docs/server.md)

## How sync works

Suppose you track your global Git ignore file and add a pattern on your laptop. A preview shows which line changed and where the edit will go.

```console
$ dotfiles sync -n
Dotfiles  ·  sync
  ↑ Update ~/.config/git/ignore · line 2 · 0 → 1 lines · 6 → 12 bytes
  Revision 1 · 1 outgoing · 0 incoming
  Preview only. No changes made.
```

Run `dotfiles sync` to review and approve the upload. On your other device, the same command shows the change as an incoming download (`↓`). If both devices edited the file differently, sync stops so you can [compare the two copies](docs/sync.md#resolve-a-conflict).

You can also track just a few settings in a file, recover a previous revision, or share a list of Homebrew packages. File sync works without Homebrew.

## Getting started

Ask your server operator for the HTTPS address or [deploy your own server](docs/server.md). Then [install the CLI](docs/getting-started.md#install-the-cli) on each device.

- **Starting a new history?** [Create a private config](docs/getting-started.md#start-a-new-history), select files, and give the operator the digest printed by `dotfiles server-key`.
- **Already have a history?** [Transfer your existing config](docs/getting-started.md#connect-another-device) and preview with `dotfiles pull -n`. Running `init` generates a different key.

Back up your private config securely. It contains the key needed to decrypt your history. The server cannot recover it for you.

## Rebuild a workstation

[Define a workstation](docs/workstations.md) with shared defaults and a profile for each machine. Preview locally with `dotfiles plan --host NAME`. Bind the machine with `dotfiles host NAME` before using `dotfiles apply`. A bound host syncs files separately from software changes. Workstation management can also run offline from the sync service.

## Manage software

You can preview software updates on one device without setting up sync. These commands show what your installed version of Dotfiles supports.

```sh
dotfiles catalog               # Search bundled and private recipes
dotfiles update -n             # Preview updates for installed software
dotfiles standalone --catalog  # List tools Dotfiles can install directly
```

To [install a standalone tool](docs/software.md#standalone-tools), select it in your private config and review the migration plan. To [add support for a tool](docs/development.md#add-default-software-support) in future builds, edit the [bundled catalog](internal/client/catalog.toml).

## Guides

| Guide | What you'll learn |
| --- | --- |
| [Getting started](docs/getting-started.md) | Install a release, enroll, and sync two devices |
| [Configuration](docs/configuration.md) | Select files and settings, share tracking rules, and enable signing |
| [Sync and recovery](docs/sync.md) | Read a plan, resolve conflicts, restore files, and troubleshoot errors |
| [Software](docs/software.md) | Capture macOS settings, install locked mise and Nix tools, and manage Homebrew and standalone software |
| [Server administration](docs/server.md) | Deploy the server, manage accounts, and back up histories |
| [CLI releases](docs/releases.md) | Update the CLI or publish a signed bundle for your server |
| [Development](docs/development.md) | Build both programs, extend the software catalog, and run isolated tests |

Run `dotfiles help` for the command list or `dotfiles help sync` for the options on a specific command.
