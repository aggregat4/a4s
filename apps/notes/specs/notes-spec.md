# Notes — Product and Architecture Spec

Status: agreed design, ready for implementation. Sections marked **Decided**
reflect explicit decisions; **Planned** marks agreed work for a later
milestone. Open questions are listed in §16.

## 1. Goals

A personal note app that replaces Obsidian for everyday use:

1. Adding a note is as frictionless as possible and records all metadata that
   can be derived automatically.
2. Finding notes is fast: incremental full-text search with good ranking.
3. Notes can be organized with hierarchical tags.
4. Notes can be browsed by date, newest or oldest first.
5. Notes can be browsed as a tag hierarchy.
6. Every device (desktop, laptop, phone, tablet) holds all notes, works
   offline, and reconciles edits with the other devices at any time. This
   includes iPhone and iPad, as a web app installed to the Home Screen (§5.7).
7. Text, links and photos shared from other apps become notes (§8).

Non-goals: real-time collaborative editing between people, sharing notes
with other people, plugins, graph views, links between notes (wikilinks
remain plain text), end-to-end encryption (§13), a version history view
(the data for it is kept, §5.1).

## 2. Decisions

- Individual notes, not one continuous stream.
- Markdown is the note format.
- CRDTs are the storage and sync model. The primary scenario is several
  devices editing offline and reconciling later, not live collaboration.
- The app lives in the a4s monorepo as `apps/notes` and follows its
  conventions (see `AGENTS.md` at the repository root). The product is called
  Notes.
- The UI follows the hybrid prototype in `apps/notes/prototype/` (§9).
- Titles and tags live in the note text: the title is the first line and tags
  are inline `#tags`. Both are derived and stored per note, not kept as
  separate fields (§4.1, §5.4).
- Every browser tab is its own sync client with its own actor id (§4.6).
- The server keeps the full operation log; there is no compaction (§5.1).
- Edits to a purged note bring it back into Trash (§4.5).
- A note's date can be corrected; the captured creation time stays as
  recorded (§4.4).
- Notes can be filed without a tag, which takes them out of the Inbox (§4.4).
- One editing surface: styled, always-editable Markdown (§7).
- Sync refreshes by polling (§5.1).
- Notes is an installable web app (PWA) on every platform, with iOS and
  iPadOS Safari as a primary target; there is no native app for now (§5.7).
- Sharing into Notes uses the web share target where the browser supports
  it, and an iOS Shortcut that posts to the server on iOS and iPadOS (§8).
- No end-to-end encryption for now (§13).
- Obsidian import starts with a verification report (§10).
- Notes uses the Tasklists look and feel, as the first step towards a shared
  a4s look (§9, `ROADMAP.md`).

## 3. Prior art to reuse

| Source | What we reuse |
|---|---|
| `go-continuous-notes` (`specs/crdt-spec.md`) | RGA sequence CRDT for text, implemented in Go and TypeScript with shared JSON fixtures and seeded property tests; CodeMirror 6 adapter that maps editor changes to CRDT ops and remote ops back to the editor. |
| `apps/tasklists` (`specs/protocol-spec.md`, `features/feature-backend-sync.md`) | Op-log sync envelope with opaque payloads, `(actor, clock, scope, resourceId)` dedupe, push/pull with server sequence cursors, client outbox, IndexedDB storage, OIDC sign-in with session cookie, dev-user cookie for parallel browser tests, Lit + TypeScript + esbuild client, service worker, sync status indicator. |
| `apps/notes/prototype` | Layout and interactions, search ranking (BM25 + prefix matching + recency/open boost), query filter syntax, tag suggestions for triage, Obsidian vault extraction rules. Earlier exploration (concepts A–C) stays in `go-continuous-notes/prototypes` and is superseded. |

The continuous-notes separator spec and fixtures do not apply (no sections
inside notes). The RGA fixtures that do not involve separators move over as
the contract for this app.

## 4. Data model

### 4.1 Note

A note consists of:

- `noteId` — ULID minted by the creating client.
- **Body** — Markdown text held by an RGA document (one per note).
- **Registry state** — capture metadata, note date, filed flag and trash
  state (§4.4).

The note text is the canonical content. Everything derived from it is computed
locally and never written back into the text or stored as a separate synced
field:

- **Title** — the first non-empty line, with leading `#` heading markers
  removed. A note has no title field.
- **Tags** — every inline tag in the body (§4.2).
- **Modified time** — the latest op time applied to the note (§4.6).

Derived values are computed once per change and stored locally, never
re-parsed for rendering (§5.4).

