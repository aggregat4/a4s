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
7. Text, links, photos and files shared from other apps become notes (§8).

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
- The UI follows the hybrid prototype (§9).
- Titles and tags live in the note text: the title is the first line and tags
  are inline `#tags`. Both are derived and stored per note, not kept as
  separate fields (§4.1, §5.4).
- Every browser tab is its own sync client with its own actor id (§4.6).
- The server keeps the full operation log; there is no compaction (§5.1).
- Edits to a purged note bring it back into Trash (§4.5).
- Data safety comes first: an edit counts as saved only once it is
  committed to IndexedDB together with its outbox entry (§5.3), and the
  rules for saving, syncing, restoring and importing are written as
  acceptance tests before the milestone that needs them (§14).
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
| `go-continuous-notes` (`specs/crdt-spec.md`, adapted as [`rga-spec.md`](rga-spec.md)) | RGA sequence CRDT for text, implemented in Go and TypeScript with shared JSON fixtures and seeded property tests; CodeMirror 6 adapter that maps editor changes to CRDT ops and remote ops back to the editor. |
| `apps/tasklists` (`specs/protocol-spec.md`, `features/feature-backend-sync.md`) | Op-log sync envelope with opaque payloads, `(actor, clock, scope, resourceId)` dedupe, push/pull with server sequence cursors, client outbox, IndexedDB storage, OIDC sign-in with session cookie, dev-user cookie for parallel browser tests, Lit + TypeScript + esbuild client, service worker, sync status indicator. |
| The Notes prototype (§9) | Layout and interactions, search ranking (BM25 + prefix matching + recency/open boost), query filter syntax, tag suggestions for triage, Obsidian vault extraction rules. Earlier exploration (concepts A–C) stays in `go-continuous-notes/prototypes` and is superseded. |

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

- **Title** — the first line that is not empty once an ATX heading marker
  (up to three spaces, one to six `#`, then whitespace or the end of the
  line) and surrounding whitespace are removed. A note has no title field.
- **Tags** — every inline tag in the body (§4.2).
- **Modified time** — the latest op time applied to the note (§4.6).

Derived values are computed once per change and stored locally, never
re-parsed for rendering (§5.4).

### 4.2 Tags and hierarchy *(Decided)*

**Syntax.** A tag is a `#` at the start of a line or after whitespace,
followed by a letter in any script, then any number of letters, combining
marks, digits, `-`, `_` or `/`. Tags are stored lowercased and
NFC-normalized, so `#Café` written with a combining accent and `#café` are one
tag; a trailing `/` is ignored. The derivation fixtures pin the details that
must agree between Go and TypeScript:

- Whitespace is the space separators (Unicode `Zs`) plus tab, vertical tab,
  form feed and carriage return.
- Lowercasing uses Unicode's simple mapping one code point at a time
  (`#İstanbul` → `istanbul`, `#ΟΔΟΣ` → `οδοσ`), not JavaScript's
  context-dependent `toLowerCase` of the whole string.
- A code span closes at the next run of as many backticks on the same line.
  A fence is up to three spaces and at least three backticks or tildes; it
  closes with a fence of the same character that is at least as long, and an
  unclosed fence runs to the end of the note.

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
otherwise. A note that ends inside a fenced code block, which CommonMark lets
run to the end of the text, gets the closing fence first, so the code shows
as before and the tag is a tag. Markup is not otherwise corrected. Removing a
tag from the UI deletes every occurrence of that tag token in the text. Both are ordinary text edits and merge through the text
CRDT. Two devices that both add a tag line offline end up with two tag lines,
which is harmless.

**Renaming and moving tags.** Renaming `a/b` to `c/d` rewrites the token in
every note that carries `a/b` or a descendant, in Trash too, so a restored
note does not bring the old name back: `#a/b/x` becomes `#c/d/x`. Moving a
tag is renaming it under another path. The edits are ordinary text edits,
saved for all the notes at once. The UI shows how many notes change before
applying, and says so when the new name exists already, as the notes then
join that tag. A device that adds the old tag offline brings it back for
that note, which can be renamed again.

### 4.3 Capture metadata *(Decided)*

Recorded once in the `createNote` operation, never edited:

| Field | Source |
|---|---|
| `createdAt` | Client wall clock, RFC 3339 with UTC offset. |
| `timeZone` | IANA zone from `Intl.DateTimeFormat().resolvedOptions()`. |
| `device` | Per-device label, defaulting to a guess (`phone`, `tablet`, `desktop`) and editable in settings. |
| `source` | `typed`, `share` (web share target or iOS Shortcut, §8), `import`. |
| `context` | Where capture was started: `all`, `inbox`, `tag:<path>`, `search`, `share`, `import`. |
| `location` | Coarse location, only when enabled in settings. Off by default. |
| `importedFrom` | Imported notes only: the file's path in the vault and the SHA-256 of its content, so a rerun can skip it (§10). |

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
- `purgeNote { noteId }` — removes the note from all devices, offered only
  from Trash (§4.5).
- `restoreNote { noteId, purgedAtServerSeq, metadata, state }` — brings a
  purged note back into Trash (§4.5).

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
  Applying a purge removes the note's earlier ops from the log, its state,
  and the attachments no other note refers to (§11).
- When a push contains ops for a purged note, the server stores nothing for
  that note and answers with `restoreRequired: [{ noteId, purgedAtServerSeq }]`.
  A second purge of a purged note is ignored. The server applies a push's
  ops in order, so a push that edits a note and then purges it stores both.
