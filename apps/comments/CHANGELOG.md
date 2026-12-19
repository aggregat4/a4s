# Changelog

All notable changes to the Website Comment Service are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Release notes for a tag are taken from the matching version section, so the
`Unreleased` section is renamed to the release version when a release is cut.

## [Unreleased]

### Security

- Built with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix excessive
  CPU use on long, invalid hostnames (GO-2026-7051) and in HTTP/2 trailer
  handling (GO-2026-7052).

## [v1.0.2] - 2026-11-21

### Security

- Cross-origin requests are rejected with Go's `http.CrossOriginProtection`,
  which uses the browser's `Sec-Fetch-Site` header and otherwise compares
  `Origin` with `Host`, including the port. Comment forms keep working in
  embedded iframes, which post from the comments origin. A request from
  another port on the same host is now rejected, and the client-controlled
  `X-Forwarded-Host` header is no longer trusted.
- Built with Go 1.27.4, which fixes an HTTP/1 server crash caused by a race
  in `net/http` (GO-2026-6859).

## [v1.0.1] - 2026-11-01

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).
