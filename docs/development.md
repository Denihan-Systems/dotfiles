[Dotfiles](../README.md) / Development

# Development

The project builds two Go programs from one module. The CLI reads local files, prepares sync plans, and encrypts revisions. The storage server authenticates requests and stores encrypted revisions. Both programs use the same protocol definitions. Only the server depends on Laravel Go.

## Build from source

Use Go 1.27 or newer. From the repository root, build either program or both.

```sh
go build -o dist/dotfiles ./cmd/dotfiles
go build -o dist/dotfiles-server ./server
./dist/dotfiles version
./dist/dotfiles help
```

The `dist/` directory is ignored by Git. Keep personal configuration, credentials, snapshots, history, backups, and binaries out of version control. To run the server, follow the [deployment guide](server.md#run-without-docker).

## Run checks

Install OpenSSH tools for signing tests and `diff3` for merge tests. Run the same checks as CI from the repository root.

```sh
./scripts/check.sh
```

This checks formatting and module metadata, runs `go vet`, verifies that the client excludes the web framework, and runs the tests with the race detector and coverage. Tests use temporary home directories, local test servers, a disposable SSH agent, and simulated package commands. Allow loopback connections and local sockets.

For the container test, use Docker Engine and Compose on Linux.

```sh
./scripts/check-docker.sh
```

The script builds the server image and tests authentication, upload, and readback in an isolated Compose project with temporary storage. **Never run automated write tests against production.**

## Find the relevant code

| Location | Responsibility |
| --- | --- |
| [cmd/dotfiles](../cmd/dotfiles/) | CLI entry point |
| [internal/client](../internal/client/) | Commands, config, sync planning, encryption, package actions, and signed updates |
| [internal/maintenance](../internal/maintenance/) | Local software updates, cache cleanup, and the lock shared by operations that modify files |
| [internal/terminal](../internal/terminal/) | Terminal output and download progress |
| [internal/protocol](../internal/protocol/) | Shared wire types, version checks, and size limits |
| [server/bootstrap](../server/bootstrap/) | Server configuration and middleware |
| [server/routes](../server/routes/) | Account authorization, snapshot requests, and release downloads |
| [server/storage](../server/storage/) | Enrollment, quotas, and append-only histories |

Tests live alongside the code they exercise. For an example of two devices editing the same file, start with [TestTwoHomes](../internal/client/sync_test.go).

## Add default software support

The CLI embeds [one software catalog](../internal/client/catalog.toml) when it builds. Edit that file to change the defaults for everyone using the next build. For a tool you use on your own devices, [add a private recipe](software.md#custom-installers) without rebuilding.

### 1. Choose the smallest change

| What should Dotfiles do? | Where to edit | Existing example |
| --- | --- | --- |
| Update a command already on `PATH` | `[maintenance]` → `after` | Rust via `rustup` |
| Install a tool when someone selects it | Add a `[[tool]]` entry and one download source | Codex |
| Install and update from the same GitHub release | Combine `[[tool]]`, `[github.<command>]` and a release step | Laravel |
| Clear a cache | `[maintenance]` → `cleanup` | uv |

Keep tool names, arguments and release sources in TOML. Add Go code when the CLI needs a new operation or a new format to validate. The `[files]` section is independent of installation. It controls sample selections for new configs, discovery exclusions and file extensions eligible for merging.

### 2. Add the entry

**Update only.** Suppose a tool called `demo` runs `demo upgrade` to update and `demo outdated` to check for updates. Insert this line inside the existing `after = [ ... ]` array in `[maintenance]`.

```toml
{ name = "demo", tool = "demo", commands = ["upgrade"], checks = ["outdated"] },
```

The user selects the step by `name`, as in `dotfiles update demo -n`. The CLI looks up `tool` on `PATH`. Each string in `commands` or `checks` is one invocation with space-separated arguments. The CLI runs them in order without shell expansion. Omit `checks` unless the vendor provides a read-only command.

**Install and update from GitHub.** This is an alternative example for a tool that uses a release installer. Use it in place of the update-only example. The repository, asset and version output are fictional. Replace them with values you have verified.

```toml
[[tool]]
label = "example"
command = "demo"

[github.demo]
repo = "example/cli"
asset = "install-{version}.sh"
kind = "sh"
version_prefix = "Demo "
```

Add this line inside the existing `after` array to enable release checks and updates.

```toml
{ name = "demo", tool = "demo", release = true },
```

The executable name connects the three entries. Selecting `example = "demo"` in `[standalone]` enables installation. The script must install to `~/.local/bin/demo` by default. If it writes elsewhere, set `path` under `[[tool]]` to the home-relative destination. The update step checks the installed version independently of that selection.

For a release tagged `v1.2.3`, the CLI looks for `install-1.2.3.sh`, verifies the publisher's SHA-256, and expects `demo --version` to print `Demo 1.2.3` after the update. The trailing space in `version_prefix` matters.

### 3. Verify the result

From the repository root, build and inspect the new binary. These commands leave installed software unchanged.

```sh
go build -o dist/dotfiles ./cmd/dotfiles
./dist/dotfiles standalone --catalog
./dist/dotfiles update --help
./dist/dotfiles update -n
./dist/dotfiles cleanup
```

Look for the new step in the update help. The preview marks a missing executable as unavailable. Only `[[tool]]` entries appear in the standalone list. For the GitHub example, look for `example = "demo"` and `~/.local/bin/demo`.

Run [the repository checks](#run-checks) before committing. Use a temporary home, mock downloads and fake commands to test real changes. [TestCatalogReleaseLifecycle](../internal/client/catalog_test.go) exercises installation, preview, update and cleanup without contacting a vendor.

### Catalog reference

| Setting | When to use it |
| --- | --- |
| `url`, `sha256` | Download a pinned binary or script. For scripts, specify `script = "sh"` or `"bash"` and optional `env` flags. Review the script before changing the pin. |
| `[github.<command>]` | Use a GitHub release asset. Choose `kind = "sh"` for a script or `"signed-pkg"` for a macOS update that requires a signature check and Installer. |
| `[tool.manifest]` | Resolve a binary from a version 1 JSON manifest. Supply the JSON key, URL template and OS and architecture mappings. See the Proton Pass CLI entry. |
| `update`, `check` | Run the standalone tool's own updater and optional read-only check. |
| `brew`, `untap` | Allow removal of specific Homebrew packages or a tap after verifying the replacement. Omit both if no migration is needed. |
| `shims`, `refresh`, `setup` | Repair named executable links with rollback, then run setup commands. |
| `global_report`, `quiet_stages` | Parse a JSON package check or hide successful installer events in normal output. |

Dotfiles updates mise first, then runs `before`, the remaining self-updaters in catalog order, private updaters in label order and finally `after`. A successful full update also runs `cleanup` unless the user passes `--no-cleanup`.

## Build release assets

Run `./scripts/build.sh` to cross-compile macOS and Linux clients for ARM64 and AMD64 and generate `SHA256SUMS`. Set `DOTFILES_BUILD_DIR` to change the output directory from `dist/`.

[GitHub Actions](../.github/workflows/build.yml) runs checks on macOS and Linux, runs the container test on Linux, and builds the client artifacts. Version tags that match the CLI version trigger publication to GitHub Releases. To offer a build through a storage server, follow the [release signing guide](releases.md#prepare-a-signed-bundle).
