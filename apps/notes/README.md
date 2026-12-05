# Notes

A personal, offline-first note app: quick capture, fast full-text search,
hierarchical tags, and browsing by date. Every device holds all notes and
reconciles edits through CRDTs.

Status: milestone 1, a local app. Notes are kept on the device; sync arrives
in milestone 2. The spec is [`specs/notes-spec.md`](specs/notes-spec.md); a
clickable design reference with screenshots is in [`prototype/`](prototype/).

## Layout

- `client/` — the web app (TypeScript, Lit, CodeMirror), built into
  `client/dist/app`.
- `server/` — the Go server, which serves the client built into its binary,
  and the CRDTs and derivation in Go.
- `specs/` — the spec, and the fixtures both implementations must pass.

## Running it

```bash
task notes:run
```

builds the client and serves it on <http://localhost:8010>, in dev mode with
its database in `data/dev.db`. In dev mode "Sign in" signs in as `dev-user`
without an OpenID Provider. The server's configuration, read from the
environment, is described at the top of `server/cmd/server/main.go`.
`task notes:test` runs the Go and client tests, the browser tests included.
