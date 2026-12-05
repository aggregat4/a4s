# RGA Spec — Sequence CRDT for the text of a note

This document is the binding contract for the Go (`server/internal/rga`) and
TypeScript (`client/src/crdt/rga.ts`) implementations. Both must implement
identical semantics so that replicas in either language converge to the same
state and save it in the same format. Shared fixtures live in
`rga-fixtures/` (§7).

It is adapted from continuous-notes' `specs/crdt-spec.md`. Differences:
there are no section separators, operations carry no `documentId` (the sync
envelope routes them by note, [notes-spec.md](notes-spec.md) §5.1), and the
saved state lists actor ids once and keeps no vector clock (§4), because
every app session is an actor of its own (notes-spec §4.6).

## 1. Model

The text of a note is a sequence of elements.

- `ElementId = { actorId: string, sequence: integer }`.
- The zero id `{ actorId: "", sequence: 0 }` is the **root**, the beginning
  of the text. It is never a real element.
- Each element has an immutable `id`, the `after` anchor it was inserted
  after, a `value` of exactly one Unicode code point, the `lamport` value of
  its insert operation, and a `deleted` flag.

**Tree view.** Every element is a child of its `after` anchor; children of
the root are top-level elements. The canonical order is a depth-first
pre-order walk (an element, then its children in sibling order). The text is
the canonical order without deleted elements' values; deleted elements stay
in the tree and may have children.

**Sibling order.** Children of the same parent are ordered by `lamport`
descending, then `actorId` descending (bytewise; actor ids are ASCII, so
UTF-16 comparison in TypeScript gives the same order). `sequence` never takes
part. A local insert after the element at position P-1 therefore always
lands directly after it, since it has the highest Lamport value among the
anchor's children.

## 2. Operations (wire format)

```json
{ "type": "insert", "actorId": "k3Jx9QpL2mZa", "sequenceStart": 18,
  "after": { "actorId": "Vb81sTq0LmNe", "sequence": 917 }, "text": "New", "lamport": 4217 }
{ "type": "delete", "actorId": "k3Jx9QpL2mZa", "sequence": 21,
  "targets": [{ "actorId": "Vb81sTq0LmNe", "sequence": 918 }], "lamport": 4220 }
```

- **insert.** `after: null` (or absent) means the root. `text` is split into
  code points; element *i* has id `(actorId, sequenceStart + i)`, the first
  is anchored at `after` and each following one at the previous new element.
  All carry the op's `lamport`. Empty `text` is a no-op.
- **delete.** Marks every target deleted. Deleting a deleted or unknown
  element, or the root, is harmless. Empty `targets` is a no-op.
- **Identity.** An insert is `(actorId, sequenceStart)` and is a duplicate
  when its first element exists. A delete is `(actorId, sequence)`; applied
  delete ids are tracked, although applying a delete twice is harmless
  anyway.
- **Order independence.** Deletes add their targets to a `deletedIds` set
  independent of whether the elements exist; an element inserted later whose
  id is in the set is created deleted. An insert whose anchor does not exist
  yet is buffered (once, even when delivered again); after every applied op
  the buffer is drained to a fixpoint. Inserts whose anchor never arrives
  stay buffered and are part of the saved state.

Given the same set of operations, every replica produces the same text and
the same canonical element order, whatever the arrival order and
duplication.

## 3. Local operations

A replica bound to an actor id creates ops with `insert(after, text)` and
`delete(targets)`, applies them immediately and returns them.

- New ops get `lamport = maxLamport + 1`; every applied op raises
  `maxLamport` to at least its `lamport`.
- An insert takes `sequenceStart = nextSequence` and advances it by the
  number of code points; a delete takes `sequence = nextSequence` and
  advances it by one. `nextSequence` starts at 1.

Since no two ops of one actor share a Lamport value in a note, the sync
envelope's `(actor, clock, scope, resourceId)` key, with `clock = lamport`,
identifies an op.

## 4. Saved state

```json
{
  "format": 1,
  "lamport": 4220,
  "actors": ["k3Jx9QpL2mZa", "Vb81sTq0LmNe"],
  "runs": [[1, 1, -1, 0, "Hello", 7, 1, 0], [0, 18, 1, 5, " you", 9, 0, 0]],
  "deletedIds": [[0, 30]],
  "pending": [ <insert operations whose anchor is missing> ]
}
```

- `lamport` is the replica's `maxLamport`. It is saved because a delete
  leaves no element that would record its Lamport value: without it, a
  session that reloads the state could create an op with a Lamport value it
  already used.
- `actors` lists every actor id the runs and `deletedIds` refer to, once,
  in order of first use (runs in canonical order, then `deletedIds`).