### 4.2 Tags and hierarchy *(Decided)*

**Syntax.** A tag is a `#` at the start of a line or after whitespace,
followed by a letter in any script, then any number of letters, digits, `-`,
`_` or `/`. Tags are compared lowercased; a trailing `/` is ignored.

- `#house/garden`, `#größe`, `#travel/2026` are tags.
- `# Title` is a heading (space after `#`), not a tag.
- Text in code spans and fenced code blocks is never scanned.
- Hex colour codes are not tags: 3, 6 or 8 hex digits containing at least one
  digit (`#F0C674`, `#3d3`). `#fff` and `#add` remain tags; the import report
  lists every detected tag so false ones can be fixed before importing.
- `#` inside a word or URL (`https://example.org/#top`) is not a tag.

**Hierarchy.** A tag is a `/`-separated path. A note tagged `a/b/c` is
included when browsing `a/b` and `a`; filtering by `#a` matches `a` and every
descendant. The tag tree is derived from all tags in all non-trashed notes;
counts are numbers of distinct notes in each subtree.

**Tag line.** A *tag line* is a line that contains only tags and whitespace.
Applying a tag from the UI (triage, tag field) appends ` #tag` to the last
line of the note if it is a tag line, or adds a new tag line at the end
otherwise. Removing a tag from the UI deletes every occurrence of that tag
token in the text. Both are ordinary text edits and merge through the text
CRDT. Two devices that both add a tag line offline end up with two tag lines,
which is harmless.

**Renaming and moving tags** *(Planned, milestone 4)*. Renaming `a/b` to
`c/d` rewrites the token in every note that carries `a/b` or a descendant, as
one batch of ordinary text edits per note. The UI shows how many notes change
before applying.

### 4.3 Capture metadata *(Decided)*

Recorded once in the `createNote` operation, never edited:

| Field | Source |
|---|---|
| `createdAt` | Client wall clock, RFC 3339 with UTC offset. |
| `timeZone` | IANA zone from `Intl.DateTimeFormat().resolvedOptions()`. |
| `device` | Per-device label, defaulting to a guess (`phone`, `tablet`, `desktop`) and editable in settings. |
| `source` | `typed`, `share` (web share target or iOS Shortcut, §8), `import`. |
| `context` | Where capture was started: `all`, `inbox`, `tag:<path>`, `search`, `share`. |
| `location` | Coarse location, only when enabled in settings. Off by default. |

Imported notes set `source: import` and take `createdAt` from the source
(§10).

### 4.4 Notebook registry

A per-user registry CRDT tracks which notes exist and holds every piece of
note state that is not text. It syncs in the same op stream as note bodies
(`scope: "registry"`, §5.1), so a client that receives a note's ops also
receives its existence and state.

Registry state per note:

| Field | Type | Merge rule |
|---|---|---|
| `noteId` | ULID | Set membership; add-only (removal only by purge). |
| capture metadata (§4.3) | immutable record | Written once by `createNote`; duplicates ignored. |
| `noteDate` | RFC 3339 timestamp, or unset | Last-writer-wins register. Unset means `createdAt`. |
| `filed` | boolean | Last-writer-wins register. |
| `trashed` | boolean | Last-writer-wins register. |

Last-writer-wins registers order writes by `(lamport, actorId)`.

Operations:

- `createNote { noteId, metadata }` — adds the note. Idempotent by `noteId`.
- `setNoteDate { noteId, date }` — corrects the date the note is listed under,
  for example an imported note whose source date was wrong, or a journal entry
  written a few days later. `createdAt` keeps the actual capture time.
- `setFiled { noteId, filed }` — marks the note as sorted without a tag.
- `setTrashed { noteId, trashed }` — trashed notes are hidden from all views
  except Trash. Edits to a trashed note still merge; the note stays in Trash.
- `purgeNote { noteId }` — permanent deletion, offered only from Trash (§4.5).
- `restoreNote { noteId, metadata, state }` — see §4.5.

**Inbox** = notes that have no tag, are not filed, and are not trashed.

**Ordering.** There is no manual ordering. Lists are ordered by note date
(`noteDate`, else `createdAt`), by modified time, or by search relevance. If
manual ordering or pinning is wanted later, it becomes another
last-writer-wins field in the registry, not part of the text.

The registry is small (a few hundred bytes per note) and is kept fully in
memory.

### 4.5 Purged notes *(Decided)*

Purging removes a note's body state everywhere and drops it from the
registry. A client that was offline may still hold the note and send edits to
it afterwards. Those edits must not be lost: **the note comes back, in
Trash.**

