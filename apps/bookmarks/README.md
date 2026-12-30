# Delicious Bookmarks

A really simple web based bookmark storage and retrieval system that can be easily integrated in bookmarklets and extensions and which can serve as a very basic replacement for `del.icio.us`- or `pinboard`-like services.

In addition to storing, editing and searching bookmarks, the system also contains a simple webpage archiver. If you mark a page as read later it will be fetched and the contents of the page will be reduced to just the content and the page is stored in the database. These archived pages can be read in Bookmarks, which keeps your place in each of them, and the unread ones are available to clients through an RSS feed.

## Starting the Server

Bookmarks needs an OpenID Provider where it is registered as a client with the
redirect URL `<address>/oidccallback`. To run it on `http://localhost:8080`:

```bash
OIDC_ISSUER_URL=http://localhost:1323 \
OIDC_CLIENT_ID=bookmarks \
OIDC_CLIENT_SECRET=<secret> \
OIDC_REDIRECT_URL=http://localhost:8080/oidccallback \
BOOKMARKS_COOKIE_SECURE=false \
go run ./cmd/server
```

Settings come from environment variables:

| Variable | Meaning | Default |
|---|---|---|
| `PORT` | Port to listen on | `8080` |
| `BOOKMARKS_DB_PATH` | The SQLite database file | `data/bookmarks.db` |
| `BOOKMARKS_BASE_URL` | The public address, used in the feed | `http://localhost:<PORT>` |
| `OIDC_ISSUER_URL` | The OpenID Provider | required |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | Bookmarks' registration there | required |
| `OIDC_REDIRECT_URL` | Bookmarks' own address with `/oidccallback` | required |
| `BOOKMARKS_SESSION_KEY` | Encrypts the session cookie: at least 32 random bytes, for example from `openssl rand -base64 32` | a new one at every start, which signs everyone out |
| `BOOKMARKS_COOKIE_SECURE` | `false` allows the session cookie over plain HTTP | `true` |
| `BOOKMARKS_PAGE_SIZE` | Bookmarks on a page | `50` |
| `BOOKMARKS_FEED_MONTHS` | Months that an article stays in the feed after it is marked as read later | `6` |
| `BOOKMARKS_CRAWL_INTERVAL_SECONDS` | Time between downloads of articles | `300` |
| `BOOKMARKS_CRAWL_BATCH` | Articles to download each time | `20` |
| `BOOKMARKS_DOWNLOAD_ATTEMPTS` | Tries for an article or an image | `5` |
| `BOOKMARKS_DOWNLOAD_TIMEOUT_SECONDS` | Time for one download | `20` |
| `BOOKMARKS_DOWNLOAD_MAX_BYTES` | Size of one page. Larger ones are not downloaded | `10485760` |
| `BOOKMARKS_IMAGE_MAX_BYTES` | Size of one image in an article. Larger ones are not stored | `5242880` |
| `BOOKMARKS_PDF_MAX_BYTES` | Size of one PDF. Larger ones are not stored | `52428800` |
| `BOOKMARKS_USER_AGENT` | How the downloads identify themselves. Some sites refuse names they do not know | `Mozilla/5.0 (compatible; DeliciousBookmarks)` |

## Security

All pages require authentication. The only public address is the read later feed, because feed readers cannot sign in: it contains a random ID that nobody can guess, so treat the address like a password.

All queries use bound variables to prevent SQL injection attacks.

All pages are generated using go templates and all database strings are automatically escaped for the corresponding context they are used. This prevents Cross Site Scripting (XSS) attacks.

Requests that change something are rejected when they come from another site, which prevents Cross Site Request Forgery (CSRF). Pages also tell the browser to run no scripts and not to let other sites show them in a frame. Only the pages of articles and PDFs run scripts, which come from Bookmarks itself. The text of articles is sanitised, and their images are served in a way that keeps scripts in them from running.

It is a good idea to operate the service behind a reverse proxy so you can layer concerns like HTTPS and rate limiting on top of it.

