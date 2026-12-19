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
