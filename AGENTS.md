# A4S Development Guidelines

## HTML

- Write semantic, accessible, concise HTML

## CSS

- Never use inline styles
- Use custom properties to extract design tokens from CSS and make it easier to change and reuse
- Use CSS nesting to make stylesheets more concise

## Browser support

- Before using a web platform feature for the first time, look up its
  "Baseline since" date on MDN or webstatus.dev: the date from which Chrome,
  Edge, Firefox and Safari all support it.
- Baseline for 18 months or longer: use it directly. Do not write feature
  detection, fallbacks or polyfills for it.
- Baseline for less than 18 months, or not at all: use it only if everything
  still works in a browser without it, for example a missing animation. Do
  not add polyfills. If a task cannot be done without the feature, ask first.
- The rules in this file take precedence over external guidance, such as the
  Modern Web Guidance skill. Its examples may use inline styles, inline event
  handlers or `innerHTML`, which our rules and Content-Security-Policy do not
  allow.

## Repository boundaries

- Keep applications independently buildable and deployable under `apps/`.
- Keep shared Go code under `pkg/`; it must not depend on application code.
- There is one Go module at the repository root. Do not add nested `go.mod`
  files or app-local dependency locks.
- Preserve application behavior while changing structure. Keep refactors,
  dependency upgrades, and deployment changes in distinct commits.

## Commits

- There are no pull requests. Branches are reviewed locally and rebased
  onto `main`; do not suggest or open pull requests.
- Write commit subjects as `type(app): summary`, for example
  `fix(tasklists): …` or `refactor(rssgrid): …`. Use `deps: …` for
  dependency upgrades.
- Every user-visible change adds an entry under `## [Unreleased]` in the
  affected app's `CHANGELOG.md`, in the same commit. Follow the Keep a
  Changelog sections (`Added`, `Changed`, `Fixed`, …); `task lint` checks
  the file format.
- Do not add `Co-Authored-By` trailers, AI session links, or other
  assistant attribution to commit messages.

## Tooling and validation

- Use the root Taskfile for repository orchestration: `task build`,
  `task test`, `task lint`, and `task ci`.
- The required Go checks are `gofmt`, `go vet`, `go mod verify`,
  `govulncheck`, and `deadcode`, which fails on functions that no program or
  test can reach (`scripts/check-deadcode`). Do not add `golangci-lint`,
  `staticcheck`, or `goimports` as required tooling.
- `task modernize` is a pinned, report-only review tool. Modernization changes
  should be deliberate, separately reviewed work.
- Tasklists uses the root pnpm workspace. `task tasklists:test` runs its full
  suite; the browser tests build and start the Go server natively with
  `apps/tasklists/scripts/run-test-server.sh` (no Docker). To run a single
  test, build the client and run from `apps/tasklists/client`:
  `pnpm exec playwright test -g "<name>"`.
- Every browser test is its own dev-mode user (the `a4_dev_user` cookie set in
  `tests/fixtures.ts`), so tests share no server data and all run in parallel.
  A test that opens several devices gets the same user on each of them.
- CI keeps the model tests short (`MODEL_RUNS`, `UI_MODEL_RUNS`); the nightly
  workflow runs them far longer. It also runs the Firefox and mobile WebKit
  smoke suites of Tasklists and Notes (`test:e2e:cross-browser`) and OpenID
  Provider's browser tests (`task idp:test:browser`). These need the browsers
  installed with `pnpm exec playwright install firefox webkit`.
- Keep tests deterministic: do not depend on the machine's timezone, locale,
  or the current time. Pin them in the test, or compare parsed values rather
  than formatted strings.

## Go HTTP servers

- Serve with `net/http` and route with `http.ServeMux` method and path
  patterns. Do not add web frameworks. The `middleware` package of chi may be
  used as a library (request logging, panic recovery, compression), but new
  and ported code does not use the chi router. Bookmarks follows this;
  RSSGrid and OpenID Provider still route with chi.
