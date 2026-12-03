# Shared styles

Plain CSS shared by the A4S applications, the first step of the shared look
in [`ROADMAP.md`](../../ROADMAP.md). It needs no JavaScript, so
server-rendered applications can use it too.

- `tokens.css` — design values as custom properties: type, colors, focus
  rings, shadows, spacing, radii, sizes and motion.
- `base.css` — element defaults and the shared button looks (`.primary`,
  `.danger`, `.icon-button`, `.iconlabel`) in `@layer base`.
- `wordmark.css` and `wordmark-grain.png` — the application name as a
  wordmark.

Applications import the files at the top of their own stylesheet, for
example `@import url("../../../../web/styles/tokens.css");`, and bundle them with
esbuild, so each still serves a single stylesheet. Values only one
application uses stay in that application.
