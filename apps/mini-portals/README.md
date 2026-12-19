# Mini Portals

A small, hand-curated index of links on one topic. Each portal runs as its
own instance with its own database, curators and theme. The first portal
covers the work of Tadao Ando. See [`spec.md`](spec.md) for what the app is
meant to become; this is phase 1, the manual curation loop.

## Running it

```bash
task mini-portals:run
```

serves the Ando portal in dev mode on <http://localhost:8090>, with its
database in `data/dev.db`. In dev mode you are a curator: the curator UI is
at <http://localhost:8090/curate>.

The server's settings, including signing in through the A4S OpenID Provider,
are listed at the top of [`cmd/server/main.go`](cmd/server/main.go).

## Pages

- `/`: the entries, grouped by year
- `/works/{id}/{slug}`: an entry with its post and links; an address with
  an outdated slug redirects to the current one
- `/recent` and `/feed.xml`: the latest changes, as a page and an Atom feed
- `/curate`: the inbox of proposals, and from there the entries

## Themes

The public pages share one set of HTML. A portal styles them with a
`theme.css` in the folder named by `MINIPORTALS_THEME_DIR`, served at
`/theme/`. The theme loads after the base stylesheet
([`internal/web/static/public.css`](internal/web/static/public.css)): it sets
the `--portal-*` custom properties and may add rules of its own. Without a
theme folder, a plain theme built into the binary is used.
[`themes/ando`](themes/ando) is the Ando portal's theme.