- Shared packages expose standard `net/http` APIs only.
- Reject cross-origin requests with `http.CrossOriginProtection`; do not
  write custom CSRF middleware. Exempt only endpoints that other servers
  call, with `AddInsecureBypassPattern` (as OpenID Provider does for `/token`
  and `/revoke`). Test that a cross-site post is rejected with 403 and a
  same-origin one is accepted.

### Server shape

New and ported servers follow Notes (`apps/notes/server`):

- `cmd/server/main.go` reads the environment, documented in its package
  comment, into a `Config` and gets the whole handler from one constructor,
  which tests call too. Variables: `PORT`, `<APP>_DB_PATH`,
  `<APP>_AUTH_MODE` (`oidc` or `dev`), `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID`,
  `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URL`, `<APP>_SESSION_KEY` and
  `<APP>_COOKIE_SECURE` (default true).
- Settings are environment variables. Only configuration with more structure
  than that has a file, as the clients of OpenID Provider and a portal of Mini
  Portals do: JSON with comments, read with `pkg/jsonc`.
- Sign-in uses `pkg/auth/session` at `GET /auth/callback` and
  `POST /auth/logout`. Dev mode needs no OpenID Provider: the user is the
  `a4_dev_user` cookie.
- `var version = "dev"` is set at release with
  `-ldflags "-X main.version=…"`, logged at start and served at
  `GET /version`. `GET /healthz` answers `ok`. Both are `no-store`.
- Every response goes through a `Protect` handler: `http.CrossOriginProtection`
  and the security headers (a strict `Content-Security-Policy`,
  `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`).
- `httpserver.SecurityHeaders` turns on Trusted Types, so scripts cannot pass
  plain strings to `innerHTML`, `serviceWorker.register` and the like. Build
  DOM nodes or use Lit templates. Where that is impossible, create a policy
  that does one thing and pass its name to `SecurityHeaders`. Do not add a
  `default` policy; OpenID Provider's captcha page is the one exception.
- Embedded assets are read once at start and served with a strong `ETag` and
  `Cache-Control: no-cache`.
- Open SQLite databases only through `pkg/sqlite`, which sets everything a
  connection needs, and migrate them with `pkg/migrations`. A database has one
  connection by default; Tasklists adds a read-only pool. The store takes a
  clock, so tests pin the time.
- The driver is `modernc.org/sqlite`: slower than `mattn/go-sqlite3`, but it
  needs no C compiler, so releases are plain `go build`s. Update
  `modernc.org/libc` only together with it, to the version in the driver's own
  `go.mod`.
- `pkg/httpserver` runs the server: it sets read-header, read, write and idle
  timeouts, and shuts it down gracefully on SIGTERM. Its `SecurityHeaders`
  sets the headers. Logging uses the standard `log` package; no chi
  middleware.

## Application-specific invariants

- Tasklists targets browsers with `crypto.randomUUID`, IndexedDB,
  `localStorage`, and `navigator.storage.persist()`. Keep controls visible,
  avoid toast notifications, and populate its state store before emitting UI
  events.
- Every Tasklists app session (a browser tab, per page load) is a sync client
  with a fresh actor id held in memory. Never store or reuse actor ids:
  clocks are per session, so a shared actor id makes different ops with the
  same `(actor, clock, scope, resourceId)` key, which the server drops.
- Tabs of one browser share Tasklists' IndexedDB. Never save a whole stored
  state or outbox from a tab's memory: saves merge into the stored state,
  outbox entries are records of their own, and a state and the operations
  that made it are saved in one transaction.
- Every account has its own Tasklists database in the browser. The first account
  keeps the default one; open databases only through `createListStorage`. Sync
  requests name the account, and the server answers 412 if another is signed in.
- OpenID Provider uses mtlog. Keep its curly-brace interpolation style and do
  not use `.With` metadata logging there.
