# Registry Spec — the notebook registry CRDT

This document is the binding contract for the Go
(`server/internal/registry`) and TypeScript (`client/src/crdt/registry.ts`)
implementations of the registry described in
[notes-spec.md](notes-spec.md) §4.4. Shared fixtures live in
`registry-fixtures/` (§5).

## 1. State

Per note:

| Field | Merge rule |
|---|---|
| `metadata` | Capture metadata (notes-spec §4.3), set by `createNote`. If two different `createNote` ops for one id ever arrive, the one with the lower stamp wins. A note exists once it has metadata. |
| `origin` | The stamp of the `createNote` or `restoreNote` that set the metadata. |
| `noteDate` | Last-writer-wins register: an RFC 3339 timestamp, or `null` for "use `createdAt`". |
| `filed` | Last-writer-wins register, default `false`. |
| `trashed` | Last-writer-wins register, default `false`. |

A **stamp** is `(lamport, actorId)`, compared by Lamport value and then by
actor id (bytewise). A register write replaces the value only when its stamp
is higher than the register's. Register writes for a note that does not
exist yet are kept and apply once it is created.

Purged notes are kept as a tombstone `noteId → stamp of the purge`.

## 2. Operations

Every op has `type`, `actorId`, `lamport` and `noteId`; `lamport` is the
registry's Lamport value and is the sync envelope's `clock`.

```json
{ "type": "createNote", "actorId": "…", "lamport": 1, "noteId": "01J…", "metadata": { "createdAt": "2026-11-25T09:14:03+01:00", "timeZone": "Europe/Brussels", "device": "phone", "source": "typed", "context": "all" } }
{ "type": "setNoteDate", "actorId": "…", "lamport": 2, "noteId": "01J…", "date": "2026-11-20T08:00:00+01:00" }
{ "type": "setFiled", "actorId": "…", "lamport": 3, "noteId": "01J…", "filed": true }
{ "type": "setTrashed", "actorId": "…", "lamport": 4, "noteId": "01J…", "trashed": true }
{ "type": "purgeNote", "actorId": "…", "lamport": 5, "noteId": "01J…" }
{ "type": "restoreNote", "actorId": "…", "lamport": 6, "noteId": "01J…", "purgedAtServerSeq": 812, "metadata": { … }, "state": { <rga saved state> } }
```

`metadata` has `createdAt`, `timeZone`, `device`, `source` and `context`, and
optionally `location` (`latitude`, `longitude`) and `importedFrom` (`path`,
`sha256`). `date: null` unsets the note date.

Local ops take `lamport = maxLamport + 1`; every applied op raises
`maxLamport`.

**Purge and restore** depend on the order the server gives them (notes-spec
§4.5), which every client applies them in:

- While a note is purged, every op for it is ignored except a `restoreNote`
  with a higher stamp than the purge; a later purge raises the tombstone's
  stamp.
- A `purgeNote` whose stamp is not higher than the note's `origin` is
  ignored (a redelivered purge after a restore).
- `restoreNote` removes the tombstone and sets the note afresh: its
  metadata, `origin` and `trashed = true` take the restore's stamp; `filed`
  and `noteDate` start unset. The op's `state` is the note's text, which the
  client merges into its RGA document.

All other ops commute and are idempotent.

## 3. Saved state

```json
{
  "format": 1,
  "lamport": 6,
  "notes": {
    "01J…": {
      "metadata": { … },
      "origin": [1, "actor"],
      "noteDate": { "value": null, "stamp": [0, ""] },
      "filed": { "value": true, "stamp": [3, "actor"] },
      "trashed": { "value": false, "stamp": [0, ""] }
    }
  },
  "purged": { "01J…": [5, "actor"] }
}
```

The stamp `[0, ""]` means never written. A note whose `metadata` is `null`
has register writes but no `createNote` yet. Loading sets `maxLamport` to at
least every stamp's Lamport value.

## 4. API contract

Go — package `registry`: `New(actorID)`, `Create`, `SetNoteDate`,
`SetFiled`, `SetTrashed`, `Purge`, `Restore`, `Apply`, `Note`, `NoteIDs`,
`Purged`, `Lamport`, `ExportState`, `LoadState(actorID, State)`, and
`Operation.Validate` for checking an op's shape.

TypeScript — module `client/src/crdt/registry.ts` with the same operations. It also has
`mergeState(state)`, which merges a saved state as if the operations that
made it had been applied, for taking in a server snapshot (notes-spec
§5.2). Go instead has `MissingOperations(state)`, the operations that give
the registry what a device's state holds and it lacks, each with the stamp
of the write it rebuilds, for recovering a restored server (notes-spec
§5.8).

## 5. Shared fixtures (`registry-fixtures/*.json`)

```json
{
  "name": "last-writer-wins",
  "replicas": [{ "operations": [ <op>, ... ] }],
  "expected": {
    "notes": { "<noteId>": { "metadata": { … }, "noteDate": null, "filed": true, "trashed": false } },
    "purged": ["<noteId>"],
    "state": { <saved state> }
  }
}
```

For each replica, a fresh registry applies every op. Then the existing notes
and the purged ids match `expected`, the saved state matches
`expected.state` when present, all replicas' saved states are identical, and
saving, loading and saving again changes nothing.

Property tests in both languages deliver random creates and register writes
from several sessions, each starting from the previous session's saved
state, to replicas in shuffled orders with duplicates; the replicas' saved
states must be identical.
