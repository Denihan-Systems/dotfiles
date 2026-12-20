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

## Build release assets

Run `./scripts/build.sh` to cross-compile macOS and Linux clients for ARM64 and AMD64 and generate `SHA256SUMS`. Set `DOTFILES_BUILD_DIR` to change the output directory from `dist/`.

[GitHub Actions](../.github/workflows/build.yml) runs checks on macOS and Linux, runs the container test on Linux, and builds the client artifacts. Version tags that match the CLI version trigger publication to GitHub Releases. To offer a build through a storage server, follow the [release signing guide](releases.md#prepare-a-signed-bundle).