- The server keeps a tombstone `(noteId, purgedAtServerSeq)` for purged notes.
- When a push contains ops for a purged note, the server stores nothing for
  that note and answers with `restoreRequired: [noteId]`.
- The client that sent them still has the note's full RGA state. It pushes a
  `restoreNote { noteId, metadata, state }` op carrying the original capture
  metadata and the full RGA state, followed by `setTrashed { trashed: true }`.
- The server clears the tombstone and stores the restore op; other clients
  apply it like any other op and the note appears in their Trash.
- A client that receives a `purgeNote` while it has unacknowledged edits for
  that note keeps its state until the push result tells it whether a restore
  is required.

Because the server keeps the full op log (§5.1), purging is the only
operation that removes ops from it.

### 4.6 Clients, operations and clocks *(Decided)*

**Every app session is its own client.** Each browser tab, and each launch of
the app, mints a fresh actor id when it starts. The actor id is held in
memory only and never reused or persisted for minting new ops. This
guarantees that two writers never share an actor id: two open tabs, or a
device whose IndexedDB was cleared, can never produce colliding op ids that
the server would discard as duplicates. Ops already in the outbox keep the
actor id and clock they were created with and are pushed unchanged after a
reload.

**Actor ids are short:** 12 random base62 characters (about 71 bits). Even
100,000 sessions over the lifetime of the data have a collision probability
of about 1 in 10¹¹.

**What a new actor per session costs.** Every launch adds an actor id, so a
user accumulates thousands over the years. Only these places depend on the
number of actors, and each is kept small:

| Where | Growth | How it stays small |
|---|---|---|
| RGA element ids | Each element (one per code point) names the actor that inserted it. | Saved note states keep an actor table and elements refer to it by index (§5.3), so the actor string is stored once per note, not once per character. |
| RGA per-actor counters | The RGA keeps the highest sequence number per actor; one entry per session that edited the note. | Not stored. A fresh actor always starts at sequence 1, so the counters are not needed to continue numbering after a reload. Saved states omit them; they can be computed from the elements if ever needed. |
| Registry registers | Each last-writer-wins register stores the actor of its last write. | Constant: one actor per register. |
| Server dedupe index | One entry per op. | Independent of the number of actors. |
| Server client cursors | One row per session. | Diagnostics only; rows unseen for 90 days are dropped (§5.1). |

Merge order uses per-document Lamport values, not per-actor data, and the
server's work per sync grows with the number of ops, not of actors. Sessions
that only read a note add nothing to it.

If measurements ever show actor growth to matter, the bounded alternative is
a small pool of actor slots per device, stored in IndexedDB and claimed by a
tab with a Web Lock, with each slot's counters saved in the same transaction
as its ops. It is not planned.

- Body edits are RGA `insert` and `delete` ops as defined in the RGA spec,
  routed by `noteId`. The envelope `clock` is the op's Lamport value in that
  note's RGA document.
- Registry ops (`createNote`, `setNoteDate`, `setFiled`, `setTrashed`,
  `purgeNote`, `restoreNote`) use the same envelope with `scope: "registry"`;
  `clock` is the registry's Lamport value.
- Every op envelope also carries `wallTime` (client clock, informational only,
  never used for merge order). The server records its own receive time for
  every op.
- **Modified time** is the latest `wallTime` among a note's ops, where each
  `wallTime` is clamped to the server receive time once that is known. A
  client with a wrong clock therefore cannot pin a note to the top of the
  list indefinitely.

## 5. Sync architecture

### 5.1 Envelope and transport *(Decided)*

Adopt the tasklists protocol shape:

```json
{
  "scope": "registry | note",
  "resourceId": "registry | <noteId>",
  "actor": "actor-7f9a",
  "clock": 4217,
  "wallTime": "2026-11-25T09:14:03+01:00",
  "payload": { },
  "serverSeq": 100,
  "receivedAt": "2026-11-25T09:14:05Z"
}
```

- `POST /sync/push`, `GET /sync/pull?since=…`, `GET /sync/bootstrap` with the
  same semantics as tasklists: dedupe on `(actor, clock, scope, resourceId)`
  and server-assigned `serverSeq`. `serverSeq` and `receivedAt` are set by the
  server.
- The push response may contain `restoreRequired: [noteId]` (§4.5).
- **Polling.** Pull on a fixed interval while the app is visible, and
  immediately on `online`, `visibilitychange` and after a local push. Polling
  matches tasklists and is robust for single-user volumes.
- One op stream per user covers all notes, so a client catches up with a
  single pull instead of one request per note.
