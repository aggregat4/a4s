# Notes — Product and Architecture Spec (draft)

Status: draft for review. Sections marked **Decided** reflect explicit
decisions; **Proposed** are recommendations awaiting confirmation; **Open**
lists questions that still need an answer before or during implementation.

## 1. Goals

A personal note app that replaces Obsidian for everyday use:

1. Adding a note is as frictionless as possible and records all metadata that
   can be derived automatically.
2. Finding notes is fast: incremental full-text search with good ranking.
3. Notes can be organized with hierarchical tags.
4. Notes can be browsed by date, newest or oldest first.
5. Notes can be browsed as a tag hierarchy.
6. Every device (desktop, laptop, phone, tablet) holds all notes, works
   offline, and reconciles edits with the other devices at any time.

Non-goals: real-time collaborative editing between people, sharing, plugins,
graph views, backlinks as a feature (wikilinks remain plain text).

## 2. Decisions so far

- **Decided** — Individual notes, not one continuous stream.
- **Decided** — Markdown is the note format.
- **Decided** — CRDTs are the storage and sync model. The primary scenario is
  several devices editing offline and reconciling later, not live
  collaboration.
- **Decided** — The app lives in the a4s monorepo as `apps/notes` and follows
  its conventions (see `AGENTS.md` at the repository root).
- **Decided** — The UI follows the hybrid prototype (concept D, §9).
- **Decided** — Titles and tags live in the note text: the title is the first
  line and tags are inline `#tags`. Both are derived and stored per note, not
  kept as separate fields (§4.1, §5.4).
- **Decided** — Edits to a purged note bring it back into Trash (§4.5).
- **Decided** — One editing surface: styled, always-editable Markdown (§7).
- **Decided** — Sync refreshes by polling (§5.1).
- **Decided** — Obsidian import starts with a verification report (§10).
- **Decided** — The product is called Notes; the app folder is `apps/notes`.

## 3. Prior art to reuse

| Source | What we reuse |
|---|---|
| `go-continuous-notes` (`specs/crdt-spec.md`) | RGA sequence CRDT for text, implemented in Go and TypeScript with shared JSON fixtures and seeded property tests; CodeMirror 6 adapter that maps editor changes to CRDT ops and remote ops back to the editor. |
| `apps/tasklists` (`specs/protocol-spec.md`, `features/feature-backend-sync.md`) | Op-log sync envelope with opaque payloads, `(actor, clock, scope, resourceId)` dedupe, push/pull with server sequence cursors, client outbox, client cursor tracking for compaction, IndexedDB storage, OIDC sign-in with session cookie, dev-user cookie for parallel browser tests, Lit + TypeScript + esbuild client, service worker. |
| `go-continuous-notes/prototypes` | UI concepts, ranking approach (BM25 + prefix matching + recency/open boost), query filter syntax, tag suggestions for triage, Obsidian vault extraction rules. |

The continuous-notes separator spec and fixtures do not apply (no sections
inside notes). The RGA fixtures that do not involve separators move over as
the contract for this app.

## 4. Data model

### 4.1 Note

A note consists of:

- `noteId` — ULID minted by the creating device.
- **Body** — Markdown text held by an RGA document (one per note).
- **Capture metadata** — immutable, recorded once in the `createNote`
  operation (§4.3).
- **Trash state** — a last-writer-wins flag (§4.4).

Everything else is derived from the body and never stored separately
(consistent with the State Ownership rule in the continuous-notes project):

- **Title** — the first non-empty line, with leading `#` heading markers
  removed. A note has no title field. *(Decided)*
- **Tags** — every inline `#tag` or `#tag/sub/path` in the body, outside code
  spans and fenced code blocks, lowercased. A Markdown heading (`# Title`) is
  not a tag because of the space. *(Decided)*
- **Modified time** — the latest wall-clock timestamp among the ops applied
  to the note (§4.6).

Derived values are computed once per change and stored, never re-parsed for
rendering (§5.4).

### 4.2 Tags and hierarchy *(Decided)*

- A tag is a `/`-separated path: `sysadmin/hetzner-servers`.
- A note tagged `a/b/c` is included when browsing `a/b` and `a`. Filtering by
  `#a` matches `a` and every descendant.
- The tag tree is derived from all tags in all non-trashed notes; counts are
  numbers of distinct notes in each subtree.
