# Mini Portals

Mini Portals is an A4S service for publishing curated indexes on focused topics. The first mini portal covers Tadao Ando's work. Its editorial reference is Robot Wisdom and the early web tradition of compact, hand-edited link indexes. The Ando index should grow toward a catalog of his work, with links that give readers a reason to explore each project.

## Public portal

- Provide a public index of buildings and projects, with a stable page for each entry.
- Keep pages compact. Include basic catalog details, a short introduction, an image with appropriate reuse rights and attribution where available, and curated links with a sentence explaining why each is worth opening.

## Curation and publishing

- Use the existing A4S OpenID Provider and follow the Bookmarks sign-in and session pattern. Enforce curator access on the server for editorial actions. Use the existing A4S UI library for the inbox.
- Show each proposal with its source URL, a supporting excerpt, the suggested catalog entry, and an editable annotation. The curator can change the target or annotation, approve, or reject. Only approved changes appear publicly.
- Start with one action that adds a link to an existing entry. Keep catalog entries in Markdown with structured metadata. Use a normal text editor for longer copy and Git diffs to review catalog changes. Add targeted authoring actions as repeated needs emerge.
- Keep track of reviewed sources so reruns do not recreate handled proposals. Reuse curator-confirmed aliases when matching later sources to a building.

## Discovery

- **Seeding** is an explicit, bounded run. Search broadly in English and Japanese, group sources about the same work, and propose the initial catalog entries for review.
- **Monitoring** runs on a schedule with a smaller budget. Start with a few targeted queries for `Tadao Ando` and `安藤忠雄`, supplemented by feeds from trusted sources where available. A new essay usually belongs on an existing page. A commission or a correction can be proposed as a catalog change once those review actions are needed.
- Deduplicate results before sending relevant source text to a hosted model. Have it propose a catalog match and a short, source-backed annotation, with uncertainty visible to the curator.
- Start with Brave for search and compare Exa on the same queries. Try GPT-6.2 Sol or Claude Sonnet 5.5 as the default draft model, with GPT-6.2 Astra as a comparison. Judge search by distinct links worth publishing and judge drafts by correct catalog matches, support from the source, and editing time on English and Japanese examples.

## Spending limits

Give each portal a monthly budget, plus separate limits for seeding and scheduled monitoring. Use low-volume defaults and bound requests, retries, and billable model tokens. Before each paid call, reserve its maximum estimated cost against the remaining budget. Pause paid work when the next call would exceed the limit. Show usage and remaining budget to the curator.

## First implementation

Build Mini Portals as an independently deployable app in the A4S monorepo. Start with one public Ando building page and one manually seeded link proposal. Sign in, edit the annotation, approve it, and verify that the link appears on the public page. Add automated discovery once this loop works.

Keep topic-specific settings in the portal configuration, including scope, entry types, languages, sources, and what is worth reviewing. Build the first version around Ando and defer a portal setup UI until the workflow is established.