- The client that sent them still has the note's full RGA state. Its ops
  for the note stay in its outbox. After the pull that follows the push,
  which brings the purge, it pushes a
  `restoreNote { noteId, purgedAtServerSeq, metadata, state }` op carrying
  the purge it answers, the original capture metadata and the full RGA
  state. Made after the pull, its stamp is later than the purge's, as the
  registry requires; the server refuses a push with a restore that is not.
  The restore goes to the front of the outbox, so it reaches the server
  before the edits that asked for it. A restored note is always in Trash: the op sets `trashed` itself,
  so no second op is needed and a crash cannot leave the note restored but
  outside Trash. A crash before the restore is saved loses nothing: the
  edits are still in the outbox and ask again.
- The server accepts the restore only while the note's tombstone has that
  `purgedAtServerSeq`. Restores are therefore serialized against the purge
  they answer: if another device restored the note first, or it was purged
  again since, the server rejects the restore and stores nothing for it. The
  client drops the rejected restore; the edits pushed with it are then
  either accepted normally or answered with a new `restoreRequired`.
- On acceptance the server clears the tombstone and stores the restore op;
  other clients apply it like any other op and the note appears in their
  Trash.
- A client that receives a `purgeNote` hides the note at once but keeps its
  text and capture metadata while its outbox has ops for the note, until the
  push result tells it whether a restore is required. After a push, it forgets
  the purged notes no op waits for: their text, and the attachments no other
  note on the device refers to. An attachment another note still refers to
  is checked with the server again, as the purge may have removed it there.

Because the server keeps the full op log (§5.1), purging is the only
operation that removes ops from it.

Purging is therefore not guaranteed to be permanent, and the UI does not
call it that. The Trash action reads **Remove from all devices…**, and its
inline confirmation says that a device with unsynced edits to the note can
bring it back into Trash. A note open on a device when it is purged closes
there, saying it was removed from all devices; edits made in it until then
bring it back.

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
  A note with no text ops yet takes its creation time. An import saves a
  note's text with the note's creation time as its `wallTime`, so imported
  notes do not count as edited when they were imported. The server keeps
  each note's modified time with its snapshot, so a new device gets it too.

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
- The push response may contain `restoreRequired` (§4.5).
- **Pull cursor.** A device's cursor (`lastServerSeq`, §5.3) advances only
  in the IndexedDB transaction that applies a pulled page of ops, and only
  to the last `serverSeq` of that page. A push response acknowledges ops,
  which removes them from the outbox, but never moves the cursor, even
  though it reports the sequence numbers the server assigned: remote ops
  stored between the last pull and the push would otherwise be skipped.
  The device's own pushed ops come back in the next pull and are applied
  idempotently.
- **Server generation.** Each user's data on the server has a random
  `generation` id, created with it and replaced on every restore from
  backup (§13), which replaces every user's. Keeping it per user lets
  tests simulate a restore for one user while others run in parallel. Every
  sync response carries it, and the device stores it next to its cursor. A
  cursor is only meaningful within one generation: after a restore the
  server hands out sequence numbers again from the backup's last value, so
  an old cursor could point at different ops. When the generation differs,
  or the device's cursor is ahead of the server's latest `serverSeq`, the
  device recovers as described in §5.8 instead of pulling.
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
- `registry` — the registry CRDT state (§4.4, [`registry-spec.md`](registry-spec.md)).
- `crdt` — serialized RGA state per note, loaded lazily when a note is opened
  or when remote ops for it arrive. An RGA element per code point is
  expensive in memory, so states are not all loaded at start-up. The saved
  format ([`rga-spec.md`](rga-spec.md) §4) differs from continuous-notes'
  export state: actor ids are listed once in an `actors` table and elements
  refer to them by index, consecutive elements are saved as runs, and there
  is no per-actor `vectorClock` (§4.6). The same format is used for server
  snapshots.
- `outbox` — unacknowledged local ops, with their original actor and clock.
- `attachments` — attachment blobs by hash, with their media type and
  whether the server has acknowledged them (§11).
- `meta` — the device's sync cursor (`lastServerSeq` of the ops this database
  contains) and the server generation it belongs to (§5.1), the account the
  database is bound to (§5.6), and the device label.

`navigator.storage.persist()` is requested at every start-up (§5.7).

**Saving a local edit.** The editor creates ops against the note's state in
memory, then saves them in **one IndexedDB transaction** that:

1. reads the note's current `crdt` state (or the registry state) from the
   database, not from memory;
2. applies the new ops to it, which merges them with anything another tab
   saved in the meantime;
3. writes the merged state, the re-derived `notes` row (§5.4) and the ops'
   `outbox` entries.

An edit is **saved** once that transaction has committed, and only then
does the UI say so. Keystrokes are batched into one save at most every
~300 ms, and immediately on `blur`, `visibilitychange` and `pagehide`, so a
crash can lose at most the last unsaved batch, which the UI never reported
as saved. The in-memory state is a cache: a tab never writes it to the
database as is, so it can never overwrite another tab's saved changes with
an out-of-date copy. A failed save keeps its ops queued and the UI says that
the edit is not saved.

A tab takes in what other tabs saved by merging the stored state into its
document (`mergeState`, [`rga-spec.md`](rga-spec.md) §4), never by
reloading it: the saved state does not record the sequence numbers of the
session's deletes, so a reloaded document could reuse one, and other
replicas would drop the new delete as a duplicate. For the same reason a
session remembers each note's next sequence number while it runs, in case
the note is closed and opened again.

**Registry ops** are made inside the save transaction: it reads the stored
registry and gives each op the session's actor and the next Lamport value of
the stored registry. A tab keeps no registry in memory, and no two of its ops
can share a clock. A new note's first save also makes its `createNote` op
(§8), so a note never exists without its text or its text without the note.

**Remote ops** are saved the same way: one transaction reads each affected
state, applies the pulled ops, writes the `crdt` and `notes` rows and
advances the cursor (§5.1). UI updates are emitted only after the commit
(state populated before UI events, per a4s invariants).