- Applying a tag from the UI (triage, tag field) is an ordinary text edit: it
  appends ` #tag` to a trailing tag line, creating that line if needed.
  Removing a tag deletes that token from the text. This keeps tags visible and
  portable in plain Markdown and merges through the text CRDT.

### 4.3 Capture metadata *(Proposed)*

Recorded once in the `createNote` operation, never edited:

| Field | Source |
|---|---|
| `createdAt` | Device wall clock, RFC 3339 with UTC offset. |
| `timeZone` | IANA zone from `Intl.DateTimeFormat().resolvedOptions()`. |
| `device` | Per-device label, defaulting to a guess (`phone`, `tablet`, `desktop`) and editable in settings. |
| `source` | `typed`, `share` (OS share target / PWA share), `import`. |
| `context` | Where capture was started: `all`, `inbox`, `tag:<path>`, `search`. |
| `location` | Coarse location, only when enabled in settings. Off by default. |

Imported notes set `source: import` and take `createdAt` from the source
(§10).

### 4.4 Notebook registry

A per-user registry CRDT tracks which notes exist and holds every piece of
note state that is not text. It syncs in the same op stream as note bodies
(`scope: "registry"`, §5.1), so a device that receives a note's ops also
receives its existence, capture metadata and trash state.

Registry state per note:

| Field | Type | Merge rule |
|---|---|---|
| `noteId` | ULID | Set membership; add-only (removal only by purge). |
| capture metadata (§4.3) | immutable record | Written once by `createNote`; duplicates ignored. |
| `trashed` | boolean | Last-writer-wins register by `(lamport, actorId)`. |

Operations:

- `createNote { noteId, metadata }` — adds the note. Idempotent by `noteId`.
- `setTrashed { noteId, trashed }` — sets the trash register. Trashed notes are
  hidden from all views except Trash. Edits to a trashed note still merge; the
  note stays in Trash.
- `purgeNote { noteId }` — permanent deletion, offered only from Trash (§4.6).

There is no manual ordering. Notes are always shown in an order computed from
data: creation time (from the registry), modification time (§5.4) or search
relevance. If manual ordering or pinning is wanted later, it becomes another
last-writer-wins field in the registry, not part of the text.

The registry is small (a few hundred bytes per note) and is kept fully in
memory on every device.

### 4.5 Purged notes *(Decided)*

Purging removes a note's body state and ops everywhere. A device that was
offline may still hold the note and send edits to it afterwards. Those edits
must not be lost: **the note comes back, in Trash.**

- The server keeps a tombstone `(noteId, purgedAtServerSeq)` for purged notes.
- When a push contains ops for a purged note, the server stores nothing for
  that note and answers with `restoreRequired: [noteId]`.
- The device that sent them still has the note's full RGA state. It pushes a
  `restoreNote { noteId, metadata, state }` op carrying the original capture
  metadata and the full RGA state, followed by `setTrashed { trashed: true }`.
- The server clears the tombstone and stores the restore op; other devices
  apply it like any other op and the note appears in their Trash.
- A device that receives a `purgeNote` while it has unacknowledged edits for
  that note keeps its state until the push result tells it whether a restore
  is required.

### 4.6 Operations and clocks

- Body edits are RGA `insert` and `delete` ops as defined in the RGA spec,
  routed by `noteId`.
- Registry ops (`createNote`, `setTrashed`, `purgeNote`, `restoreNote`) use
  the same envelope with `scope: "registry"`.
- Every op envelope also carries `wallTime` (device clock, informational only;
  never used for merge order) so modified times and history can be shown.
- Each device has a stable `actorId` (persisted in `localStorage`, as in
  tasklists).

## 5. Sync architecture

### 5.1 Envelope and transport *(Decided: polling)*

Adopt the tasklists protocol shape:

```json
{
  "scope": "registry | note",
  "resourceId": "registry | <noteId>",
  "actor": "device-7f9a",
  "clock": 4217,
  "wallTime": "2026-11-25T09:14:03+01:00",
  "payload": { },
  "serverSeq": 100
}
```

- `POST /sync/push`, `GET /sync/pull?since=…`, `GET /sync/bootstrap` with the
  same semantics as tasklists: dedupe on `(actor, clock, scope, resourceId)`,
  server-assigned `serverSeq`, per-client cursors for safe compaction, dataset
  generation key for import/reset.
