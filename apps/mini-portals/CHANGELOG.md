# Changelog

All notable changes to Mini Portals are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

### Added

- A public index of entries grouped by year, entry pages with a Markdown post
  and curated links, a page of recent changes and an Atom feed of them.
- A curator UI behind the A4S OpenID Provider: an inbox where proposed links
  are edited and approved or rejected, and pages to add and edit entries and
  their links.
- Portal themes: the public pages share one set of HTML, and a portal styles
  them with its own `theme.css`. A theme for the Tadao Ando portal.
- `/healthz` and `/version` endpoints, a strict Content Security Policy and
  revalidated, ETag-cached stylesheets.
- Submitting a page: a curator submits an address in the inbox or with a
  bookmarklet, and the portal reads it in the background, following
  robots.txt, and proposes it. A portal with a model has it drafted: the
  matching entry, an annotation and an excerpt, with the model's confidence
  and reasons and the page as it was read kept alongside.
- A monthly budget for model calls: each call reserves its highest cost
  first, a call over the budget is not made, and the inbox shows what the
  month has cost.
- A portal's file, named by `MINIPORTALS_CONFIG`, sets its title, scope,
  theme, model and budget.
- Seeding the catalog from Wikidata: the portal's file names the works to
  take (for Ando, every item whose architect is Tadao Ando), and a curator
  starts a run on the new "New entries" page. Each work not yet known is
  proposed with its English and Japanese names, type, year and Wikipedia
  article; approved and rejected works are not proposed again.
- Entries have other names, in any language. They are shown on the public
  entry page and help drafting match sources.
- A drafted page that is on topic but fits no entry is proposed as a new
  entry, with the page as its first link.

### Security

- Built with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix excessive
  CPU use on long, invalid hostnames (GO-2026-7051) and in HTTP/2 trailer
  handling (GO-2026-7052).