**Several tabs.** Each tab saves as above and then announces the changed
note ids on a `BroadcastChannel`. A message only tells other tabs to reload
those notes from the database; nothing depends on it for correctness. A tab
that misses messages shows out-of-date text until it reloads the note (it
also does so on `focus` and `visibilitychange`), but its own edits still
merge into the stored state. Any tab may push the shared outbox; the
server's dedupe makes a double push harmless. Pulls are coordinated with a
Web Lock so only one tab pulls at a time.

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
- **A device's notes belong to one account.** The first sign-in binds the
  local database to that account's OIDC `sub`, stored in `meta`; notes
  created before it join that account. On every later sign-in the client
  compares the account. If it differs, nothing is pushed or pulled: the app
  says that this device holds another account's notes and offers to sign in
  with that account, keeping the existing data. One browser holds the notes
  of one account: there is no second local database for another one. Each push also names the bound account, and
  the server rejects a push whose account differs from the session's.
- **Offline app shell.** A service worker caches the app shell from the first
  milestone, so the app opens without a network connection.
- **Versions.** Settings show the release the app on this device was built
  from and the one the server runs (its `/version`, "Not known while
  offline" when it cannot be asked). A device keeps the app it loaded until
  the service worker installs a new one, so for a while after a release the
  two can differ.

### 5.7 Installed app and iOS/iPadOS *(Decided)*

Notes is a PWA: a web app manifest (name, icons, `display: standalone`,
start URL, shortcuts) and the service worker of §5.6, so it can be installed
on every platform. iOS and iPadOS need extra care, because Safari treats web
apps differently from other browsers:

- **Installed to the Home Screen.** In a Safari tab, Safari may delete a
  site's storage, IndexedDB included, after 7 days of Safari use without
  any interaction with the site. Web apps added to the Home Screen are
  exempt from that rule, but can still lose their storage when the device
  runs low on space, so the server stays the backup. When the app runs in a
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

### 5.8 Recovery after a server restore *(Decided)*

When the server is restored from a backup, it loses every op it stored
after that backup, including ops it already acknowledged. Those ops are no
longer in any outbox, but the devices that made or pulled them still hold
them in their note and registry states. Recovery therefore works from the
devices' states, not from their outboxes:

1. A device that sees a new server generation (§5.1) keeps all its local
   data. It never replaces it with the server's.
2. It pushes its outbox as usual, then sends its registry state and the
   state of every note to `POST /sync/recover`, in batches. The server
   merges each state into its own with the shared CRDT code (§5.2) and
   stores whatever it lacked as ops, keeping their original actor and clock
   where the state records them: inserts and registry writes keep theirs,
   so an op the server still has is stored once; deletes, whose authors a
   state does not record, are stored as one delete per note by an actor of
   that recovery's own (rga-spec §5). Merging is idempotent, so an
   interrupted recovery simply starts again. It also uploads the
   attachments it holds that the server reports missing (§11).
3. Only after the server has acknowledged every batch does the device
   forget its cursor and take in the server's snapshot like a new device
   (§5.2), merging it into its local state, and pull from there.

The dev-mode server has `POST /dev/restore?keep=N`, which makes the
signed-in user's data what a backup taken at server sequence N would
restore, with a new generation, so tests simulate a restore for their own
user.

**What cannot be recovered:** ops that reached the server after the backup
and that no remaining device still holds, for example from a device that
was lost or whose storage was cleared before it synced again. A note purged
after the backup comes back on devices that still have it, as in §4.5.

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
  tag it is limited to that tag, and in Trash to Trash. The active scope is shown as a removable
  chip under the search box ("in #sysadmin ×"), and "Search all notes" is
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
  edit mode. Writer mode (§9) is the same editor, laid out differently.
- Markdown syntax characters stay in the text and are de-emphasized rather
  than hidden, so what is stored is always what is shown.
- Markers hang, so text lines up. Where the note pane has a margin (wider
  than a phone), heading markers (`#`) and list markers (`-`, `1.`,
  `- [ ]`) sit in it, one space before their text, so headings and list
  items start where the body text does; on a phone they stay in the line. A
  list item's marker sits in a box of a fixed width, so the rows a long item
  wraps to start under its text, not under its marker. The items of a
  numbered list share the width of its longest number, and nested items
  move in by a bullet's width.
- Pressing Enter in a list item continues the list; Enter on an empty item
  ends it.
- Links are opened with a modifier-click on desktop and through a visible
  link control on touch devices (no hover-only affordances).
- Undo and redo are per note and text-level (CodeMirror history), as in
  continuous-notes.

## 8. Capture

- A new note opens in the note pane, the same editor as every other note,
  with the cursor in it: `n` on desktop, the New note button in a phone's
  bottom bar, and a "New note" shortcut in the web app manifest, which opens
  the app at `/new`. There is no separate capture sheet.
- **A note exists once it has text.** Nothing is saved while a new note is
  empty: its first save, like any save at most ~300 ms after typing (§5.3),
  makes the `createNote` op with the capture metadata (§4.3), and
  `createdAt` is the time of its first edit. A new note left empty leaves
  nothing behind, so there is nothing to delete or purge, and no draft is
  needed: what is typed is saved as the note.
- Until the note exists, "New note, for the Inbox" is where its date goes,
  and its details (§9) show the metadata it will get. Once saved, it is in
  the list like any other note.
- If a new note is started while a tag is selected, that tag is offered
  beside the date as a one-click suggestion, not applied automatically.

### Sharing into Notes

Other apps can share text, links, photos and other files into Notes. Shared
notes record `source: share` (§4.3) and, like other untagged notes, go to
the Inbox.

**Web share target (Android, desktop Chrome and Edge)** *(Decided)*. The
manifest declares a `share_target` that accepts a title, text, a URL and
files of any type as a `multipart/form-data` POST to `/share`. The service
worker handles the POST, so sharing works offline:

- It keeps the share in an IndexedDB database of its own
  (`a4-notes-shares`), never opening the notes' database, under the note id
  the share's note will get, and opens the app at that note's address.
- At every start the app makes a note of each waiting share, oldest first
  (`source: share`, created when it was shared, context `share`), and
  then lets the share go. A share whose note exists already is only let
  go, so a share makes one note even when the app stopped in between.
- The note's text is the title, the text and the URL, each on a line of its
  own and left out when the text has it already, then a reference to each
  file: images are embedded, other files show as boxes. Files are stored as
  attachments (§11); one over 16 MiB is left out, with a line in the note
  saying so. The note opens in the note pane, so tags can be added right
  away, and its details say it was shared from another app.
- A share with nothing in it opens the app. Only the installed app is a
  share target, and it always has its service worker; the server does not
  accept the POST.

**iOS and iPadOS: a Shortcut** *(Decided)*. Safari does not support web
share targets, so a web app cannot appear in the iOS share sheet. Instead,
an iOS Shortcut shown in the share sheet sends the shared item to the
server:

- `POST /api/share`, with `Authorization: Bearer <share token>` (§12) as
  its only credential, and a form (`multipart/form-data`, or URL-encoded
  without files) with the fields `title`, `text`, `url`, `comment`,
  `createdAt` (RFC 3339) and any number of `files`, all optional. The
  server creates the note (§5.2) and stores the files as attachments
  (§11).
- The note's text is the comment, then the title, the text and the URL as
  for the web share target, then a reference to each file: images are
  embedded, other files show as boxes. A file over 16 MiB is left out with
  a line saying so; a share is at most 64 MiB in all. A plain-text file
  holding just the shared text is left out, as the Shortcut sends its input
  both as text and as a file. The server does not fetch shared URLs.
- `createdAt` is the time sent by the Shortcut, else the time the server
  received the request, written in the token's time zone; `timeZone` and
  `device` (the token's label) come from the share token, and the context
  is `share`.
- The server answers in plain text, which the Shortcut shows: "Saved to
  Notes.", or what went wrong (no or a revoked token: 401; nothing shared:
  400; too large: 413).
- The Shortcut needs a network connection. When the server cannot be
  reached, the Shortcut shows its error and nothing is saved, so the
  content has to be shared again later.
- Settings, signed in, list the share tokens with their device, time zone,
  and when each was made and last used, make new ones and revoke them. A
  new token is shown once, with Copy, together with the steps to set up the
  Shortcut: the server address, the method (POST), the `Authorization`
  header and the form fields (`text` and `files` from the Shortcut's input,
  `comment` from Ask for Input), all in the options of Get Contents of URL,
  then Show Content to show the server's answer. The steps use the names of
  the Shortcuts app in iOS 26, which renamed Show Result to Show Content.
  They are also under "How to set up the Shortcut".

A small native iOS app with a share extension could queue shares offline,
but needs Swift code and an Apple developer account. It is not planned; it
becomes worth it only if the Shortcut proves too limited.

## 9. UI

The design started as a clickable prototype. The app has replaced it; the
prototype and its screenshots are last in the repository at the tag
`notes/v1.3.0`, in `apps/notes/prototype`.

- **Columns:** there is no top bar. The sidebar is headed by the wordmark
  and New note (`n`), the list by the search box (`/`), in head rows as
  tall as each other, so they line up. Search heads the list because it
  filters the list; it is the main way to find notes. The scope chip (§6)
  goes on a line of its own under the search box, so the box keeps the
  column's width. The open note is headed by its own controls (Note
  controls, below). Notices (sync status, §5.6, and the Home Screen hint,
  §5.7) run across the top of the window, above the columns. The only
  lines are the columns' edges.