- The push response may contain `restoreRequired: [noteId]` (§4.5).
- Live refresh: pull on a fixed interval while the app is visible, and
  immediately on `online`, `visibilitychange` and after a local push.
  Polling matches tasklists and is robust for single-user volumes; WebSocket
  push can be added later without changing the envelope.
- One op stream per user covers all notes, so a device catches up with a
  single pull instead of one request per note.

### 5.2 Server understands the CRDT *(Proposed)*

Unlike tasklists, the server links the Go RGA implementation:

- It builds per-note snapshots so a new device bootstraps from snapshots plus
  recent ops instead of replaying the whole history.
- It can produce a Markdown export and server-side backups without a client.
- It can offer server-side search (SQLite FTS5) later if needed.

Payloads are still validated only for shape; merge correctness lives in the
shared CRDT implementations, which both pass the same fixtures.

### 5.3 Client storage *(Proposed)*

IndexedDB stores:

- `notes` — materialized view per note: `noteId`, `text`, derived `title` and
  `tags`, capture metadata, `modifiedAt`, `trashed`, `revision`,
  `derivationVersion`. Lists, search and the tag tree read only this store
  (§5.4).
- `registry` — the registry CRDT state (§4.4).
- `searchIndex` — the serialized search index with the revisions it covers
  (§5.4).
- `crdt` — serialized RGA state per note, loaded lazily when a note is opened
  or when remote ops for it arrive. An RGA element per code point is
  expensive in memory, so states are not all loaded at startup.
- `outbox` — unacknowledged local ops.
- `meta` — actor id, sync cursor, dataset generation key.

Remote ops update the `crdt` and `notes` stores in one transaction, then emit
UI updates (state populated before UI events, per a4s invariants).
`navigator.storage.persist()` is requested on first run.

### 5.4 Derived data at runtime *(Proposed)*

Titles, tags and modification times are derived from the note text, but notes
are **never re-parsed to render the UI**. Each derivation runs once per note
change, and the results are stored.

**Derivation** is a pure, deterministic function of one note:

```
derive(text) -> { title, tags, wordCount, links? }
```

It carries a version number. Same text and same version give the same result
on every device and on the server, so derived data never needs to be synced:
each replica computes it locally.

**When derivation runs:**

| Event | Work |
|---|---|
| Local typing | Re-derive the edited note, debounced (~300 ms). One note, microseconds to milliseconds. |
| Remote ops arrive | Group ops by note; for each affected note, load its RGA state, apply its ops, read the new text once, derive, and write the `crdt` and `notes` rows in one IndexedDB transaction. |
| App start | Nothing is parsed. The UI reads the stored `notes` rows. |
| Derivation version changes | Every row with an older version is re-derived once in the background, in a worker. |
| New device bootstrap | Each note's text is derived once as its snapshot is loaded. |

**What the UI reads** is the in-memory set of `notes` rows (§5.3), loaded
from IndexedDB at start-up:

- **Date list:** sorted by `createdAt` from the registry. No index needed:
  sorting 10,000 rows takes a few milliseconds.
- **Tag tree:** a map from tag path to note ids, built from the stored `tags`
  arrays at start-up (one pass over the rows, no text parsing) and updated
  incrementally when a note's derived tags change.
- **Modified time:** stored on the row, set to the maximum op `wallTime`
  applied to the note.
- **Full-text search:** an inverted index (§6) updated per changed note by
  removing the note's old postings and adding its new ones.

**Start-up cost for search.** Building the inverted index means tokenizing all
note text once. For the current vault (~400 KB) that is a few milliseconds.
At the 10,000-note target it may be several hundred milliseconds on a phone,
so the index is built in a worker while the date list is already usable, and
its serialized form is stored in IndexedDB together with the derivation
version and a per-note revision, so later starts load it instead of
rebuilding. Only notes whose revision changed since the index was saved are
re-indexed.

The `notes` rows and the search index are caches: they can always be rebuilt
from the registry and the RGA states, and they are never synced or written
back into note text.

### 5.5 Size considerations

The current Obsidian vault is about 400 notes with a median of ~330 bytes and
a maximum of ~77 KB. Tombstones are never compacted inside a note's RGA; that
is acceptable at these sizes. The design target is 10,000 notes.

## 6. Search *(Proposed)*

- Client-side index built from the `notes` store at startup and updated
  incrementally on every change, off the main thread in a worker if needed.
- Ranking: BM25 over title (weight 3), tags (2) and body (1); the last query
  term matches as a prefix; boosts for recently modified and recently opened
  notes.
