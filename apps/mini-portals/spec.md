# Mini Portals

Mini Portals is an A4S service for publishing curated indexes on focused topics. The first mini portal covers Tadao Ando's work. Its editorial reference is Robot Wisdom and the early web tradition of compact, hand-edited link indexes. The Ando index should grow toward a catalog of his work, with links that give readers a reason to explore each project.

## Public portal

- Provide a public index of entries with stable URLs. The Ando portal can include buildings, unrealized designs, installations, and other works.
- Render entry pages from a shared template. Show the post and approved resources where present. An entry can consist of a title and curated links.

## Entries and resources

- Store entries, resources, and review state in SQLite. An entry has a stable ID and URL, a title, timestamps, and an optional Markdown post. Put details such as location or project dates in the post when useful. Add structured fields only when an editorial or browsing need calls for them.
- Start with link and image resources. A link has a destination URL and an optional curator annotation. Store image bytes in SQLite along with resource metadata such as media type, source, credit, and reuse rights.
- Give each image a stable internal URL, such as `/media/42`. Posts can use standard Markdown image syntax, such as `![Interior of the Church of the Light](/media/42)`. The public media route serves approved images only. Signed-in curators can preview pending images in the inbox.

## Curation and publishing

- Use the existing A4S OpenID Provider and follow the Bookmarks sign-in and session pattern. Enforce curator access on the server for editorial actions. Use the existing A4S UI library for the inbox.
- Show each proposal with its source URL, a supporting excerpt, the suggested catalog entry, and an editable annotation. The curator can change the target or annotation, approve, or reject. Only approved changes appear publicly.
- Start with one action that adds a link to an existing entry. Approving a link updates its entry's resource list without editing the post. Add targeted authoring actions as repeated needs emerge.
- Keep track of reviewed sources so reruns do not recreate handled proposals. Reuse curator-confirmed aliases when matching later sources to an entry.

## Discovery

- **Seeding** is an explicit, bounded run. Search broadly in English and Japanese, group sources about the same work, and propose the initial catalog entries for review.
- **Monitoring** runs on a schedule with a smaller budget. Start with a few targeted queries for `Tadao Ando` and `安藤忠雄`, supplemented by feeds from trusted sources where available. A new essay usually belongs on an existing page. A commission or a correction can be proposed as a catalog change once those review actions are needed.
- Bound image imports with configurable limits on the number of downloads attempted and total bytes downloaded per source and per run, plus a maximum size per image. Enforce the byte limits while reading the response, stop when the applicable limit is reached, and discard incomplete images. A gallery can remain a link when only a few of its images are worth importing.
- Deduplicate results before sending relevant source text to a hosted model. Have it propose a catalog match and a short, source-backed annotation, with uncertainty visible to the curator.
- Start with Brave for search and compare Exa on the same queries. Trial GLM 5.3 Flash on the Hetzner Inference API, with full GLM 5.3 as a comparison on harder examples. Judge search by distinct links worth publishing and judge drafts by correct catalog matches, support from the source, and editing time on the same English and Japanese examples.

## Reprocessing and corpus review

- Keep source inputs separate from published text. Record the source URL, fetch time, and the text or excerpts used for each generated draft, along with the model and prompt version. Keep enough input to rerun a draft when the source, prompt, or model changes.
- Let the curator rerun a summary, post, or annotation for one entry or a selected batch within the existing spending limits. Show the proposed revision as a diff against the current published text. Apply it only after curator approval so existing copy and hand edits remain in place during review.
- Show counts of published entries, approved resources, and pending proposals. Flag entries without sources, broken links, and summaries whose source has changed so the curator can see what needs attention.

## Spending limits

Give each portal a monthly budget, plus separate limits for seeding and scheduled monitoring. Use low-volume defaults and bound requests, retries, and billable model tokens. Before each paid call, reserve its maximum estimated cost against the remaining budget. Pause paid work when the next call would exceed the limit. Show usage and remaining budget to the curator.

## First implementation

Build Mini Portals as an independently deployable app in the A4S monorepo. Start with one public Ando entry and one manually seeded link proposal. Sign in, edit the annotation, approve it, and verify that the link appears on the public page. Add automated discovery once this loop works.

Keep topic-specific settings in the portal configuration, including scope, languages, sources, and what is worth reviewing. Build the first version around Ando and defer a portal setup UI until the workflow is established.
