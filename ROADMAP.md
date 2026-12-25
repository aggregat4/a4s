# Roadmap

Planned cross-application work for the A4S monorepo. Items here are agreed
direction but not yet scheduled; application-specific backlogs stay with each
application.

## Refuse the example session key

A server accepts `replace-with-openssl-rand-base64-32-output`, the text in the
environment templates, as its session key. Everyone can read it, so whoever
knows it could make a valid session cookie. `pkg/auth/session` should refuse it
at start, for all applications.

## Shared look and feel

Goal: the A4S applications look and behave like one family — the same
colors, type, spacing, buttons, form controls, dialogs and interaction rules
(controls always visible, no toast notifications) — without forcing the same
layouts or components on applications with different needs.

Current state: `web/styles` holds the shared design values, element
defaults, button looks and the wordmark. Tasklists, Notes and Mini Portals use
them, and with them follow the system's dark mode. RSSGrid, Bookmarks and
OpenID Provider still use their own colors and type.

Approach:

- **Tasklists is the reference look.** New applications start from it; Notes
  is the first (`apps/notes/specs/notes-spec.md` §9).
- **Extract on real reuse.** The values and styles Notes and Tasklists both
  use moved into `web/styles` when Notes was started, and Tasklists switched
  to them in the same change. Applications import the files and bundle them
  into their own stylesheet. `web/styles` is plain CSS, so server-rendered
  applications can use it without Lit or client-side JavaScript; behaviour
  that is worth sharing goes into `web/ui` later.
- **Migrate the others when they are being changed anyway.** OpenID Provider
  first, since its sign-in page sits between the other applications.
- **No wholesale design-system migration** and no shared component library
  before there are two users of a component.
- **Decided for the shared values:** each color is a `light-dark()` pair,
  so the applications follow the system's dark mode, and text is set in a
  system font stack, with no condensed font (notes-spec §9).