- All query terms must match (AND).
- Inline filters: `#tag` (includes descendants), `after:YYYY[-MM[-DD]]`,
  `before:…`, `is:untagged`, `is:trashed`.
- Highlighted matches in titles, snippets and the open note.
- Performance target: results update within one frame (≤16 ms) per keystroke
  at 10,000 notes on a mid-range phone. The prototype measures under 1 ms for
  400 notes on a desktop.

## 7. Editor *(Decided)*

- CodeMirror 6 with Markdown language support, bound to the note's RGA
  through an adapter derived from the continuous-notes one (without separator
  handling).
- Viewing and editing are one surface, as in continuous-notes: the note is
  always editable Markdown, styled so it reads well (headings sized, emphasis
  and code styled, list and quote indentation, links coloured). There is no
  separate rendered reading view and no edit mode.
- Markdown syntax characters stay in the text and are de-emphasized rather
  than hidden, so what is stored is always what is shown.
- Links are opened with a modifier-click on desktop and through a visible
  link control on touch devices (no hover-only affordances).
- Undo and redo are per note and text-level (CodeMirror history), as in
  continuous-notes.

## 8. Capture

- Opening capture focuses an empty editor immediately: `n` on desktop, the ＋
  button on phones, and a PWA shortcut / share target.
- The capture sheet shows the metadata it will record (§4.3) and the tags
  found in the text so far. Notes without tags go to the Inbox.
- If capture starts while a tag is selected, that tag is offered as a
  one-click suggestion, not applied automatically.
- A draft survives closing the sheet and app restarts (stored in IndexedDB).

## 9. UI (hybrid concept D)

Reference prototype: `go-continuous-notes/prototypes/d-hybrid.html`.

- **Top bar:** search box (`/`), New note button (`n`).
- **Sidebar:** Inbox (untagged notes, with count), All notes, tag tree with
  counts, Trash.
- **List:** with an empty search, notes grouped by month and day, newest or
  oldest first; with a search, ranked by relevance (order can be switched).
- **Note pane:** the editor fills the top of the pane; its first line is the
  title. There is no Edit button. Below the text, a footer holds the tags as
  removable chips with an add field, the capture metadata, and **Move to
  Trash…**, which asks for confirmation inline before acting.
- **Inbox triage:** when the Inbox is selected, the note pane shows suggested
  tags (from similar notes) above the note; keys `1`–`5` apply a suggestion,
  `t` types a tag, `s` skips; tagging moves to the next note.
- **Phone:** one pane at a time and a bottom bar with Notes, Tags, Inbox (with
  count) and a prominent ＋. Capture opens full screen.
- **Narrow layouts** (phone, and desktop windows too narrow for three panes):
  opening the Inbox goes straight into sorting its oldest note, as on wide
  screens; the triage header has a "← List" control to see the whole Inbox.
- Search always covers all notes when started from the Inbox; inside a tag it
  is limited to that tag, with a "Search all notes" action when nothing
  matches.
- a4s UI rules apply: semantic HTML, CSS custom properties and nesting, no
  inline styles, no hover-only controls, no toast notifications.

### Visual style *(Decided)*

- Notes uses the Tasklists look and feel: its colors, type scale, spacing,
  outlined buttons that invert on hover, solid dark primary actions, bold
  inline tags, and the wordmark treatment. Collections in the sidebar (Inbox,
  All notes) are cards like Tasklists lists; notes in the list are cards like
  tasks.
- Tags are drawn with a dashed border or underline everywhere (in the text,
  on the note, as suggestions), which sets them apart from buttons. Suggested
  tags in Inbox triage are white with a dashed border.
- Inbox triage puts its controls (tag field, Tag & next, Skip) on the first
  row so they never move; the suggestions wrap below them.
- The values Notes and Tasklists share move into `web/styles` when Notes is
  built, with Tasklists switching to them in the same change, following the
  monorepo plan (extract on the first real reuse, no wholesale design-system
  migration).
- Reference: `go-continuous-notes/prototypes/d-hybrid.html` with
  `theme-tasklists.css`.

### Future experiments

- **Condensed font for the tag tree.** Inter renders wide, so deep tag paths
  make the sidebar wide. Try a condensed variant for the sidebar (or the
  whole UI) and compare widths with the real tag tree.
- **Dark mode.** Tasklists has none; decide whether to add it to the shared
  values when they are extracted.