- **Kept in place:** the list's search, heading and order stay while the
  list scrolls, as do the note's controls. They lie
  flat while the column is at its top, and show a shadow at their lower
  edge once something has scrolled under them.
- **Under the status bar:** in an app opened from the Home Screen, iOS
  blurs what lies just under the status bar, and a page cannot turn that
  off. There, the columns' heads start a little lower, so the blur falls
  on each column's own background and not on its controls.
- **Save status:** a check mark, faint while edits wait and full once they
  are saved, so typing does not make words flicker; its words are there for
  screen readers and as its tooltip. A failed save is said in words. It is
  beside the note's date.
- **Sidebar:** under its head: Inbox (with count), All notes, tag tree with
  counts, Trash, and Settings at the bottom. The Obsidian import and the
  export (§10) are rarely used, so they are in Settings.
- **List:** with an empty search, notes grouped by month and day of their
  note date, newest or oldest first, or by "Recently edited"; with a search,
  ranked by relevance (the order can be switched). Days are grouped in the
  time zone the note was captured in.
- **Note pane:** the editor fills the pane; its first line is the title.
  There is no Edit button.
- **Note controls.** The text is the most important thing in the pane, so
  only what is often of use is beside it: the note's date with the save
  status, and a bar with **Attach** (§11), **Details** and **Write** (writer
  mode, below), after "← Notes" in narrow layouts. Controls are buttons with
  words. What is not shown is behind a button that says so, never behind a
  gesture or a hover. A quieter design, with icons in the margin, is kept in
  [`designs/margin-icons.md`](designs/margin-icons.md).
  - *Details* holds the tags as removable chips with an add field, the note
    date (editable, §4.4), the capture metadata, the word count and **Move to
    Trash…**. It is a card under its button that covers part of the text and
    moves none of it. Escape, a second press, or going on elsewhere closes it.
  - *By the room there is.* The date is in the bar where it fits beside the
    buttons (a pane wider than 520 px), and on a line above the text where it
    does not, as on a phone. Where the pane has room for the details beside
    the text at its full width (from 1150 px, so a window of about 1830 px),
    they always show there, and there is no Details button.
  - *Open link* shows at the bottom of the pane while the cursor is in a
    link, so nothing above the text comes and goes.
  - Move to Trash asks for confirmation inline before acting. The note stays
    open and Details closes; a note in Trash says so above its text, with a
    Restore button, and can still be edited. For a note in Trash the details
    offer **Remove from all devices…** in place of Move to Trash, which asks
    the same way (§4.5) and then shows the list the note was opened from.