The canonical reverse-proxy configuration is maintained under
[`../../deploy/nginx`](../../deploy/nginx). Login rate limiting belongs at the
OpenID Provider, where the login endpoint actually lives.

## Building

Build locally from the monorepo root with `task bookmarks:build`. Build the
versioned Linux deployment archive using:

```bash
task package APP=bookmarks VERSION=v1.5.0
```

## Testing

`task bookmarks:test` runs the Go tests, and `task bookmarks:test:browser` the
browser tests in Chromium, at the size of a computer and of a phone. The browser
tests start a server of their own, where they add articles without downloading
them.

## Migrating from Pinboard

The distribution includes a tool that imports the JSON export of a Pinboard account. It creates the database and the user if they do not exist.

```bash
./bmimporter -bookmarksDbFilename data/bookmarks.db -importUsername me@example.com -importFile my-pinboard-bookmarks.json
```

The username is the user's subject (`sub`) at the OpenID Provider. For the one in this repository, that is the email address.

## Bookmarklet

You can call the `/addbookmark` page using a bookmarklet in the browser to quickly allow capturing new bookmarks. The code can look something like this (replace the URL with your own instance):

```js
javascript:void(window.open(`https://example.com/addbookmark?description=${encodeURIComponent(document.querySelector('meta[name="description"]')?.content  ?? document.querySelector('meta[name="twitter:description"]')?.content ?? "")}&title=${encodeURIComponent(document.title)}&url=${encodeURIComponent(location.href)}`,'Save Bookmark', 'width=700,height=500,left=0,top=0,resizable=yes,toolbar=no,location=no,scrollbars=yes,status=no,menubar=no'));
```

Note the usage of query parameters to prefill a bunch of fields from the existing metadata of the page.

## Architecture

This is a web application written in go, distributed as a statically linked binary. It stores its data in an SQLite database: `users` have `bookmarks`, and `read_later` holds the downloaded contents of the ones marked as read later.

User authentication uses OpenID Connect. No credentials are stored.

After logging into the application a cookie is set that is symmetrically encrypted and which contains the userid of the authenticated user.

A crawler in the server regularly downloads the pages marked as read later. It stores their text and copies of their images in the database, or the whole file of a PDF, until the bookmark is deleted.

The crawler sends the headers that sites expect from a browser, but identifies itself with a name of its own. It leaves time between requests to a site. When a site is overloaded or cannot be reached, it leaves the site alone for as long as the site asks (`Retry-After`), or for five minutes. A failed download is tried again after 5 minutes, 30 minutes, 3 hours and 18 hours, but not if the site says that the page does not exist or is not allowed. `/readlater/downloads` lists the unread articles that are not downloaded, and can try them again. It only downloads what a user has bookmarked and follows no links, so it does not read `robots.txt`.

PDFs are shown with [PDF.js](https://mozilla.github.io/pdf.js/). The parts that Bookmarks serves are copied into `internal/server/public/pdfjs`, so that building needs only Go. To update them, change the version of `pdfjs-dist` in `browser-tests/package.json` and run `task bookmarks:update-pdfjs`. The browser tests check that the copy is the pinned version.

The web application needs JavaScript only for keeping your place in an article and for showing PDFs. Everything else works without it, not for ideological reasons but simply because it doesn't need any at the moment. [READER.md](READER.md) describes how reading works.

The application supports adding, editing, searching and showing all bookmarks.

The bookmarks collection page is reverse chronologically sorted and paged using the [Scrolling Cursor pattern](https://www2.sqlite.org/cvstrac/wiki?p=ScrollingCursor) in sqlite.

Pages are delivered with gzip compression.

Browsers keep a copy of the bookmarks page and ask each time whether it is still current. The server compares the contents (`ETag`) and sends the page only if it changed.

Full text search is implemented using the SQLite FTS5 extension.

One requirement of the design was that the `/addbookmark` page should be easily invokable from a bookmarklet or a browser extension as a shortcut for adding new URLs.
