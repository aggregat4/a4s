# A4S

A4S is the Aggregat4 monorepo. It contains independently deployable
applications under `apps/` and shared Go packages under `pkg/`.

## Layout

- `apps/rssgrid`: RSS reader and feed service
- `apps/bookmarks`: bookmark management service
- `apps/idp`: OpenID Provider
- `apps/tasklists`: offline-first task lists that sync between devices
- `apps/notes`: offline-first notes
- `apps/mini-portals`: hand-curated collections of links on one topic
- `pkg`: shared Go libraries
- `web/styles`: shared colors, type and element styles
- `deploy`: systemd units, Nginx sites and the deployment scripts

Each application has its own README and changelog. Conventions for changing the
code are in [`AGENTS.md`](AGENTS.md).

## Development

Prerequisites are Go and pnpm in the versions that [`go.mod`](go.mod) and
[`package.json`](package.json) name, Node.js 22 or later, and
[Go Task](https://taskfile.dev/). Install the task runner once and make its Go
bin directory available on `PATH`:

```bash
go install github.com/go-task/task/v3/cmd/task@v3.54.0
```

Install the JavaScript workspace dependencies and the browser that the tests of
Tasklists and Notes run in, then use the root tasks:

```bash
pnpm install
pnpm --filter a4-tasklists exec playwright install chromium
task build
task test
task lint
task ci
```

`task ci` runs linting, security checks, all tests, and all builds. Application
specific commands remain available through the namespaced task names such as
`task idp:test` and `task tasklists:build`.

## Deployment

Canonical Debian systemd units, Nginx sites, sanitized configuration examples,
and operational runbooks live in [`deploy/`](deploy/README.md). Production
secrets and mutable service data remain outside the repository.

Build a versioned Linux deployment archive and checksum for one application
with the common packaging task:

```bash
task package APP=rssgrid VERSION=v1.5.0
task package APP=tasklists VERSION=tasklists/v1.5.0
```

Outputs are written to the ignored `dist/releases/` directory by default.

## Publishing releases

Pushing an application-scoped release tag starts the
[`Publish release`](.github/workflows/release.yml) workflow. A tag is the name
of the application's directory and the version, such as `notes/v1.2.3`. It must
point to a commit reachable from `main`.

Changes accumulate under `## [Unreleased]` until a release is cut. Cutting a
release is two steps on `main`.

First, add a release commit that renames the `Unreleased` section to the release
version and date, and starts a fresh, empty `Unreleased` section:

```markdown
## [Unreleased]

## [v1.5.0] - 2026-01-31

### Fixed

- ...
```

Then tag that commit and push the tag:

```bash
git tag -a tasklists/v1.5.0 -m "Tasklists v1.5.0"
git push origin tasklists/v1.5.0
```

The workflow re-runs `task ci`, builds the matching Linux/amd64 package, checks
its SHA-256 file, and creates a GitHub Release with the archive and checksum as
assets. Release notes come from the matching `## [vX.Y.Z]` section of
`apps/<app>/CHANGELOG.md` via `scripts/changelog-notes.sh`; when no section
exists the workflow falls back to GitHub's generated notes starting at the
previous tag for that service. Prerelease tags become GitHub prereleases, and no
service release is marked as repository-wide “Latest”. It never deploys to a
host. The repository must allow GitHub Actions to use a write-capable workflow
token; the workflow requests only `contents: write`.
