# Changelog

All notable changes to RSSGrid are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v2.1.0] - 2026-12-30

### Added

- Pages turn on Trusted Types: the browser refuses text that a script tries to
  use as markup or code.

### Fixed

- The server refuses to start with the example text of the environment template
  as its `RSSGRID_SESSION_KEY`. Anyone who knew it could forge a session.
- RSSGrid has an icon on the home screen of phones and tablets.

## [v2.0.0] - 2026-12-25

### Added

- Pages tell the browser to run only RSSGrid's own scripts, and not to let
  other sites show them in a frame.

### Changed

- Links inside a post open in a new tab.
- All settings come from environment variables, which the README lists, with the
  names that the other applications use: `PORT` replaces `addr`,
  `RSSGRID_COOKIE_SECURE` replaces `secure_cookies` and is on by default, and the
  `RSSGRID_OIDC_…` variables lose their prefix. `deploy/migrations/standard-env.sh`
  moves the settings of an installed server.

### Removed

- The configuration file `rssgrid.json` and the `-config` flag.

### Fixed

- An OpenID Provider that cannot be reached at start is reported as an error
  message, instead of a crash.
- Posts whose feed gives no date were sorted in the server's time zone and the
  others in UTC, so they could be hours out of place. Existing ones are
  corrected too.
- The cookie that belongs to a sign-in in progress is sent over HTTPS only, like
  the session cookie.

## [v1.8.0] - 2026-12-24

### Added

- A "Sign out" button at the top of the page.

### Changed

- You stay signed in while you use the app. The session ends after 30 days
  without use; before, it ended 30 days after signing in.

### Fixed

- Signing in no longer ends on a bare "Unauthorized" page when it takes longer
  than 5 minutes: there is an hour, and a failed attempt offers to try again.
  Several tabs can sign in at the same time and each return to their page.
- Sending a form after the session ended leads back to the app after signing in,
  not to an error page. The form has to be sent again.
- An upgrade that fails while it changes the database leaves the database as it
  was, so it can be tried again. Before, a half-finished step made every later
  start fail.
- The server exits with an error when its address is already in use. Before, it
  kept running without answering.

### Security

- The server closes connections that stay slow or silent, so they cannot pile
  up.
- Feeds are only fetched from public addresses, so a subscription can no longer
  reach the server's own network. Feeds larger than 20 MB are refused.
- After signing in, users always stay on this site. Before, a link to it with
  two slashes in front of another site's name led there after the sign-in.

## [v1.7.0] - 2026-12-20

### Changed

- RSSGrid signs in with the session code that the other a4s apps share.
  The login cookie has a new name and is now encrypted as well as signed, so
  everyone is logged out once after the upgrade. Flash messages travel in
  the same cookie as before.

### Security

- Built with Go 1.27.5, which fixes excessive CPU use on long, invalid
  hostnames (GO-2026-7051) and in HTTP/2 trailer handling (GO-2026-7052),
  excessive memory use when parsing media types (GO-2026-7037), multipart
  headers (GO-2026-7039) and JSON (GO-2026-7038), and wrongly shared HTTP/2
  connections through HTTPS proxies (GO-2026-7049).

## [v1.6.2] - 2026-11-21

### Security

- Form posts from other sites are rejected. Before, a page on any site could
  make a logged-in user's browser change their preferences, add, delete or
  reorder feeds, or mark posts seen. The check is Go's
  `http.CrossOriginProtection`, which uses the browser's `Sec-Fetch-Site`
  header and otherwise compares `Origin` with `Host`.
- Built with Go 1.27.4, which fixes an HTTP/1 server crash caused by a race
  in `net/http` (GO-2026-6859).

## [v1.6.1] - 2026-11-01

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).
- Upgraded `golang.org/x/net` to v0.62.0, fixing quadratic HTML parsing time
  on crafted feeds (GO-2026-6860) and unsafe raw-text rendering
  (GO-2026-6866).

## [v1.6.0] - 2026-10-03

### Changed

- Feeds are fetched in parallel (up to four at a time) during an update
  cycle, so slow or unreachable feeds no longer delay the others.
- The dashboard loads the posts of all feeds in a single query, and posts are
  indexed by feed and publication date.
- Post titles on the dashboard are real links to the post page. A plain click
  still opens the post in the dialog; middle and modified clicks open it in a
  new tab, and the dashboard works without JavaScript.
- Dashboard post dates are shown relative to now ("3 hours ago"), with the
  full date in the tooltip. All dates are marked up as `<time>` elements.
- A post is marked as read when it is opened, on the server, instead of by a
  separate request from the dashboard script. This also covers posts opened
  in a new tab. The `POST /posts/{id}/seen` endpoint is removed.
- Logs are written with `log/slog` as key/value text lines without stack
  traces. Per-feed update progress is logged at debug level.

### Removed

- The logout button and `POST /logout` route. Logging out only cleared the
  local session, so the identity provider signed the user straight back in.

### Fixed

- Adding a feed that is already known no longer fails with an internal error
  when the feed server answers 304 Not Modified.
- Foreign keys are now enforced on every database connection, so deleting a
  feed removes its posts and read states. A migration removes rows that were
  left behind earlier.
- Display preferences are validated on the server (posts per feed 1-50,
  columns 1-5) and stored together.
- The updater runs a cycle at startup, shuts down cleanly before the database
  is closed, counts only newly inserted posts, does not overwrite feed titles
  with an empty title, and no longer reports cache-skipped feeds as fetched.
- `Cache-Control: max-age` now takes precedence over `Expires`, and all HTTP
  date formats are accepted in `Expires`.
- Pruning keeps posts that are still in the feed, so they no longer reappear
  as unread on every update.
- The "mark all as read" button of a feed without a title now names the
  feed's host instead of leaving the name empty.
- Moving a feed up or down past the first or last position is now a no-op
  instead of an internal server error, and moving a feed that is not in the
  user's list returns 404.
- A template error no longer sends a partial page with a 200 status; the
  page is rendered completely before it is written.
- Two simultaneous first logins of the same user no longer fail on a
  duplicate user row.
