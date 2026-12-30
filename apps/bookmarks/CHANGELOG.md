# Changelog

All notable changes to Delicious Bookmarks are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v2.5.0] - 2026-12-30

### Added

- "Read Later" shows how many articles are downloaded, waiting or failed, and
  leads to a list of those that are not downloaded. Failed downloads can be tried
  again there, one by one or all at once.

### Changed

- An article whose download failed for good says "Could not be downloaded".
  "Only on the original site" is now only for pages without text, like videos.

## [v2.4.1] - 2026-12-30

### Fixed

- "Read Later" shows the page that a PDF was left at. It showed an older one, or
  none, after scrolling several screens ahead or leaving soon after scrolling.

## [v2.4.0] - 2026-12-30

### Added

- PDFs can be read in Bookmarks. They are stored like articles, open at the page
  where you were, and can be zoomed and downloaded. "Read Later" shows the page
  you are on. PDFs that you marked before are downloaded again.
- `BOOKMARKS_PDF_MAX_BYTES` sets how large a PDF can be. Larger ones can only be
  read on their site.

## [v2.3.2] - 2026-12-30

### Changed

- The icon on the home screen is a yellow face on white, so that it also looks
  good when an iPhone shows dark icons.

## [v2.3.1] - 2026-12-30

### Fixed

- Bookmarks has an icon on the home screen of phones and tablets.

## [v2.3.0] - 2026-12-30

### Changed

- The icon in the browser's tab is a sharper, bolder 😋 that is easier to
  recognize at small sizes. It also shows where you are not signed in, such as in
  feed readers.

### Fixed

- On a slow connection, an article could open a little before the place where you
  were, because an older place arrived after the newer one.

## [v2.2.0] - 2026-12-30

### Added

- "Read Later" shows when each article was added, and can list the unread ones
  with the newest or the oldest first. The browser remembers the order.

## [v2.1.0] - 2026-12-30

### Added

- Articles can be read in Bookmarks. "Read Later" lists them, with the ones you
  have started at the top, and bookmarks with an article have a "Read" link.
  How far you are is shown in percent and in words left.
- Bookmarks keeps your place in an article, on all your devices. A bar marks the
  paragraph where you are. It follows as you read, and you can click a paragraph
  or press `j` and `k` to move it. A tap far away from it can be undone.
- Articles can be marked as read and unread.

### Changed

- Articles marked as read leave the feed.
- The pages fit the screens of phones and tablets, with larger buttons and links
  for touch.
- The text of an article is kept until its bookmark is deleted. Before, it was
  deleted with the age that `BOOKMARKS_FEED_MONTHS` sets, which now only limits
  the feed. Articles that had expired are downloaded again.
- Downloads look more like those of a browser, so fewer sites refuse them, and
  identify themselves with the name that `BOOKMARKS_USER_AGENT` sets.
- A failed download is tried again later and later, over about a day, instead of
  at once. A site that asks to be left alone for a while is, and requests to the
  same site have some time between them. `BOOKMARKS_DOWNLOAD_ATTEMPTS` is now 5
  by default.
- The images of articles are stored in the database. `BOOKMARKS_IMAGE_MAX_BYTES`
  limits the size of each.

### Fixed

- An old bookmark that is marked as "read later" is downloaded too. The age that
  counts for the feed is the time since it was marked.
- An article whose "read later" is taken back leaves the feed. Marking it again
  tries a failed download again.
- A page that is larger than `BOOKMARKS_DOWNLOAD_MAX_BYTES` is not saved without
  its end any more, but reported as failed. The limit is now 10 MB by default.
- An error page of a site is not saved as the article any more. The download is
  tried again instead.
- The server refuses to start with the example text of the environment template
  as its `BOOKMARKS_SESSION_KEY`. Anyone who knew it could forge a session.

## [v2.0.0] - 2026-12-25

### Added

- Pages tell the browser to run no scripts at all, and not to let other sites
  show them in a frame.

### Changed