- **Note date:** the details' Date is the day the note is listed under, marked
  "(corrected)" once it differs from the creation day. Change opens a date
  field in place; the note keeps its time of day, in the time zone it was
  captured in, on the new day. Use created date, or picking the creation
  day, unsets the correction. Escape leaves the date as it was.
- **Inbox triage:** opening the Inbox selects its oldest note, and while the
  Inbox is open the note pane shows the triage controls above a note in it:
  a tag field that offers the existing tags, Tag & next, File without tag
  (`f`), Skip (`s`) and Move to Trash (`d`), with suggested tags below them;
  keys `1`–`5` apply a suggestion, `t` focuses the tag field. Tagging,
  filing or moving to Trash moves to the next note; Skip moves on and leaves
  the note in the Inbox. A tag typed into the note's text takes it out of
  the Inbox without moving on, so typing is never interrupted. Moving
  to Trash from triage does not ask first, because a note in Trash can be
  restored; removing it for good stays a Trash action (§4.5). The Inbox is
  worked oldest first.
- **Tag suggestions** are the tags of the notes most like the one being
  sorted: its most distinctive words (up to eight, by tf·idf, of three
  letters or more) find the notes that share them, each adding its share to
  its tags. Notes in Trash count for nothing, and tags scoring under a
  quarter of the best are left out, as common words alone bring them in. At
  most five are shown, best first.
- **Narrow layouts** (phone, and desktop windows too narrow for three panes)
  show one pane at a time; an open note's controls start with "← Notes". Search heads the list, so it is not shown with the note; `/` goes
  back to the list and focuses it, as a step Back undoes.
  Opening the Inbox goes straight into sorting its
  oldest note, as on wide screens; the note's "← Notes" control goes back
  to the whole Inbox.
- **Phone:** a bottom bar with Notes, Tags, Inbox (with count) and New note,
  a solid button like the one on wider screens, which opens a new note in
  the note view; the sidebar's head is hidden. Tags shows the sidebar on its
  own: the collections, the tag tree and Settings. Keyboard hints are hidden.
  While the Inbox is sorted, the date is only in Details, as the triage
  controls are above the note; a failed save still shows.
- **Writer mode** shows the open note alone, for writing: no columns, notices,
  note controls, triage or search marks, and larger text in a narrower column. It is
  the same editor, so the cursor, undo history and saving carry over.
  - *Typing and looking.* While the user types or moves the cursor with the
    keyboard, only the text shows; the pointer hides too. Moving the pointer,
    scrolling, touching, or moving the focus to the controls brings back one
    line of controls below the text: "← Notes" (Escape), the two choices, the
    word count with the words added since it was opened, and the save status.
    A failed save is said even while typing.
  - *Focus:* while typing, the text is dimmed except for the Paragraph
    (default) or the Sentence being written, or nothing is (Off). A paragraph
    is a Markdown block, and the title one of its own. Nothing is dimmed when
    the system asks for more contrast.
  - *Typeface:* System, Serif or Mono, from the device's own fonts. Both
    choices are kept per device in `localStorage`, as Appearance is.
  - *The line being written* is held a little above the middle of the window
    as it is typed. A click or an edit from another device moves nothing.
  - *In and out:* Write, `w`, or Ctrl+Shift+Enter (⌘⇧Enter) while typing; with
    no note open, it starts a new one. Escape, Back or "← Notes" leaves. In
    narrow layouts **Done** takes the place of Write and always shows, since
    phones and tablets have no Escape key; on a phone the two choices are
    behind Options.
  - A note not written in since it was opened goes on at its end.
  - Keys of the list and of triage do nothing in writer mode, as what they act
    on does not show.
  - On a phone, the app is as tall as what the keyboard leaves visible, from
    the visual viewport.
- **Tag tree:** in the sidebar under the collections, sorted by name, each
  tag with its count (§4.2). A tag with tags below it has a toggle that
  shows them; which tags are open is kept on the device, and the tags above
  the open one are always shown. A tag's chip on a note opens that tag. A
  tag's view is headed by its own name, below the tags above it, each of
  which opens its view; under the heading are the note count, **Rename…**
  and the order. Rename asks for the new name, `/` placing it under another
  tag, and shows what changes (§4.2); Escape cancels. The tag then shows
  under its new name.
- **Long tags:** a tag can be any length. A heading wraps; everywhere else a
  tag stays on one line, cut short with an ellipsis, and shows its whole
  name on hover.
