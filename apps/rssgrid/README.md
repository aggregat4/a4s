# RSSGrid

A simple, fast, and persistent personal dashboard for consuming text-based content from various web feeds.

## Development

RSSGrid is part of the [A4S repository](../../README.md). It needs Go, in the
version that the root `go.mod` names, and an OpenID Provider where it is
registered as a client with the redirect URL `<address>/auth/callback`.

```bash
task rssgrid:build
task rssgrid:test
```

To run it on `http://localhost:8080`:

```bash
OIDC_ISSUER_URL=http://localhost:1323 \
OIDC_CLIENT_ID=rssgrid \
OIDC_CLIENT_SECRET=<secret> \
OIDC_REDIRECT_URL=http://localhost:8080/auth/callback \
RSSGRID_COOKIE_SECURE=false \
go run ./cmd/rssgrid
```

## Configuration

Settings come from environment variables:

| Variable | Meaning | Default |
|---|---|---|
| `PORT` | Port to listen on | `8080` |
| `RSSGRID_DB_PATH` | The SQLite database file | `data/rssgrid.db` |
| `RSSGRID_UPDATE_INTERVAL` | Time between feed updates, such as `30m` or `1h` | `30m` |
| `RSSGRID_MAX_POSTS_PER_FEED` | How many posts to keep per feed; older ones are deleted | `100` |
| `OIDC_ISSUER_URL` | The OpenID Provider | required |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | RSSGrid's registration there | required |
| `OIDC_REDIRECT_URL` | RSSGrid's own address with `/auth/callback` | required |
| `RSSGRID_SESSION_KEY` | Encrypts the session cookie: at least 32 random bytes, for example from `openssl rand -base64 32` | a new one at every start, which signs everyone out |
| `RSSGRID_COOKIE_SECURE` | `false` allows the session cookie over plain HTTP | `true` |
