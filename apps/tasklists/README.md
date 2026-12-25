# A4 Tasklists

A4 Tasklists is a full-stack task manager built around CRDT-based list and item
ordering. The repository includes:

- A TypeScript/Lit single-page app (`client/`)
- A Go HTTP backend with SQLite storage (`server/`)
- Playwright E2E tests against the natively built server

## Repository Layout

- `client/`: frontend app, unit tests, and Playwright tests
- `server/`: sync API, auth middleware, SQLite storage, and static file hosting
- `docs/`: deployment and operational documentation
- `specs/`: protocol and data format specs
- `features/`: feature notes and design artifacts
- `scripts/`: local/dev/build helper scripts

## Prerequisites

Go, Node.js and pnpm, as the [root README](../../README.md#development)
describes. Install the workspace dependencies once from the monorepo root:

```bash
pnpm install
```

## Local Development

Run the full app locally (build frontend, run server in dev auth mode):

```bash
./apps/tasklists/scripts/run-local.sh
```

Defaults used by `run-local.sh`:

- `TASKLISTS_AUTH_MODE=dev`
- `PORT=8080`
- `TASKLISTS_DB_PATH=./server/data.db`
- `TASKLISTS_STATIC_DIR=./client/dist`

Open `http://localhost:8080`.

## Testing And Linting

### Server

```bash
go test ./apps/tasklists/server/...
```

The root `Taskfile.yml` provides the full monorepo checks. The command above
runs the Tasklists server test suite directly.

### Client

```bash
pnpm --dir apps/tasklists/client run lint:deps
pnpm --dir apps/tasklists/client run lint:css
pnpm --dir apps/tasklists/client run test:unit
```

### E2E (Playwright)

```bash
pnpm --dir apps/tasklists/client run test:e2e
```

The browser tests build the Go server and start it natively with a fresh
database (`scripts/run-test-server.sh`), so they need Go but not Docker. Each
test signs in as a dev-mode user of its own, so all tests run in parallel.

Run the complete server, unit, and browser suite through `task tasklists:test`.

The model tests take their number of runs from `MODEL_RUNS` (unit, default 100)
and `UI_MODEL_RUNS` (browser, default 3). The nightly workflow runs them much
longer.

To smoke-test the deployed embedded-static path as well:

```bash
pnpm --dir apps/tasklists/client run test:e2e:embedded
```

The OIDC session reauthentication flow runs against a server configured with the
in-repo mock OpenID Provider (`server/cmd/mockidp`):

```bash
pnpm --dir apps/tasklists/client run test:e2e:oidc
```

The Firefox and mobile WebKit smoke tests run nightly. To run them locally,
install those browsers first:

```bash
pnpm --dir apps/tasklists/client exec playwright install firefox webkit
pnpm --dir apps/tasklists/client run test:e2e:cross-browser
```

## Deployment

Deployment, runtime configuration, release packaging, and Linux service
examples live in `docs/deployment.md`.

### NGINX And SSE

The app uses a Server-Sent Events stream at `/sync/events`. The canonical Nginx
site and shared SSE settings live under
[`../../deploy/nginx`](../../deploy/nginx); keep buffering disabled and the
proxy timeout longer than the server's 30-second heartbeat.

## API And Data Specs

- Sync protocol: `specs/protocol-spec.md`
- Export/import snapshot schema: `specs/export-snapshot-spec.md`

## Component-Specific Docs

- Backend details: `server/README.md`
- Deployment and runtime docs: `docs/deployment.md`