- **Addresses and history.** Every view has an address, so it can be
  bookmarked, reloaded and shared between one's own devices, and Back and
  Forward move between views:

  | Address | View |
  |---|---|
  | `/` | All notes |
  | `/inbox` | The Inbox |
  | `/tags/<tag path>` | The notes of a tag and the tags below it, each part of the path percent-encoded |
  | `/trash` | Trash |
  | `/notes/<noteId>` | A note, with the list it was opened from |
  | `/notes/<noteId>/write` | A note in writer mode, a history entry after the one it was opened from |
  | `/new` | A new note, started in All notes; the address becomes the note's |
  | `?q=<query>` | A search (§6): of all notes on `/`, `/inbox` and a note, so `/inbox?q=…` becomes `/?q=…`; within the tag on a tag's address, and within Trash on `/trash` |

  Opening a note, a collection
  or a new note adds a history entry; moving through the list with `j` and
  `k` replaces the current one. Any other address shows All notes. A search is one entry: its first keystroke
  adds it and the following ones replace it, so Back returns to the view
  before the search. A note's address does not name the list it was opened
  from; history keeps it, so Back, Forward and reloading return to it, and
  a bookmark opens the note in All notes. The page title names the view
  (`Inbox – A4 Notes`, the note's title, the search). A note this device
  does not have, because it has not synced yet or was never written, shows
  a message in place of the editor, and opens once it arrives.
- **Rendering.** Notes are drawn on the device from its own storage, which
  holds edits the server has not seen and works offline; the server never
  renders them. It serves the app's page at every address above, so a
  bookmark opens on a device that has not loaded the app yet, and answers
  other paths with 404. The service worker serves the same page offline.
- **Keyboard shortcuts** are listed in a shortcuts dialog opened with `?`, as
  in Tasklists, or with Keyboard shortcuts below Settings in the sidebar;
  `?`, Escape or Close closes it. Phones, which have no keyboard, do not
  show the button.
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
- Text is set in the device's own interface font (SF on Apple devices,
  Segoe UI on Windows, Roboto on Android, the desktop's font on Linux),
  through a system font stack: nothing to download, and it works offline.
  No condensed font: none is installed everywhere, so a sidebar tag that
  does not fit ends in an ellipsis and shows its full name on hover.
- The values Notes and Tasklists share move into `web/styles` when Notes is
  built, with Tasklists switching to them in the same change. This is the
  first step of the shared a4s look described in `ROADMAP.md`.
- **Dark mode.** The shared colors are each a `light-dark()` pair in
  `web/styles/tokens.css`, and the root has `color-scheme: light dark`, so
  both apps, their form controls and scroll bars follow the system's color
  scheme. The dark palette keeps the same structure: a near-black page,
  slightly lighter surfaces, light text, and primary buttons that stay
  inverted (light on dark). `data-theme="light"` or `"dark"` on the root
  overrides the system. Notes' Settings has Appearance (As the system,
  Light, Dark), kept per device in `localStorage`, applied before the app
  shows and followed by the device's other tabs; the browser bar's
  `theme-color` follows it too. Tasklists follows the system only.

## 10. Import and export *(Decided)*

### Obsidian import

- Walks a vault and creates one note per Markdown file, through the same
  operation pipeline as typed notes (so imported notes sync like any other).
  Each note is saved in one transaction (§5.3), with its file's path and
  content hash in `importedFrom` (§4.3).
- **Rerunning is safe.** An import that stops halfway (a crash, a closed
  tab, a full disk) is simply run again: files whose path and hash match an
  existing note are skipped, so no duplicates are created. A file whose path
  matches but whose content changed in Obsidian since is listed in the
  report and skipped, not overwritten. The import shows how far it got.
- **Obsidian stays the source of truth** until the migration milestone
  (§15). Until then an import can be repeated from scratch on a fresh
  database at any time.
- `createdAt`: front-matter `date` (ISO 8601, or the compact form
  `20210510T173233` with optional suffixes such as `_edited`, which the
  current vault uses), else a date in the file name (`YYYY-MM-DD` or
  `YYYYMMDD` prefix), else the file's birth time, else its modification time.
  Browsers give no birth time, so the client import uses the modification
  time. A date without a time is taken as noon, and a time without an
  offset is read in the importing device's time zone, which the notes
  record.
- Folder path becomes a hierarchical tag (`Sysadmin/Hetzner Servers` →
  `#sysadmin/hetzner-servers`), written as a tag line at the end of the note.
  Notes in an inbox folder (configurable, default `_INBOX`) get no tag.
- The title becomes the first line if the body does not start with it, after
  ignoring case and punctuation. In Obsidian the file name is the title, so
  most notes get one (374 of 388 in the current vault).
- Front-matter lines that are not `key: value` fields or their list items
  are kept as text below the title, like fields kept as text, so nothing in
  a malformed block is lost.
- Wikilinks stay as text. Embeds become attachments (§11): `![[photo.png]]`,
  `![[photo.png|300]]` and `![alt](path/photo.png)` are resolved as
  Obsidian does (a path relative to the note, else a file of that name
  anywhere in the vault, preferring the shortest path), stored as
  attachments with the note in its transaction, and rewritten as
  `![photo](attachments/<sha256>.png)`. Embeds of other files become links
  (`[report.pdf](attachments/<sha256>.pdf)`). An embed that cannot be
  resolved, or whose file is larger than an attachment can be, stays
  unchanged as text and is listed in the report. Embeds of other notes,
  of web addresses and inside code stay as text. A reference already
  written as `attachments/<sha256>.<ext>`, as in a Notes export, is resolved
  the same way, also as a plain link to a file; one whose file has those
  very bytes stays as written, so an export imports back unchanged.
- Notes imported before attachments existed keep their embeds as text.
  Rerunning the import converts them: a note found by `importedFrom` whose
  file has not changed since gets its embeds rewritten by an ordinary edit,
  so the change syncs and merges like typing.
- Folders can be excluded (e.g. private ones) at import time.

### Pre-import verification

Before anything is written, the importer scans the vault and shows a report;
the import runs only after the user confirms the choices in it. The report
before confirming is the dry run. The import runs in the browser only;
there is no server-side import.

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
  and attachments, with their total size, and those that cannot be
  resolved.
- **Other content:** empty notes, and notes above the size warning (§5.5).

For each front-matter key the user picks what happens:

| Choice | Effect |
|---|---|
| Use as creation date | Parsed into `createdAt` (default for `date`, `created`). |
| Use as title | Becomes the first line (default for `title`). |
| Use as tags | Values become inline `#tags` (default for `tags`). |
| Keep as text | Written at the top of the note as a plain `key: value` line. |
| Drop | Not imported (default for all other keys, except suspicious ones, which are kept as text). |

