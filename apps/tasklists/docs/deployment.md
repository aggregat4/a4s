# Deployment

A4 Tasklists release is a single Go binary with embedded frontend assets.
Build deployment artifacts through the common monorepo packaging command.

## Build and package

```bash
task package APP=tasklists VERSION=v1.5.0
```

The command produces a `tasklists` tarball and adjacent checksum in
`dist/releases/`. The archive contains `tasklists` directly at its root. It
builds the frontend through the root pnpm workspace, embeds it in the server
binary, and restores the source static directory when finished.

## Runtime configuration

| Variable | Description | Default |
| --- | --- | --- |
| `PORT` | HTTP server port | `8080` |
| `TASKLISTS_DB_PATH` | SQLite database path | `data/tasklists.db` |
| `TASKLISTS_STATIC_DIR` | External static assets directory; takes precedence over embedded assets | unset |
| `TASKLISTS_AUTH_MODE` | `oidc`, or `dev` to run without OIDC and with a fixed user ID | `oidc` |
| `TASKLISTS_DEV_USER` | User ID used when `TASKLISTS_AUTH_MODE=dev` | `dev-user` |
| `OIDC_ISSUER_URL` | OIDC issuer URL; required unless development auth is enabled | unset |
| `OIDC_CLIENT_ID` | OIDC client ID | unset |
| `OIDC_CLIENT_SECRET` | OIDC client secret | unset |
| `OIDC_REDIRECT_URL` | OIDC callback URL | unset |
| `TASKLISTS_SESSION_KEY` | Cookie session key; base64 or 32+ characters | random per startup |
| `TASKLISTS_COOKIE_SECURE` | Secure cookie flag | `true` |
| `TASKLISTS_COOKIE_DOMAIN` | Cookie domain | unset |

Generate a production session key with:

```bash
openssl rand -base64 32
```

Example production configuration:

```bash
OIDC_ISSUER_URL=https://issuer.example.com \
OIDC_CLIENT_ID=a4-tasklists \
OIDC_REDIRECT_URL=https://lists.example.com/auth/callback \
TASKLISTS_SESSION_KEY='replace-with-openssl-output' \
./tasklists
```

## Static assets

The server prefers `TASKLISTS_STATIC_DIR` when it is configured, then falls back
to assets embedded in the release binary. The packaging command prepares the
embedded assets; use it instead of manually copying `client/dist` files.

## Example Linux service

The canonical production unit is
[`../../../deploy/systemd/tasklists.service`](../../../deploy/systemd/tasklists.service),
with its environment template at
[`../../../deploy/env/tasklists.env.example`](../../../deploy/env/tasklists.env.example).
It uses the normalized `/opt/a4services/tasklists` directory and
`tasklists.service` unit name. The repository deployment guide also documents
the one-time migration from the old `a4tasklists` names.