- "Delete..." opens its confirmation without a script.
- The settings have the names that the other applications use, which the README
  lists: `OIDC_ISSUER_URL` instead of `DELBM_OIDC_IDP_SERVER`, for example. The
  default port is 8080. `deploy/migrations/standard-env.sh` moves the settings of
  an installed server.

### Removed

- A `.env` file in the working directory is not read any more.
- `DELBM_SERVER_READ_TIMEOUT_SECONDS` and `DELBM_SERVER_WRITE_TIMEOUT_SECONDS`:
  every request has a minute.

### Fixed

- Restarting the server lets running requests finish, instead of cutting them
  off.
- An OpenID Provider that cannot be reached at start is reported as an error
  message, instead of a crash.
- The feed listed articles that were not downloaded yet, without title and
  text, and feed readers showed them again once they were.
- The cookie that belongs to a sign-in in progress is sent over HTTPS only, like
  the session cookie.

## [v1.5.0] - 2026-12-24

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
- Every user can bookmark the same URL. Before, saving a URL that somebody else
  had bookmarked replaced that person's title, description, tags and privacy
  setting, and the user who saved it got no bookmark.
- Searching for text such as `c++`, `foo-bar` or `example.com` no longer fails.
- A deleted bookmark disappears from the list right away. Before, the browser
  could keep showing its old copy of the page.
- A database error while collecting read-later articles no longer stops the
  server. This could happen when a bookmark was deleted at the wrong moment.
- An upgrade that fails while it changes the database leaves the database as it
  was, so it can be tried again. Before, a half-finished step made every later
  start fail.

### Security

- The crawler for read-later articles only connects to public addresses. Before,
  a bookmark could make it read pages of the server's own network and show them
  in the feed.
- After signing in, users always stay on this site. Before, a link to it with
  two slashes in front of another site's name led there after the sign-in.

## [v1.4.0] - 2026-12-20

### Changed

- Bookmarks signs in with the session code that the other a4s apps share.
  The login cookie has a new name and format, so everyone is logged out once
  after the upgrade. It is now `HttpOnly` and `SameSite=Lax`, and `Secure`
  when the OIDC redirect URI uses `https`.
- `DELBM_SESSION_COOKIE_SECRET_KEY` must be base64 of at least 32 bytes or
  text of at least 32 characters; the server does not start with a shorter
  key.

### Security

- Built with Go 1.27.5, which fixes excessive CPU use on long, invalid
  hostnames (GO-2026-7051) and in HTTP/2 trailer handling (GO-2026-7052),
  excessive memory use when parsing media types (GO-2026-7037), multipart
  headers (GO-2026-7039) and JSON (GO-2026-7038), and wrongly shared HTTP/2
  connections through HTTPS proxies (GO-2026-7049).

## [v1.3.0] - 2026-11-21

### Changed

- The server runs on the Go standard library instead of the Echo framework.
  Echo v4 has known vulnerabilities without a fix (GO-2026-6875,
  GO-2026-6872); Bookmarks did not use the affected parts, but no longer
  depends on Echo at all. Logins stay valid across the upgrade.
- A failed login shows a plain "Unauthorized" message instead of an error
  page, and opening the app in several tabs while logged out no longer
  makes the logins in the other tabs fail.
- Cross-origin form posts are rejected with Go's `http.CrossOriginProtection`,
  which uses the browser's `Sec-Fetch-Site` header and otherwise compares
  `Origin` with `Host`, including the port. A post from another port on the
  same host is now rejected, and the client-controlled `X-Forwarded-Host`
  header is no longer trusted.

### Fixed

- Saving a bookmark without an address answers 400 with a message instead
  of a server error, and other errors show the error page again instead of a
  bare message.

### Security

- Built with Go 1.27.4, which fixes an HTTP/1 server crash caused by a race
  in `net/http` (GO-2026-6859).

## [v1.2.1] - 2026-11-01

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).
- Upgraded `golang.org/x/net` to v0.62.0, fixing unsafe HTML rendering of
  raw text (GO-2026-6866) and quadratic parsing time on crafted pages
  (GO-2026-6860) when crawling bookmarked pages.