### Export *(Decided)*

- A zip of Markdown files, one per note, with YAML front matter (`created`,
  `date` if corrected, `timeZone`, `device`, `tags`) so the export opens in
  Obsidian or any Markdown tool. Available from the client and from the
  server.
- Files are named after the note's title, without characters that common
  file systems or Obsidian links do not allow, and numbered when two names
  match. Notes in Trash go in a `.trash` folder, as in Obsidian, which the
  import skips.
- The client export comes in milestone 1, before any note exists only in
  Notes; the server export follows in milestone 2, written with every
  backup (§13), and attachments in the export in milestone 3.
- The server writes the same files as the client, in a folder per user
  rather than a zip, so a backup copies only the notes that changed. Both
  exports pass the shared fixtures in
  [`export-fixtures`](export-fixtures).
- Attachments are written to an `attachments` folder beside the notes,
  named `<sha256>.<ext>` as the notes refer to them, so the links in the
  exported notes open in Obsidian and other Markdown tools. Attachments a
  note refers to that the exporting device or server does not have are
  listed in the report (the server's backup logs them).

## 11. Attachments *(Decided, milestone 3)*

- Immutable, content-addressed blobs (SHA-256), uploaded and downloaded
  separately from ops; no CRDT needed. An attachment is the same file on
  every device and never changes, so it needs no merging.
- Referenced from Markdown as `![alt](attachments/<sha256>.<ext>)` for
  images and `[name](attachments/<sha256>.<ext>)` for other files. The
  reference is ordinary text in the note, so it syncs, merges and exports
  like any other text. The extension is lower case and comes from the
  file's type or name; the hash alone names the blob.
- **On the server** attachments are rows of the user's data in the SQLite
  database: hash, media type, size and bytes. One file keeps notes and
  attachments together, so the backup of §13 stays one consistent copy.
  An attachment is at most 16 MiB, the server's request limit.
  - `PUT /attachments/<sha256>` stores one. The server checks the hash of
    the body and refuses a mismatch; storing one it has is a no-op.
  - `GET /attachments/<sha256>` serves one to its owner, cached as
    immutable.
  - `POST /attachments/missing` takes a list of hashes and answers the ones
    the server does not have.
  - Uploads are served safely: with `X-Content-Type-Options: nosniff` and a
    `Content-Security-Policy: sandbox`, images (PNG, JPEG, GIF, WebP, AVIF)
    inline and every other type as a download, so an uploaded HTML or SVG
    file cannot run in the app's origin.
- **On a device** attachments are kept in an `attachments` store in
  IndexedDB (§5.3), with whether the server has acknowledged them. The app
  reads images from there, as object URLs, so they show offline. IndexedDB
  rather than the Cache API, because an import saves a note and its
  attachments in one transaction, and the store shares the note database's
  persistence (§5.7).
- **Blob before note.** A blob is stored locally before the edit that
  embeds it is saved, or in the same transaction, as an import does. A
  push first uploads every attachment the server
  has not acknowledged, then pushes the outbox; ops never reach the server
  before the attachments they refer to.
- **Note before blob.** A device can still receive a note whose attachment
  it does not have yet (or that is missing on the server). It shows a
  visible placeholder in place of the image, fetches the blob when the note
  is shown, and retries later; the text itself is unaffected. After a pull
  the device also fetches, a few at a time, the attachments its notes refer
  to and it lacks, so they are there offline. Export lists missing
  attachments in its report.
- **After a server restore** a device's recovery (§5.8) also asks the
  server which of its attachments are missing and uploads them.
- **In the editor** an embedded image is shown below the line that embeds
  it, scaled to the text column; the line itself stays as faded Markdown
  (§7). While the image loads, or when no device has uploaded it, a
  placeholder of the same place says so. Any other file is shown below the
  line that links it as a box with its name, its kind and size, and an Open
  button, which downloads it (asking the server if this device does not
  have it yet) or says that no device has uploaded it. A modifier-click on
  the link opens it too.
- **Previews of other files.** Files the browser shows or plays by itself
  get a preview in their box, on every device and offline, with Open still
  there. Which files is decided by the extension in the reference, else by
  the type the file was stored with:
  - audio (m4a, mp3, AAC, WAV, Ogg, Opus) and video (mp4, mov, WebM) with
    the browser's player;
  - SVG as an image, which never runs its scripts (it is only ever shown
    as an image or downloaded, never opened as a page);
  - plain text, Markdown, CSV, JSON and logs as the first eight lines of
    the file in monospace, read as UTF-8 and shown as text only, with a
    control to show all.

  A file with a preview is fetched from the server for it, as an image is;
  one without stays on the server until it is opened.

  PDFs stay a box with Open: an iPhone or iPad shows only the first page of
  a PDF in a frame, and drawing them ourselves would need a large library.
  Office documents and archives stay boxes too.
- **Adding attachments.** Pasting or dropping a file into a note, or the
  Attach control over the note (which opens the photo picker on a
  phone), stores the file and inserts its reference on a line of its own at
  the cursor. A file over 16 MiB is refused with a message in the note
  pane. Images are kept as they are, not resized. Sharing files into Notes
  from other apps is in §8.
- **Deleting.** An attachment no note refers to stays until purging a note
  (§4.5) removes the attachments that note referred to and no other note,
  in Trash or not, refers to: on the server and on each device.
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
  zone (defaulting to the browser's). It is shown once, stored as its
  SHA-256, can be revoked, and only allows `POST /api/share`. The app
  manages them with `GET` and `POST /api/share-tokens` and
  `DELETE /api/share-tokens/<id>`. Restoring the database from a backup
  revokes every token (§13), as the backup may hold tokens revoked since
  it was taken; each device's Shortcut then needs a new one.

## 13. Deployment, backups and data protection *(Decided)*

- Deployed like the other a4s applications: a systemd unit and Nginx site
  under `deploy/`, configuration examples without secrets, release archives
  via `task package APP=notes`.
- **No end-to-end encryption for now.** The server can read notes, which is
  what makes snapshots, export and backups work without a client. Notes are
  protected by HTTPS in transit and an encrypted disk (or encrypted
  database volume) at rest, and backups are kept off the server. Revisit if the server should no
  longer be trusted with plain text.
- **Backups:** for now, a home server's cron job pulls a consistent copy
  of the SQLite database (SQLite's backup or `VACUUM INTO`, not a file
  copy) and keeps it off the server, as for the other services; the server
  schedules no backup of its own. Its `notes backup` command writes such a
  copy together with a Markdown export (§10) made from it, as a fallback a
  person can read, for that job to fetch.
- **Restore runbook** in [`deploy/notes-backups.md`](../../../deploy/notes-backups.md):
  keep a copy of the current database, restore the backup, give every user
  a new server generation (§5.1) with `notes new-generations`, which also
  revokes every share token (§12), start the service, and let devices
  sync. Each device then recovers the edits it
  holds (§5.8). Edits that reached the server after the backup and that no
  device still holds are lost; the runbook says so.

## 14. Testing

- **RGA:** shared fixtures (`specs/rga-fixtures/`) and seeded property tests
  in Go and TypeScript, as in continuous-notes; fixtures are the contract and
  are never edited to make an implementation pass. The fixtures also pin the
  saved state format.
- **Actor growth:** a test edits one note in 1,000 sessions (a fresh actor
  each) and checks that the saved state grows with the text, not with the
  number of sessions: the actor table holds 1,000 short entries and nothing
  else scales with it.
- **Derivation:** shared fixtures in `specs/derive-fixtures/` for titles and
  tags (including the tag rules in §4.2), run by both the Go and TypeScript
  implementations.
- **Registry CRDT:** shared fixtures (`specs/registry-fixtures/`) and unit
  and property tests in Go and TypeScript for create, note date, filed and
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
- **Share:** Go tests for `POST /api/share` (text, URL, image and other files, comment,
  token checks and revocation), and a Playwright test that submits the
  share target form to the service worker while offline and checks the
  new note it opens.
- **Browser (Playwright):** run in Chromium, and kept fast: every test
  is its own user and they all run in parallel. Capture, search, tag
  browsing, triage, and multi-client scenarios:
  - two devices editing the same note offline, then reconnecting and
    converging;
  - two tabs on one device editing at the same time, with a third client
    seeing both tabs' edits;
  - editing offline across an expired session, then signing in.
- **Firefox and WebKit:** a few smoke tests run every night. They cover what
  depends on the browser: storage, attachments, the service worker and Trusted
  Types.
- **iPhone and iPad:** Playwright's WebKit is not iOS Safari. Each milestone ends with a short manual check on a real iPhone and iPad:
  install to the Home Screen, open and edit offline, sync after coming
  back to the foreground, and (from milestone 5) share from another app.
- **Data safety acceptance tests**, written before the milestone that needs
  them and run in Playwright against the real app where possible:
  - *Milestone 1.* Closing the page right after the app says an edit is
    saved, then reopening: the edit is there. Two tabs editing the same
    note while offline: both edits survive in both tabs and after a
    reload, also with `BroadcastChannel` messages dropped. An import
    stopped halfway and run again: every note exactly once. The client
    export opens in a Markdown tool with all notes.
  - *Milestone 2.* Another device pushes between this device's pull and
    push: none of its ops are skipped. Signing in as another account after
    the session expired: nothing is pushed to it. Server restored from a
    backup that is older than acknowledged edits: devices recover them,
    an old cursor under the new generation skips nothing, and an
    interrupted recovery completes when run again.
  - *Milestone 3.* A note arriving before its attachment shows the
    placeholder and then the image. Export and re-import, and a server
    restore, keep images that actually open.
  - *Milestone 4.* A crash between purge and restore leaves the note either
    purged or in Trash. A stale restore after a second purge or another
    device's restore is rejected and the edits still end up in Trash.
- Bug fixes start with a reproducing end-to-end test.

## 15. Milestones *(Decided)*

1. **Local app with real data:** registry and RGA CRDTs, IndexedDB with the
   local save rules (§5.3), several tabs, capture, list by date, search,
   inline tags, editor, offline app shell, installable on iPhone and iPad
   (§5.7), client export, and a basic Obsidian import (no attachments,
   safe to rerun) with the pre-import report, so development and testing
   use real notes from day one.
2. **Sync and sign-in:** sync protocol and server, snapshots, sign-in and
   account binding, sync status, deployment, backups with the server's
   Markdown export, and restore recovery (§5.8). Purging and the
   `restoreRequired` answer (§4.5) come with Trash in milestone 4. From
   here it is used daily alongside Obsidian.
3. **Migration:** attachments (stored in SQLite on the server and in
   IndexedDB on devices, shown below their line in the editor, added by
   paste, drop or the Attach control), the full Obsidian import with
   embeds, and attachments in both exports.
4. **Organization:** tag tree, Inbox triage with suggestions and filing, note
   date correction, Trash and purge, renaming tags.
5. **Polish:** sharing into Notes (web share target and the iOS Shortcut,
   §8), previews of audio, video, SVG and text attachments (§11), manifest
   shortcuts, shortcuts dialog, the system font and dark mode.

## 16. Open questions

- **Actions at the cursor.** Attach inserts at the cursor, and Open link acts
  on the link the cursor is in, but both are at the pane's edges, away from
  where they act. A control near the cursor, shown for what is there (a
  context toolbar, for example), may suit them better. This needs a design
  that keeps the page calm and works with touch.