- **The op log is kept in full.** Unlike tasklists, the server does not
  compact ops away after snapshots. Snapshots (§5.2) only speed up bootstrap.
  The log keeps the option of a version history later and is the basis for
  recovering from a bad merge or an accidental change. Purging a note is the
  only removal (§4.5).
- **Client cursors.** The server records the last `serverSeq` each client has
  seen, for diagnostics only. With one client per session, cursors for
  sessions that have not been seen for 90 days are dropped.

### 5.2 Server understands the CRDT *(Decided)*

Unlike tasklists, the server links the Go RGA implementation and the Go
derivation (§5.4):

- It builds per-note snapshots so a new client bootstraps from snapshots plus
  recent ops instead of replaying the whole history.
- It produces the Markdown export (§10) and backups without a client.
- It can offer server-side search (SQLite FTS5) later if needed.
- It creates notes shared through the iOS Shortcut (§8): it writes the
  `createNote` and text ops itself, under a fresh actor id per request
  (§4.6), and clients receive them through the normal pull.

Payloads are validated for shape; merge correctness lives in the shared CRDT
implementations, which both pass the same fixtures.

### 5.3 Client storage *(Decided)*

All tabs on a device share one IndexedDB database:

- `notes` — materialized view per note: `noteId`, `text`, derived `title` and
  `tags`, registry state, `modifiedAt`, `revision`, `derivationVersion`.
  Lists, search and the tag tree read only this store (§5.4).
- `registry` — the registry CRDT state (§4.4).
- `crdt` — serialized RGA state per note, loaded lazily when a note is opened
  or when remote ops for it arrive. An RGA element per code point is
  expensive in memory, so states are not all loaded at start-up. The saved
  format differs from continuous-notes' export state (its `crdt-spec.md` §4):
  actor ids are listed once in an `actors` table and elements and pending ops
  refer to them by index, and there is no per-actor `vectorClock` (§4.6). The
  same format is used for server snapshots.
- `outbox` — unacknowledged local ops, with their original actor and clock.
- `meta` — the device's sync cursor (`lastServerSeq` of the ops this database
  contains), and the device label.
- `drafts` — the capture draft (§8).

Remote ops update the `crdt` and `notes` stores in one transaction, then emit
UI updates (state populated before UI events, per a4s invariants).
`navigator.storage.persist()` is requested at every start-up (§5.7).

**Several tabs.** Each tab writes its own ops to the shared database and
announces changes on a `BroadcastChannel`; other tabs apply them like remote
ops. Any tab may push the shared outbox; the server's dedupe makes a double
push harmless. Pulls are coordinated with a Web Lock so only one tab pulls at
a time.

### 5.4 Derived data at runtime *(Decided)*

Titles, tags and modification times are derived from the note text, but notes
are **never re-parsed to render the UI**. Each derivation runs once per note
change, and the results are stored.

**Derivation** is a pure, deterministic function of one note:

```
derive(text) -> { title, tags, wordCount }
```

It carries a version number and is implemented in TypeScript (client) and Go
(server, for export and snapshots). Both pass the same shared fixtures
(`specs/derive-fixtures/`), so the same text gives the same result
everywhere. Derived data is never synced: each replica computes it locally.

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

- **Date list:** sorted by note date. No index needed: sorting 10,000 rows
  takes a few milliseconds.
- **Tag tree:** a map from tag path to note ids, built from the stored `tags`
  arrays at start-up (one pass, no text parsing) and updated incrementally.
- **Full-text search:** an inverted index (§6) updated per changed note by
  removing the note's old postings and adding its new ones.

**Search index start-up.** The index is built in a worker at start-up while
the date list is already usable. For the current vault (~400 KB) that takes a
few milliseconds. Persisting the serialized index in IndexedDB is deferred:
it is only worth adding if measurements at 10,000 notes on a phone show that
rebuilding is too slow, since loading a large serialized index is not
necessarily faster.

The `notes` rows and the search index are caches: they can always be rebuilt
from the registry and the RGA states.

### 5.5 Size considerations

- The current Obsidian vault is about 400 notes with a median of ~330 bytes
  and a maximum of ~77 KB. The design target is 10,000 notes.
- Tombstones are never compacted inside a note's RGA; that is acceptable at
  these sizes.
- Every code point costs an RGA element, so very large notes are expensive.
  The editor shows a visible warning on notes above 256 KB, and the import
  report lists them. There is no hard limit.

### 5.6 Sync status and sign-in *(Decided)*

