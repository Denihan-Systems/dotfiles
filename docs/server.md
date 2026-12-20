[Dotfiles](../README.md) / Server administration

# Server administration

The storage server keeps a separate, append-only history for each enrolled user. You can run it for one person or a group on the same Tailscale network. Users manage their files and keys with the [CLI](getting-started.md). The server needs neither a database nor access to the users' decryption keys.

## Plan the deployment

The supplied [Compose configuration](../compose.yaml) uses a Linux host with Tailscale, Docker Engine, and Docker Compose 2.24.4 or later. Use a local filesystem that supports advisory locks, hard links, and directory sync. Only one server process can use a data directory at a time.

Choose the HTTPS address clients will use, such as `https://dotfiles.example.ts.net`. Use the host's full tailnet DNS name or a [Tailscale Service](https://tailscale.com/docs/features/tailscale-services). Reserve the root path on HTTPS port 443 and restrict access to intended users. Check existing routes with `tailscale serve status` before changing them.

The request path is **client → Tailscale Serve → local server → user history**. [Tailscale Serve](https://tailscale.com/docs/features/tailscale-serve#identity-headers) forwards the signed-in user's login and strips incoming identity headers. Tagged client devices lack the required user identity. Use a device signed in as the enrolled person.

Keep the backend on `127.0.0.1` and limit local access to the host. Local processes can supply identity headers directly. The server also requires the matching bearer token for every snapshot and release request. Never expose the backend through a public proxy or Tailscale Funnel.

## Enroll users

Give the first user the HTTPS address. Have them [create their private config](getting-started.md#start-a-new-history) and send you only their exact Tailscale login and `dotfiles server-key` output through a trusted channel. This step works offline. If you're hosting for yourself, run the client commands on your workstation.

Create `/etc/dotfiles.env` outside the checkout, owned by root with mode `600`. Replace the example origin, login, and digest. Keep the JSON array on one line.

```dotenv
APP_URL=https://dotfiles.example.ts.net
DOTFILES_USERS='[{"login":"alex@example.com","auth_sha256":"REPLACE_WITH_SERVER_KEY_DIGEST"}]'
```

The server requires at least one account. Each entry has the following fields.

| Field | Meaning |
| --- | --- |
| `login` | Exact value of the `Tailscale-User-Login` header |
| `auth_sha256` | The 64 lowercase hexadecimal characters printed by `dotfiles server-key` |
| `quota_bytes` | Optional per-account storage limit, in bytes. For example, `2147483648` allows 2 GiB. |

Add one object per person. Duplicate logins or digests prevent startup. Additional devices for the same user share the original private config and need no extra entry.

## Start the server

Run these commands from the checkout on the Linux host with permissions to manage Docker and read the environment file. The container runs as UID and GID `48043`. Its root filesystem is read-only. The writable data directory mounts at `/data`.

For a **new installation only**, create the data directory.

```sh
install -d -m 700 -o 48043 -g 48043 /srv/dotfiles/data
```

For an existing store, check that the service user can read and write the directory and read all revisions. See [migration](#migrate-a-single-user-store) if revisions are stored at the root.

To override host paths, set `DOTFILES_DATA_DIR` or `DOTFILES_ENV_FILE` in the shell running Compose. If you use [signed CLI releases](releases.md#serve-a-signed-bundle) or the [authorization socket](#optional-access-policies), include the corresponding Compose files before starting.

```sh
docker compose config --quiet
docker compose up -d --build --wait
docker compose ps
curl -fsS http://127.0.0.1:18943/up
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18943/v1/0
```

The health check should succeed. The unauthenticated API request should return **401**. Compose uses host networking to reach the loopback listener and publishes no Docker ports.

## Connect Tailscale Serve

For a dedicated host, use the [Serve CLI](https://tailscale.com/docs/reference/tailscale-cli/serve) to proxy HTTPS to the local listener. Follow any prompts to enable HTTPS on your tailnet.

```sh
tailscale serve --bg --https=443 http://127.0.0.1:18943
tailscale serve status
```

If you use a named Tailscale Service instead, configure the service for TCP 443, authorize the host, and use the service name in the command, for example `tailscale serve --service=svc:dotfiles --https=443 http://127.0.0.1:18943`.

Confirm the advertised origin matches both `APP_URL` and the client's `endpoint`. On an enrolled device, run `dotfiles history` and `dotfiles push -n`. An empty history is expected on first use. The user can now [publish the first revision](getting-started.md#4-publish-and-verify).

## Manage accounts and storage

Edit `DOTFILES_USERS` to add an account, remove access, or adjust a quota. Recreate the service with the same environment and Compose files.

```sh
docker compose up -d --force-recreate --wait
```

- **Revocation** takes effect when the new configuration is active. Removing an account preserves its files. Stop the service to disable all accounts.
- **Login changes** can preserve history. Verify the person's identity, then update their login while retaining the digest. Each user's directory is `/data/users/<auth_sha256>/`.
- **Quotas** default to 1 GiB per user. Each revision counts for at least 4 KiB. When an upload would exceed the quota, the server returns HTTP 507 and keeps reads available. Check free space and inodes before raising the limit.
- **Backups** should include the entire data directory, enrollment file, and deployment settings. Stop the writer for a consistent copy or use a consistent filesystem snapshot. Protect backups separately from client keys. Preserve the live data before restoring. Clients that have seen later revisions reject an older history.

### What the server can verify

Each upload is a complete snapshot. The client derives separate encryption and access keys, optionally signs the revision, compresses it with gzip, and encrypts it with AES-256-GCM. The revision includes the previous encrypted revision's digest. Clients check history against their local state.

The server checks authentication, sequence numbers, upload size, and quota. It stores opaque bytes and cannot verify the contents or SSH signatures. An authenticated writer can still append invalid data. Keep independent backups.

| Limit | Size |
| --- | --- |
| Individual file | 1 MiB |
| Serialized revision before compression | 4 MiB |
| Encrypted upload | 8 MiB |

## Optional access policies

Enrollment works on its own. You can require one or both additional checks. A failed check denies access.

- **Local allowlist.** Set `TAILNET_ACCESS_FILE` to a readable JSON file mapping user IDs to logins, such as `{"userid:123":"alex@example.com"}`. The server validates the keys and matches the request's login against the values. It rereads the file on each request. If you use Docker, mount the policy where the container can read it.
- **Authorization service.** Add [compose.tailnet.yaml](../compose.tailnet.yaml) to the Compose files and set `TAILNET_SOCKET_DIR` to a protected host directory containing `auth.sock`. Give group `48043` permission to connect. The server sends only the login, such as `{"login":"alex@example.com"}`, to `POST /dotfiles/authorize` over the Unix socket. Only HTTP 204 within two seconds grants access. Never mount the Docker socket.

## Run without Docker

[Build the server](development.md#build-from-source) and supply the same enrollment variables through its process environment. Set `DOTFILES_DATA` to an absolute storage path and optionally `DOTFILES_RELEASES` to a signed bundle directory. For a broker, set `TAILNET_AUTH_SOCKET` to the full socket path.

Run `dotfiles-server` to start, `dotfiles-server health` to check a running instance, or `dotfiles-server route:list` to list endpoints. The listener requires `127.0.0.1`. Set `SERVER_PORT` to change the default port of 18943 and update the Serve target accordingly.

## Migrate a single-user store

This applies only to older stores with numbered files such as `1.sealed` directly under the data root.

1. Record the latest verified revision with `dotfiles history`. Confirm that `dotfiles server-key` matches the original `DOTFILES_AUTH_SHA256`. Stop the old writer and back up the entire store, environment, and deployment.
2. Keep `DOTFILES_AUTH_SHA256` at its original value and use that digest in the owner's `DOTFILES_USERS` entry. This variable selects the legacy layout. Enrollment still controls access. Omit the variable for fresh stores.
3. Start the new server with the same data directory and any existing release overlay. Leave the original files in place. Additional users get separate directories. Gaps or invalid revision files prevent startup.
4. Verify the original history and run `dotfiles sync -n` before allowing writes. Confirm that other accounts have separate histories.
5. To roll back, stop the new writer first. Preserve all current data, including new users' directories. Restrict access to the original owner before starting an older single-user server.

### Shared authorization lifecycle

An operator must update both the exact Serve login at the store and the central authorization list when a login changes. A configured socket is required on every request, including release downloads. The broker can serve this list independently of browser sign-in. Never drop the socket overlay as an outage workaround. Verify a newly loaded broker policy revision before confirming offboarding.