## 10. Import and export *(Proposed)*

### Obsidian import

- Walks a vault and creates one note per Markdown file, through the same
  operation pipeline as typed notes (so imported notes sync like any other).
- `createdAt`: front-matter `date`, else a date in the file name
  (`YYYY-MM-DD` or `YYYYMMDD` prefix), else file birth time, else mtime.
- Folder path becomes a hierarchical tag (`Sysadmin/Hetzner Servers` →
  `#sysadmin/hetzner-servers`), appended as a tag line. Notes in an inbox
  folder (configurable, default `_INBOX`) get no tag.
- Front-matter `title` becomes the first line if the body does not start with
  it. Other front-matter fields are handled as chosen in the pre-import
  report.
- Wikilinks stay as text. Attachments: see §11.
- Folders can be excluded (e.g. private ones) at import time.

### Pre-import verification *(Decided)*

Before anything is written, the importer scans the vault and shows a report;
the import runs only after the user confirms the choices in it.

The report lists:

- **Files:** number of Markdown files per folder, the tag each folder will
  become, and which folders are excluded or treated as the inbox.
- **Front-matter fields:** every key found, with the number of notes using it
  and a few example values. Keys that only look like front matter (for
  example a line `https://…` or `Physics:` in a malformed block) are flagged
  as suspicious.
- **Creation dates:** how many notes get their date from front matter, from
  the file name, from the file's birth time, or fall back to its modification
  time.
- **Other content:** counts of wikilinks, embedded images and attachments that
  cannot be resolved, empty notes, and notes above a size threshold.

For each front-matter key the user picks what happens:

| Choice | Effect |
|---|---|
| Use as creation date | Parsed into `createdAt` (default for `date`, `created`). |
| Use as title | Becomes the first line (default for `title`). |
| Use as tags | Values become inline `#tags` (default for `tags`). |
| Keep as text | Written at the top of the note as a plain `key: value` line. |
| Drop | Not imported (default for all other keys). |

The report is also available as a dry run (`--dry-run` on the command line,
or before confirming in the UI) so a vault can be checked without importing.

### Export

- A zip of Markdown files, one per note, with YAML front matter (`created`,
  `timeZone`, `device`, `tags`) so the export opens in Obsidian or any
  Markdown tool. Available from the client and from the server.

## 11. Attachments *(Proposed, after the first version)*

- Immutable, content-addressed blobs (SHA-256), uploaded and downloaded
  separately from ops; no CRDT needed.
- Referenced from Markdown as `![alt](attachments/<sha256>.<ext>)`.
- Cached on each device for offline viewing (Cache API or IndexedDB).
- Required for a complete Obsidian import: the vault contains pasted images.

## 12. Authentication and server

- Sign-in through the a4s OpenID Provider (`apps/idp`) using `pkg/auth/oidc`,
  backend-handled Authorization Code flow, encrypted session cookie, all data
  partitioned by the OIDC `sub` — as in tasklists.
- `net/http` with `ServeMux` patterns, `http.CrossOriginProtection`, SQLite
  storage with `pkg/migrations`.
- Dev-mode user cookie so each browser test runs as its own user in parallel.

## 13. Testing

- RGA: shared fixtures and seeded property tests in Go and TypeScript, as in
  continuous-notes; fixtures are the contract and are never edited to make an
  implementation pass.
- Registry CRDT: unit and property tests for create, trash/untrash races and
  idempotence.
- Server: Go tests for push/pull/bootstrap, dedupe, cursors, snapshots,
  user partitioning, cross-origin rejection.
- Client: unit tests (`node:test`) for derivation (title, tags), search
  ranking and filters, storage.
- Browser (Playwright): capture, search, tag browsing, triage, and multi-device
  offline scenarios — two devices editing the same note offline, then
  reconnecting and converging.
- Bug fixes start with a reproducing end-to-end test.

## 14. Milestones *(Decided)*

1. **Walking skeleton, usable daily:** registry and RGA CRDTs, IndexedDB,
   sync, sign-in, capture, list by date, search, inline tags, editor,
   deployment. Used alongside Obsidian.
2. **Migration:** Obsidian import, attachments, export.
3. **Organization:** tag tree, Inbox triage with suggestions, Trash.
4. **Polish:** PWA share target and shortcuts, mid-width layout, history view
   from op wall times.

## 15. Open questions

None at the moment.
