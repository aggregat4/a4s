# Changelog

All notable changes to the OpenID Provider are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

## [v3.1.0] - 2026-12-30

### Added

- Pages have an icon in the browser's tab: a white key on purple.
- Pages turn on Trusted Types: the browser refuses text that a script tries to
  use as markup or code. Only the captcha on the registration page may do so.

### Fixed

- `createkey` makes a private key that only its owner can read, and stops instead
  of overwriting an existing key.
- Password managers recognize the fields for signing in and for choosing a new
  password after a reset.

## [v3.0.0] - 2026-12-25

### Added

- `server -check` checks the configuration file and exits.

### Changed

- The configuration file is JSON with `//` and `/* */` comments and trailing
  commas. The rest of HJSON, such as names and text without quotes or `#`
  comments, is an error, which names the line.
- A setting the server does not know, such as a misspelled one, is named in a
  warning at start, and every missing one is listed at once. Numbers must not be
  in quotes.

### Removed

- The setting `jwt.issuer`, which had no effect: the issuer is `baseurl`.
- The settings `serverreadtimeoutseconds` and `serverwritetimeoutseconds`: every
  request has a minute.

### Fixed

- Restarting the server lets running requests finish, instead of cutting them
  off.
- The `emailRateLimit` settings take effect. The server ignored them and always
  used the defaults.
- An address that asked for too many emails is blocked for exactly the
  `blockPeriod`. The block was lifted at the next cleanup, and set again if the
  address asked again on the same day.
- The limit of emails per day counts every type of email to an address, instead
  of only one of them.

## [v2.4.0] - 2026-12-24

### Security

- The page behind a verification link asks for the password the address was
  registered with. Before, opening the link was enough, so the owner of an
  address could activate the password of somebody else who registered it.

### Changed

- The link in the email about deleting an account opens a page with a button to
  confirm, without a code to enter.

### Fixed

- Accounts can be deleted again. The page asked for a 6-digit code, which was
  never sent, and refused the code from the email.
- The links for getting a new verification code or deletion link lead to the
  pages that send them. Before, one was broken and the other sent nothing.
- A password reset requires at least 8 characters, like registration.
- A password that is too long gets a clear message instead of "Internal error".
- After a wrong password the login page says so and lets you try again. Before,
  it sent you back to the application, which showed an error page.
- Deleting an account also deletes its profile data, such as the name. Before,
  that stayed in the database; the upgrade removes what earlier deletions left.

## [v2.3.0] - 2026-12-24

### Security

- Signing in requires a verified email address. Until now anybody could
  register somebody else's address and sign in with it straight away. Access
  that unverified accounts already have ends with this version.
- A verification link activates the password it was requested with. Before,
  an account kept the password of whoever registered the address first, even
  when its owner registered and verified it later. Verification links sent by
  earlier versions no longer work: register again to get a new one.
- The login form only redirects to addresses that are registered for the
  client. Before, a link to the login page could send people to any site.
- An authorization code can be redeemed only once, also by requests at the same
  time, and only for 10 minutes. Expired codes used to work until the next
  cleanup.
- The log no longer contains the links for resetting a password, verifying an
  address or deleting an account.
- Other sites can no longer show the provider's pages in a frame, and a
  `Content-Security-Policy` limits scripts to the provider's own.
- Values of posted forms are no longer read from the address as well.

### Fixed

- An upgrade that fails while it changes the database leaves the database as it
  was, so it can be tried again. Before, a half-finished step made every later
  start fail.

## [v2.2.3] - 2026-12-20

### Security

- Built with Go 1.27.5, which fixes excessive CPU use on long, invalid
  hostnames (GO-2026-7051) and in HTTP/2 trailer handling (GO-2026-7052),
  excessive memory use when parsing media types (GO-2026-7037), multipart
  headers (GO-2026-7039) and JSON (GO-2026-7038), and wrongly shared HTTP/2
  connections through HTTPS proxies (GO-2026-7049).

## [v2.2.2] - 2026-11-21

### Security

- Cross-origin form posts are rejected with Go's `http.CrossOriginProtection`,
  which uses the browser's `Sec-Fetch-Site` header and otherwise compares
  `Origin` with `Host`, including the port. The token and revocation
  endpoints stay open to relying parties' servers. A post from another port
  on the same host is now rejected, and the client-controlled
  `X-Forwarded-Host` header is no longer trusted.
- Built with Go 1.27.4, which fixes an HTTP/1 server crash caused by a race
  in `net/http` (GO-2026-6859).

## [v2.2.1] - 2026-11-01

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).