- **Sync status is always visible.** Like tasklists, the app shows whether
  local changes have reached the server: nothing while everything is synced, a
  short status line while changes are waiting, and a clear message when the
  server cannot be reached ("Can't reach the server. Changes are saved on this
  device."). No toasts.
- **Offline and expired sessions.** Signing in is only needed to sync. When
  the session has expired or the device is offline, the app keeps working on
  local data, keeps queuing ops in the outbox, and shows a visible "Sign in
  to sync" control. After signing in, the outbox is pushed as usual.
- **Offline app shell.** A service worker caches the app shell from the first
  milestone, so the app opens without a network connection.

### 5.7 Installed app and iOS/iPadOS *(Decided)*

Notes is a PWA: a web app manifest (name, icons, `display: standalone`,
start URL, shortcuts) and the service worker of §5.6, so it can be installed
on every platform. iOS and iPadOS need extra care, because Safari treats web
apps differently from other browsers:

- **Installed to the Home Screen.** In a Safari tab, Safari may delete a
  site's storage, IndexedDB included, after about 7 days without a visit.
  Web apps added to the Home Screen are exempt. When the app runs in a
  Safari tab on iOS or iPadOS, it shows a visible, dismissable hint on how
  to add it to the Home Screen, and the sync status says that this copy
  may be cleared.
- **Persistent storage** is requested at every start-up (§5.3), and the
  result is shown in settings.
- **Changes not yet on the server are visible.** The sync status (§5.6)
  already shows pending changes. Because local data on a phone can still be
  lost, settings also show when this device last synced.
- **Separate storage per install.** The Home Screen app and Safari keep
  separate storage and sign-ins, so each is its own device for sync, with
  its own database and device label.
- **Sync while open.** iOS runs no background sync for web apps. The app
  pulls and pushes when it starts, when it returns to the foreground
  (`visibilitychange`), when the network comes back (`online`), and on its
  normal polling interval while visible.
- **Supported APIs.** IndexedDB, the Cache API, service workers,
  `BroadcastChannel` and Web Locks are available in Safari 15.4 and later,
  which is the minimum supported version.
- **Touch and layout.** The phone and tablet layouts of §9 apply; safe-area
  insets are respected in standalone mode, and the on-screen keyboard must
  not cover the editor or the capture controls.

## 6. Search *(Decided)*

- **Engine:** our own code, a small inverted index with BM25, not a library,
  so there is no dependency. On the real vault it ranked
  as well as MiniSearch and was faster: at 10,000 notes, 1.5 ms per keystroke
  (slowest 5%) against 36 ms for MiniSearch's defaults, and the index built
  in half the time. The search module has a small interface (build, update a
  note, remove a note, query), so the engine can be replaced without
  touching the rest of the app.
- Client-side index built from the `notes` store at start-up and updated
  incrementally on every change, in a worker.
- **Words:** a word is a run of letters and digits in any script
  (`\p{L}\p{N}`); everything else separates words. Each word is lowercased,
  then folded: `ß` → `ss`, `æ` → `ae`, `ø` → `o`, `œ` → `oe`, `ł` → `l`,
  `đ` → `d`, `þ` → `th`, and then accents are removed (NFKD, combining marks
  dropped). So `grosse` finds `Größe` and `muhlburger` finds `Mühlbürger`.
  The same rules index notes, parse queries and place highlights.
- **Matching:** all query words must match (AND). Every query word matches as
  a prefix (`hetz` finds Hetzner; helps with German compounds). An exact word
  scores 1, a longer word with that prefix 0.6. A prefix expands to at most
  60 words of the vocabulary, which keeps one- and two-letter queries fast
  but can leave out notes; the client tests measure this at 10,000 notes.
- **Ranking:** BM25 (k1 1.2, b 0.75) over title (weight 3), tags (2) and
  body (1), multiplied by `1 + 0.25·e^(−d/180) + 0.35·e^(−o/14)`, where `d`
  is days since the note was modified and `o` days since it was last opened
  on this device. "Recently opened" is recorded per device and not synced.
- **No typo tolerance.** A typo finds nothing rather than something
  unrelated. If typos turn out to matter in daily use, the plan is a
  fallback that only runs when a search finds no notes, so it never pushes
  exact matches down (MiniSearch's typo tolerance moved a note found by its
  exact word from first to second place).
- **Inline filters:** `#tag` (includes descendants), `after:YYYY[-MM[-DD]]`,
  `before:…`, `is:untagged`, `is:filed`, `is:trashed`. Trashed notes are
  excluded unless `is:trashed` is given or Trash is open.
- **Scope:** searching from the Inbox or All notes covers all notes; inside a
  tag it is limited to that tag. The active scope is shown as a removable
  chip in the search box ("in #sysadmin ×"), and "Search all notes" is
  offered when nothing matches.
- Highlighted matches in titles, snippets and the open note.
- **Performance target:** results update within one frame (≤16 ms) per
  keystroke at 10,000 notes on a mid-range phone. The prototype measures under
  1 ms for 400 notes on a desktop.

## 7. Editor *(Decided)*

- CodeMirror 6 with Markdown language support, bound to the note's RGA
  through an adapter derived from the continuous-notes one (without separator
  handling).
- Viewing and editing are one surface, as in continuous-notes: the note is
  always editable Markdown, styled so it reads well (title and headings sized,
  emphasis and code styled, list and quote indentation, links underlined,
  tags with a dashed underline). There is no separate reading view and no
  edit mode.
- Markdown syntax characters stay in the text and are de-emphasized rather
  than hidden, so what is stored is always what is shown.
- Pressing Enter in a list item continues the list; Enter on an empty item
  ends it.
- Links are opened with a modifier-click on desktop and through a visible
  link control on touch devices (no hover-only affordances).
- Undo and redo are per note and text-level (CodeMirror history), as in
  continuous-notes.

## 8. Capture

- Opening capture focuses an empty editor immediately: `n` on desktop, the ＋
  button on phones, and a "New note" shortcut in the web app manifest
  (milestone 5).
- The capture sheet shows the metadata it will record (§4.3) and the tags
  found in the text so far. Notes without tags go to the Inbox.
- If capture starts while a tag is selected, that tag is offered as a
  one-click suggestion, not applied automatically.
- A draft survives closing the sheet and app restarts (stored in IndexedDB).

### Sharing into Notes *(Planned, milestone 5)*

Other apps can share text, links and photos into Notes. Shared notes record
`source: share` (§4.3) and, like other untagged notes, go to the Inbox.

**Web share target (Android, desktop Chrome and Edge).** The manifest
declares a `share_target` that accepts a title, text, a URL and image files
as a `multipart/form-data` POST. The service worker handles the POST, so
sharing works offline: it stores the shared content as a capture draft
and opens the capture sheet with it filled in, so tags can be added before
saving. Images are stored as attachments (§11).

**iOS and iPadOS: a Shortcut.** Safari does not support web share targets,
so a web app cannot appear in the iOS share sheet. Instead, an iOS Shortcut
shown in the share sheet sends the shared item to the server:

- `POST /api/share` with the text, URL or image and an optional comment
  that the Shortcut can ask for. The server creates the note (§5.2) and
  stores images as attachments.
- The note's text is the comment, if any, followed by the shared text or
  URL and any image embeds. The server does not fetch shared URLs.
- `createdAt` is the time sent by the Shortcut, else the time the server
  received the request; `timeZone` and `device` come from the share token
  (§12).
- The Shortcut needs a network connection. When the server cannot be
  reached, the Shortcut shows its error and nothing is saved, so the
  content has to be shared again later.
- Settings show how to set up the Shortcut, with the server address and a
  share token to paste in.

A small native iOS app with a share extension could queue shares offline,
but needs Swift code and an Apple developer account. It is not planned; it
becomes worth it only if the Shortcut proves too limited.

## 9. UI

Reference: the prototype in [`../prototype/`](../prototype/) and its
screenshots in [`../prototype/screenshots/`](../prototype/screenshots/)
(desktop, narrow desktop and phone). The prototype is a design reference, not
production code.

- **Top bar:** search box (`/`) with the scope chip (§6), New note button
  (`n`), sync status (§5.6). Search sits in the top bar rather than in the
  sidebar as in Tasklists, because it is the main way to find notes.
- **Sidebar:** Inbox (with count), All notes, tag tree with counts, Trash.
- **List:** with an empty search, notes grouped by month and day of their
  note date, newest or oldest first, or by "Recently edited"; with a search,
  ranked by relevance (the order can be switched). Days are grouped in the
  time zone the note was captured in.
- **Note pane:** the editor fills the top of the pane; its first line is the
  title. There is no Edit button. Below the text, a footer holds the tags as
  removable chips with an add field, the capture metadata, the note date
  (editable, §4.4), and **Move to Trash…**, which asks for confirmation inline
  before acting.
- **Inbox triage:** when the Inbox is selected, the note pane shows the triage
  controls above the note: a tag field, Tag & next, File without tag (`f`),
  and Skip (`s`), with suggested tags (from similar notes) below them; keys
  `1`–`5` apply a suggestion, `t` focuses the tag field. Tagging or filing
  moves to the next note. The Inbox is worked oldest first.
- **Narrow layouts** (phone, and desktop windows too narrow for three panes)
  show one pane at a time. Opening the Inbox goes straight into sorting its
  oldest note, as on wide screens; the triage header has a "← List" control
  to see the whole Inbox.
- **Phone:** a bottom bar with Notes, Tags, Inbox (with count) and a prominent
  ＋. Capture opens full screen. Keyboard hints are hidden.
- **Keyboard shortcuts** are listed in a shortcuts dialog opened with `?`, as
  in Tasklists.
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
- Inbox triage puts its controls on the first row so they never move; the
  suggestions wrap below them.
- The values Notes and Tasklists share move into `web/styles` when Notes is
  built, with Tasklists switching to them in the same change. This is the
  first step of the shared a4s look described in `ROADMAP.md`.

### Future experiments

- **Condensed font for the tag tree.** Inter renders wide, so deep tag paths
  make the sidebar wide. Try a condensed variant for the sidebar (or the
  whole UI) and compare widths with the real tag tree.
- **Dark mode.** Tasklists has none; decide whether to add it to the shared
  values when they are extracted.

## 10. Import and export *(Decided)*

### Obsidian import

- Walks a vault and creates one note per Markdown file, through the same
  operation pipeline as typed notes (so imported notes sync like any other).
- `createdAt`: front-matter `date` (ISO 8601, or the compact form
  `20210510T173233` with optional suffixes such as `_edited`, which the
  current vault uses), else a date in the file name (`YYYY-MM-DD` or
  `YYYYMMDD` prefix), else the file's birth time, else its modification time.
- Folder path becomes a hierarchical tag (`Sysadmin/Hetzner Servers` →
  `#sysadmin/hetzner-servers`), written as a tag line at the end of the note.
  Notes in an inbox folder (configurable, default `_INBOX`) get no tag.
- The title becomes the first line if the body does not start with it, after
  ignoring case and punctuation. In Obsidian the file name is the title, so
  most notes get one (374 of 388 in the current vault).
- Wikilinks stay as text. Attachments: see §11.
- Folders can be excluded (e.g. private ones) at import time.
- The prototype's `extract-vault.mjs` implements a simplified version of
  these rules.

### Pre-import verification

Before anything is written, the importer scans the vault and shows a report;
the import runs only after the user confirms the choices in it. It is also
available as a dry run (`--dry-run` on the command line, or before confirming
in the UI).

The report lists:

- **Files:** number of Markdown files per folder, the tag each folder will
  become, and which folders are excluded or treated as the inbox.
- **Tags:** every inline tag detected (§4.2) with its count, so false tags
  (CSS selectors, colour names) can be fixed in the vault first.
- **Front-matter fields:** every key found, with the number of notes using it
  and a few example values. Keys that only look like front matter (for
  example a line `https://…` or `Physics:` in a malformed block) are flagged
  as suspicious.
- **Creation dates:** how many notes get their date from front matter, from
  the file name, from the file's birth time, or fall back to its modification
  time.
- **Links and embeds:** number of wikilinks and of notes containing them
  (they stay plain text; the current vault has 5 in 3 notes), embedded images
  and attachments, and those that cannot be resolved.
- **Other content:** empty notes, and notes above the size warning (§5.5).

For each front-matter key the user picks what happens:

| Choice | Effect |
|---|---|
| Use as creation date | Parsed into `createdAt` (default for `date`, `created`). |
| Use as title | Becomes the first line (default for `title`). |
| Use as tags | Values become inline `#tags` (default for `tags`). |
| Keep as text | Written at the top of the note as a plain `key: value` line. |
| Drop | Not imported (default for all other keys). |

### Export *(Planned, milestone 3)*

- A zip of Markdown files, one per note, with YAML front matter (`created`,
  `date` if corrected, `timeZone`, `device`, `tags`) so the export opens in
  Obsidian or any Markdown tool. Available from the client and from the
  server.

## 11. Attachments *(Planned, milestone 3)*

- Immutable, content-addressed blobs (SHA-256), uploaded and downloaded
  separately from ops; no CRDT needed.
- Referenced from Markdown as `![alt](attachments/<sha256>.<ext>)`.
- Cached on each device for offline viewing (Cache API or IndexedDB).
- Required for a complete Obsidian import: the current vault has 60 embeds.

## 12. Authentication and server

- Sign-in through the a4s OpenID Provider (`apps/idp`) using `pkg/auth/oidc`,
  backend-handled Authorization Code flow, encrypted session cookie, all data
  partitioned by the OIDC `sub` — as in tasklists. Offline behaviour: §5.6.
- `net/http` with `ServeMux` patterns, `http.CrossOriginProtection`, SQLite
  storage with `pkg/migrations`.
- Dev-mode user cookie so each browser test runs as its own user in parallel.
- **Share tokens** for the iOS Shortcut (§8), which cannot use the sign-in
  cookie. A signed-in user creates one in settings with a label and time
  zone (defaulting to the browser's). It is shown once, stored hashed, can
  be revoked, and only allows `POST /api/share`.

## 13. Deployment, backups and data protection *(Decided)*

- Deployed like the other a4s applications: a systemd unit and Nginx site
  under `deploy/`, configuration examples without secrets, release archives
  via `task package APP=notes`.
- **No end-to-end encryption for now.** The server can read notes, which is
  what makes snapshots, export and backups work without a client. Notes are
  protected by HTTPS in transit, an encrypted disk (or encrypted database
  volume) at rest, and encrypted backups. Revisit if the server should no
  longer be trusted with plain text.
- **Backups:** the SQLite database is backed up daily with a consistent
  snapshot (SQLite online backup, not a file copy), encrypted, and copied off
  the server (restic to a storage box). A Markdown export is written alongside
  as a human-readable fallback.
- **Restore runbook** in `deploy/`: restore the database, start the service,
  and let clients sync. Clients whose cursor is ahead of the restored server
  rebootstrap and push their outboxes, so recent edits held on devices are
  recovered.

## 14. Testing

- **RGA:** shared fixtures and seeded property tests in Go and TypeScript, as
  in continuous-notes; fixtures are the contract and are never edited to make
  an implementation pass.
- **Actor growth:** a test edits one note in 1,000 sessions (a fresh actor
  each) and checks that the saved state grows with the text, not with the
  number of sessions: the actor table holds 1,000 short entries and nothing
  else scales with it.
- **Derivation:** shared fixtures in `specs/derive-fixtures/` for titles and
  tags (including the tag rules in §4.2), run by both the Go and TypeScript
  implementations.
- **Registry CRDT:** unit and property tests for create, note date, filed and
  trash races, purge and restore, and idempotence.
- **Server:** Go tests for push/pull/bootstrap, dedupe, cursors, snapshots,
  restore, user partitioning, cross-origin rejection.
- **Client:** unit tests (`node:test`) for derivation, search ranking and
  filters, storage.
- **Search quality:** a fixed set of searches over made-up sample notes,
  each with the notes expected near the top: plain words, half-typed words,
  German with and without umlauts, and words only in a note's body. The test
  fails when an expected note drops out of first place, so ranking changes
  are deliberate. The same set, copied to 10,000 notes, checks the keystroke
  time and how often the 60-word prefix limit leaves out a note.
- **Share:** Go tests for `POST /api/share` (text, URL, image, comment,
  token checks and revocation), and a Playwright test that submits the
  share target form to the service worker while offline and checks the
  filled-in capture sheet.
- **Browser (Playwright):** run in Chromium and WebKit; capture, search, tag
  browsing, triage, and multi-client scenarios:
  - two devices editing the same note offline, then reconnecting and
    converging;
  - two tabs on one device editing at the same time, with a third client
    seeing both tabs' edits;
  - editing offline across an expired session, then signing in.
- **iPhone and iPad:** Playwright's WebKit is not iOS Safari, so each
  milestone ends with a short manual check on a real iPhone and iPad:
  install to the Home Screen, open and edit offline, sync after coming
  back to the foreground, and (from milestone 5) share from another app.
- Bug fixes start with a reproducing end-to-end test.

## 15. Milestones *(Decided)*

1. **Local app with real data:** registry and RGA CRDTs, IndexedDB, several
   tabs, capture, list by date, search, inline tags, editor, offline app
   shell, installable on iPhone and iPad (§5.7), and a basic Obsidian import (no attachments) with the pre-import
   report, so development and testing use real notes from day one.
2. **Sync and sign-in:** sync protocol and server, snapshots, sign-in, sync
   status, deployment and backups. From here it is used daily alongside
   Obsidian.
3. **Migration:** attachments, full Obsidian import, export.
4. **Organization:** tag tree, Inbox triage with suggestions and filing, note
   date correction, Trash and purge, renaming tags.
5. **Polish:** sharing into Notes (web share target and the iOS Shortcut,
   §8), manifest shortcuts, shortcuts dialog, condensed font and dark mode
   experiments.

## 16. Open questions

None at the moment.