- `runs` lists all elements in canonical order, deleted ones included,
  grouped into runs. A run is
  `[actor, sequence, afterActor, afterSequence, text, lamport, lamportStep, deleted]`:
  its first element is `(actors[actor], sequence)`, anchored at
  `(actors[afterActor], afterSequence)` or at the root when `afterActor` is
  -1 (with `afterSequence` 0). Each further code point of `text` is the next
  element in canonical order, anchored at the previous one, with the next
  sequence number and a Lamport value `lamportStep` (0 or 1) higher. All
  elements of a run share `deleted` (0 or 1). A run continues as long as the
  next element in canonical order fits; a run of one element has
  `lamportStep` 0. Typed text is a run with step 1, pasted or imported text
  a run with step 0.
- `deletedIds` holds the delete targets that are not elements (yet), as
  `[actor, sequence]`, sorted by actor id and then sequence.
- `pending` holds the buffered inserts, sorted by actor id and then
  `sequenceStart`, so replicas with the same ops save the same state.
- There is no per-actor vector clock. A fresh actor starts at sequence 1;
  when a state is loaded for an actor that already has elements or pending
  inserts in it, `nextSequence` continues after its highest sequence.

Loading rebuilds the tree from ids and must not rely on the order of the
runs. Exporting a loaded state gives the same state. The same format is used
in the client's `crdt` store and for server snapshots.

**Merging a state.** `mergeState(state)` merges a saved state into a live
document as if every op that made it had been applied: missing elements are
added, deleted flags and `deletedIds` are united, pending inserts are applied
or buffered, and `maxLamport` becomes the larger of the two. The document
keeps its own actor and `nextSequence`. A browser tab uses it to take in what
other tabs saved without losing its counters (a reload would restart them and
could reuse the id of one of its earlier deletes, which other replicas would
then drop as a duplicate); the server uses it to recover devices' states
after a restore (notes-spec §5.8). An invalid state, such as one with an
element whose anchor is in neither document, is rejected without changing
anything.

## 5. API contract

Go — package `rga`: `NewDocument(actorID)`, `Insert`, `Delete`,
`ApplyRemote`, `VisibleText`, `Elements`, `ElementAtOffset`,
`OffsetOfElement`, `Lamport`, `PendingCount`, `ExportState`, `MergeState`,
`LoadState(actorID, State) (*Document, error)`, and
`MissingOperations(State, deleter)` for recovering a restored server from a
device's state (notes-spec §5.8): the operations that give the document
what the state holds and it lacks. Inserts are rebuilt with the actor,
sequence and Lamport value they were made with, found again from the
elements, which share them; deletes, whose authors a state does not
record, come as one delete by the actor `deleter`.

TypeScript — module `client/src/crdt/rga.ts`: `RgaDocument` with the same
methods in camel case, `RgaDocument.loadState(actorId, state)` throwing on an
invalid state.

Neither depends on HTTP, storage, editors or the DOM.

## 6. Unicode

Elements are code points: Go iterates `for _, r := range s`, TypeScript uses
`Array.from(text)` or `for…of`, never `.length` or indexing (UTF-16).
Combining marks, ZWJ sequences and astral characters are several code points
each, counted the same in both languages.

## 7. Shared fixtures (`rga-fixtures/*.json`)

```json
{
  "name": "concurrent-insert-same-position",
  "description": "...",
  "replicas": [{ "operations": [ <op>, ... ] }, { "operations": [ ... ] }],
  "expected": {
    "text": "exact visible text",
    "elements": [{ "actorId": "...", "sequence": 1, "value": "x", "deleted": false }],
    "state": { <saved state> }
  }
}
```

For each replica, a fresh document with actor id `<name>-runner` applies
every op as a remote op. Then: the text equals `expected.text`; the
canonical element sequences of all replicas are identical; `expected.elements`
and `expected.state`, when present, match exactly; saving, loading through
JSON and saving again gives the same state, text, elements, pending count and
Lamport value. Pending ops must be zero unless the fixture name contains
`missing-dependency`, whose description states how many remain.

Fixtures are the contract: they are never edited to make an implementation
pass.

## 8. Property tests (both languages)

Seeded and deterministic (Go `math/rand/v2` with fixed seeds, TypeScript a
small mulberry32). Each iteration: three editors make ~150 random inserts and
deletes at random offsets, catching up on random parts of the log in
between; now and then an editor ends its session, saving its state and
continuing as a fresh actor loaded from it. No two ops may share an id or an
`(actor, lamport)` pair. The log is delivered to three replicas in shuffled
orders with duplicates; they must have the same text and elements, no
pending ops, and survive a save and load unchanged. Two documents that each
applied a random half of the log equal the others once one merges the other's
state, and the merging document's next op still has a fresh id.
