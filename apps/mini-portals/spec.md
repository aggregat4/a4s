# Mini Portals

A mini portal is a small, hand-curated index of links on one topic, in the
spirit of Robot Wisdom and the early web. Software finds and drafts; a curator
decides what gets published.

The first portal covers the work of Tadao Ando. It should grow into a catalog
of his buildings, unrealized designs and installations, each with links worth
following.

## Shape of the app

- One independently deployable Go app under `apps/mini-portals`.
- One instance serves one portal. Each instance has its own config file,
  SQLite database, curators and budget. More portals means more instances of
  the same binary.
- The config holds everything topic-specific: title, scope, languages,
  search queries, trusted feeds, what is worth reviewing, limits and prices.
  There is no setup UI.
- Pages are rendered on the server with Go templates and follow the A4S UI
  rules.

## Styling

- The curator UI is a tool and uses the Tasklists look, like other A4S apps.
- The public pages are for reading, and each portal styles them in its own
  way, in the manner of CSS Zen Garden:
  - The public HTML is the same for every portal and cannot be changed per
    portal. It is semantic and stable, with a small, documented set of class
    names. Every feature works under every theme.
  - A base stylesheet provides layout, readable type for posts, and
    accessibility. It is driven by custom properties: colors, fonts, type
    scale, spacing, line length.
  - A theme is CSS only: it sets those properties and can add its own rules.
    No JavaScript, and fonts are served by the portal itself.
  - The binary includes a plain default theme. The config can point to a
    theme folder (CSS, fonts, images), so a theme changes without a release.
- Start with the base stylesheet and an Ando theme written against the
  fixed HTML. Write down what themes may rely on once a second portal needs
  it.

## Data

- **Entry**: a work in the catalog. It has a numeric ID, a slug, a title,
  a type (building, unrealized design, installation, …), a year, aliases in
  any language, an optional Markdown post, and timestamps.
- **Resource**: something published on an entry. It is a link or an image.
  - A link has a URL, a title, an optional annotation, and an optional
    archive URL.
  - An image has its bytes, media type, a description for those who cannot
    see it, source URL, credit, and a licence status: `open`,
    `permission`, `unknown` or `restricted`.
- **Proposal**: a suggested change waiting for review. It records its source
  URL, the excerpt that supports it, the suggested change, and how it was
  made (fetch time, model, prompt version). Approving a proposal applies the
  change. Rejected proposals stay on record.
- **Source**: every URL that was reviewed, so reruns do not propose it again.

## Public pages

- `/` lists entries grouped by year, each with a thumbnail of its first
  published image.
- `/works/{id}/{slug}` shows an entry: its post, then its links and images.
  An outdated slug redirects to the current one.
- `/recent` lists the latest approved changes, newest first, and `/feed.xml`
  offers them as an Atom feed.
- `/media/{id}` serves an image. Only published images are served, with
  long-lived cache headers.
- Markdown is rendered without raw HTML and sanitized.
- A link that is found to be dead points to its archived copy.

## Curating

- Curators sign in with the A4S OpenID Provider, using `pkg/auth` as
  Bookmarks does. The config lists the curators' OpenID subjects. The server
  checks this on every editorial action. Public pages need no sign-in.
- The inbox shows each proposal with its source, excerpt, suggested entry
  and an editable annotation. The curator can change the target entry and
  the annotation, then approve or reject.
- When the curator changes the target entry, offer to save the matched name
  as an alias of that entry, to help match later sources.
- Proposal types:
  - add a link to an entry
  - add an image to an entry
  - create an entry
  - change an entry's post, shown as a diff against the current text
- The curator can also do these directly: create and edit entries, write
  posts, edit, reorder and remove resources, and upload images.
- Images with licence status `unknown` or `restricted` stay private after
  approval. The curator can publish one explicitly; its credit is then
  shown. Curators can always see every image.

## Finding sources

- **Submit a URL**: the curator pastes a URL, or uses a bookmarklet. The app
  fetches it, drafts the entry match and annotation, and puts a proposal in
  the inbox.
- **Seeding**: build the initial catalog from Wikidata and Wikipedia's lists
  of the architect's works. This gives titles, aliases in English and
  Japanese, years and types. Seeding creates "create entry" proposals.
- **Monitoring**: a scheduled job runs the configured search queries (for
  Ando: `Tadao Ando`, `安藤忠雄`) and reads trusted feeds. New sources become
  proposals.
- **Finding sources for an entry**: an entry's curator page has a "Find
  sources" action. It searches for the entry's title and aliases and puts
  the results through drafting, so that a thin entry can be filled without
  waiting for monitoring.
- **Drafting**: drop known and duplicate sources first. Then send the
  relevant text to a model, which picks an entry from the catalog and writes
  a short annotation backed by the source. Its uncertainty is shown in the
  inbox. When the source is on topic but no entry fits, the model proposes
  a new entry instead (title, year, type), with the source as its first
  link.
- **Providers**: search sits behind an interface. Start with Brave and
  compare Exa on the same queries. Models come from Mistral's EU endpoint.
  Start with DeepSeek V4.1 Flash for every task, in the newest build Mistral
  offers, and compare GLM 5.4 on hard cases. The config holds the exact
  model ID per task. Comparing providers and models is a separate
  experiment, not part of this spec.
- **Fetching**: respect robots.txt, send a clear user agent, use timeouts,
  rate-limit per host, and detect page encodings (Japanese sites often use
  Shift_JIS or EUC-JP).
- **Images**: limit the number of downloads and total bytes per source and
  per run, plus a maximum size per image. Enforce the limits while reading,
  and discard incomplete images. A gallery can stay a link when only a few
  of its images are worth importing.

## Corpus health

- Show counts of published entries, published resources and pending
  proposals.
- A scheduled job checks links. A link that has died points to its archived
  copy and is flagged.
- Flag entries without links, and entries whose sources changed after their
  annotation or post was drafted.
- The curator can redraft an annotation or post for one entry or a selection
  of entries. Each redraft is a proposal shown as a diff; nothing changes
  until it is approved.

## Spending limits

- Each portal has a monthly budget, with separate limits for seeding and
  monitoring. Defaults are low.
- The config has prices for search queries and model tokens.
- Monitoring and "Find sources" spend within the monitoring limit: their
  searches, and drafting the pages they found. A page they found that
  drafting judges to be off topic is left out of the inbox.
- Before each paid call, reserve its maximum cost. Afterwards, replace the
  reservation with the real cost. Reservations left behind by a crash are
  released on startup.
- When the next call would go over a limit, paid work pauses until the next
  month or until the limit is raised.
- Requests, retries and model tokens per call are bounded.
- The curator sees usage and the remaining budget.
- As a backstop, every provider account also has its own hard limit: a
  monthly limit on Brave and a spending limit on the Mistral API key.

## Phases

1. **Manual loop**: one Ando entry and one link proposal added by hand. Sign
   in, edit the annotation, approve, and see the link on the public page.
   Also direct editing of entries and resources, `/recent` and the feed,
   the base stylesheet and a first Ando theme.
2. **Submit a URL**: fetching, drafting, provenance, spending limits.
3. **Seeding** from Wikidata and Wikipedia, with "create entry" proposals
   and aliases. Drafting proposes new entries for sources no entry fits.
4. **Monitoring** with search and feeds, and "Find sources" for an entry.
5. **Images**: import, upload, licence status.
6. **Corpus health and redrafting.**

From the first commit: a `CHANGELOG.md`, a Taskfile hooked into the root
tasks, and deployment on dendriform as a systemd service like the other A4S
apps, with backups of the database.
