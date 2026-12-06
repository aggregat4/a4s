import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { NoteStore } from "../../../src/storage/note-store.js";
import { OpenNote, Session } from "../../../src/app/session.js";
import { operationId, type Operation } from "../../../src/crdt/rga.js";
import type { Metadata } from "../../../src/crdt/registry.js";

let databases = 0;
const newDbName = () => `notes-test-${databases++}`;

const metadata: Metadata = {
  createdAt: "2026-11-25T09:14:03+01:00",
  timeZone: "Europe/Brussels",
  device: "desktop",
  source: "typed",
  context: "all",
};

/** Writes a record directly, as an older version of the app might have. */
async function putRaw(dbName: string, storeName: string, value: unknown, key?: string): Promise<void> {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const r = indexedDB.open(dbName);
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(storeName, "readwrite");
    tx.objectStore(storeName).put(value, key);
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
  });
  db.close();
}

/** A tab: its own connection to the database and its own session. */
async function openTab(dbName: string) {
  const store = await NoteStore.open(dbName);
  const session = new Session(store, { saveDelayMs: 0 });
  return { store, session };
}

test("a new note is saved with its derived values, registry state and outbox entries", async () => {
  const { store, session } = await openTab(newDbName());
  const row = await session.createNote(metadata, "# Garden\nplant tulips #house/garden");
  assert.equal(row.title, "Garden");
  assert.deepEqual(row.tags, ["house/garden"]);
  assert.deepEqual(row.metadata, metadata);
  assert.equal(row.modifiedAt, metadata.createdAt);
  assert.equal(row.trashed, false);

  const outbox = await store.outbox();
  assert.deepEqual(
    outbox.map((e) => [e.scope, e.resourceId === "registry" ? "registry" : "note", e.actor, e.clock]),
    [
      ["note", "note", session.actorId, 1],
      ["registry", "registry", session.actorId, 1],
    ],
  );
  assert.equal(outbox[0].resourceId, row.noteId);
  assert.deepEqual(await store.row(row.noteId), row);
  store.close();
});

test("registry operations take the next clock of the stored registry", async () => {
  const dbName = newDbName();
  const a = await openTab(dbName);
  const b = await openTab(dbName);
  const note = await a.session.createNote(metadata, "x");
  await b.session.changeRegistry([{ type: "setFiled", noteId: note.noteId, filed: true }]);
  await a.session.changeRegistry([{ type: "setTrashed", noteId: note.noteId, trashed: true }]);
  const registry = (await a.store.outbox()).filter((e) => e.scope === "registry");
  assert.deepEqual(
    registry.map((e) => [e.actor, e.clock]),
    [
      [a.session.actorId, 1],
      [b.session.actorId, 2],
      [a.session.actorId, 3],
    ],
  );
  const row = await a.store.row(note.noteId);
  assert.equal(row?.filed, true);
  assert.equal(row?.trashed, true);
  a.store.close();
  b.store.close();
});

test("two tabs editing one note at the same time keep both edits, without any messages", async () => {
  const dbName = newDbName();
  const a = await openTab(dbName);
  const b = await openTab(dbName);
  const created = await a.session.createNote(metadata, "Shopping\n");
  const inA = await a.session.openNote(created.noteId);
  const inB = await b.session.openNote(created.noteId);

  inA.replace(9, 9, "milk\n");
  inB.replace(9, 9, "eggs\n");
  await Promise.all([inA.flush(), inB.flush()]);

  const stored = (await a.store.row(created.noteId))!.text;
  assert.ok(stored.includes("milk\n") && stored.includes("eggs\n"), stored);
  assert.equal(await inA.refresh(), true);
  assert.equal(await inB.refresh(), true);
  assert.equal(inA.text(), stored);
  assert.equal(inB.text(), stored);

  // A tab that keeps editing after merging still saves on top of the other.
  inB.replace(0, 0, "# ");
  await inB.flush();
  const reopened = await (await openTab(dbName)).session.openNote(created.noteId);
  assert.equal(reopened.text(), "# " + stored);
  a.store.close();
  b.store.close();
});

test("an edit is saved once flush resolves, and the status says so only then", async () => {
  const dbName = newDbName();
  const { store, session } = await openTab(dbName);
  const created = await session.createNote(metadata, "");
  const note = await session.openNote(created.noteId);
  const statuses: string[] = [];
  note.onStatus((s) => statuses.push(s));
  note.replace(0, 0, "Saved text");
  assert.equal(note.status(), "unsaved");
  await note.flush();
  assert.equal(note.status(), "saved");
  assert.deepEqual(statuses, ["unsaved", "saved"]);
  store.close();

  // A new tab, as after closing and reopening the page, sees the edit.
  const reopened = await openTab(dbName);
  assert.equal((await reopened.session.openNote(created.noteId)).text(), "Saved text");
  reopened.store.close();
});

test("edits are saved on their own after the save delay", async () => {
  const { store } = await openTab(newDbName());
  const session = new Session(store, { saveDelayMs: 5 });
  const created = await session.createNote(metadata, "");
  const note = await session.openNote(created.noteId);
  const saved = new Promise<void>((resolve) => note.onStatus((s) => s === "saved" && resolve()));
  note.replace(0, 0, "a");
  note.replace(1, 1, "b");
  await saved;
  assert.equal((await store.row(created.noteId))?.text, "ab");
  store.close();
});

test("a failed save keeps the edits queued and saves them on the next flush", async () => {
  const { store, session } = await openTab(newDbName());
  const created = await session.createNote(metadata, "");
  const note = await session.openNote(created.noteId);
  const saveLocal = store.saveLocal.bind(store);
  let fail = true;
  store.saveLocal = (change) => (fail ? Promise.reject(new Error("disk full")) : saveLocal(change));
  note.replace(0, 0, "kept");
  await assert.rejects(note.flush(), /disk full/);
  assert.equal(note.status(), "failed");
  fail = false;
  note.replace(4, 4, "!");
  await note.flush();
  assert.equal(note.status(), "saved");
  assert.equal((await store.row(created.noteId))?.text, "kept!");
  store.close();
});

test("an open note edited by its own tab elsewhere continues after those edits", async () => {
  const dbName = newDbName();
  const { store, session } = await openTab(dbName);
  const created = await session.createNote(metadata, "Garden\n");
  const open = await session.openNote(created.noteId);
  open.replace(7, 7, "hose\n");
  await open.flush();
  // The same tab edits the saved note, as renaming a tag does.
  await session.editNotes([created.noteId], (text) => ({ edits: [{ from: [...text].length, to: [...text].length, insert: "#house\n" }], attachments: [] }));
  assert.equal(await open.refresh(), true);
  open.replace(0, 0, "# ");
  await open.flush();

  const keys = (await store.outbox()).filter((e) => e.scope === "note").map((e) => `${e.actor}:${e.clock}`);
  assert.equal(new Set(keys).size, keys.length, `outbox keys repeat: ${keys.join(" ")}`);
  const reopened = await (await openTab(dbName)).session.openNote(created.noteId);
  assert.equal(reopened.text(), "# Garden\nhose\n#house\n");
  store.close();
});

test("saving an operation twice leaves one outbox entry", async () => {
  const { store, session } = await openTab(newDbName());
  const created = await session.createNote(metadata, "");
  const note = await session.openNote(created.noteId);
  const [op] = note.replace(0, 0, "x");
  const change = { actorId: session.actorId, notes: [{ noteId: created.noteId, ops: [op] }], wallTime: session.wallTime() };
  await store.saveLocal(change);
  await store.saveLocal(change);
  assert.equal((await store.outbox()).filter((e) => e.scope === "note").length, 1);
  assert.equal((await store.row(created.noteId))?.text, "x");
  store.close();
});

test("a note opened again in the same session gives its deletes fresh ids", async () => {
  const { store, session } = await openTab(newDbName());
  const created = await session.createNote(metadata, "abc");
  const ops: Operation[] = [];
  let note: OpenNote = await session.openNote(created.noteId);
  ops.push(...note.replace(2, 3, ""));
  await note.flush();
  note = await session.openNote(created.noteId);
  ops.push(...note.replace(1, 2, ""));
  await note.flush();
  assert.notEqual(operationId(ops[0]), operationId(ops[1]));
  assert.equal((await store.row(created.noteId))?.text, "a");
  store.close();
});

test("a new note is created by its first save, with the time of its first edit", async () => {
  const store = await NoteStore.open(newDbName());
  const times = [new Date("2026-11-25T09:14:03+01:00"), new Date("2026-11-25T09:20:00+01:00")];
  let clock = times[0];
  const session = new Session(store, { saveDelayMs: 0, now: () => clock });
  const metadataAt = (now: Date): Metadata => ({ ...metadata, createdAt: now.toISOString() });
  const note = session.newNote(metadataAt);
  assert.equal(note.isNew(), true);
  await note.flush();
  assert.deepEqual(await store.rows(), []);

  note.replace(0, 0, "Idea");
  clock = times[1];
  await note.flush();
  assert.equal(note.isNew(), false);
  const row = (await store.row(note.noteId))!;
  assert.equal(row.text, "Idea");
  assert.equal(row.metadata?.createdAt, times[0].toISOString());

  // Later saves only add text.
  note.replace(4, 4, "s");
  await note.flush();
  const registry = (await store.outbox()).filter((e) => e.scope === "registry");
  assert.equal(registry.length, 1);
  assert.equal((await store.row(note.noteId))?.text, "Ideas");
  store.close();
});

test("a new note left empty is never saved", async () => {
  const { store, session } = await openTab(newDbName());
  const note = session.newNote(() => metadata);
  note.replace(0, 0, "x");
  note.replace(0, 1, "");
  await note.flush();
  assert.deepEqual(await store.rows(), []);
  assert.deepEqual(await store.outbox(), []);

  // Text typed after it was emptied creates it, with every edit.
  note.replace(0, 0, "y");
  await note.flush();
  assert.equal((await store.row(note.noteId))?.text, "y");
  store.close();
});

test("a save that fails saves nothing", async () => {
  const dbName = newDbName();
  const { store, session } = await openTab(dbName);
  await putRaw(dbName, "crdt", { format: 9 }, "broken");
  await assert.rejects(
    store.saveLocal({
      actorId: session.actorId,
      registry: [{ type: "createNote", noteId: "fresh", metadata }],
      notes: [{ noteId: "broken", ops: [{ type: "insert", actorId: session.actorId, sequenceStart: 1, text: "y", lamport: 1 }] }],
      wallTime: session.wallTime(),
    }),
    /unsupported format/,
  );
  assert.deepEqual(await store.outbox(), []);
  assert.deepEqual(await store.rows(), []);
  assert.equal(await store.registryState(), undefined);
  store.close();
});

test("rows of an older derivation are derived again once", async () => {
  const dbName = newDbName();
  const { store, session } = await openTab(dbName);
  const created = await session.createNote(metadata, "Title #Tag");
  await putRaw(dbName, "notes", { ...created, tags: [], derivationVersion: 0 });
  const changed = await store.rederiveStale();
  assert.deepEqual(
    changed.map((r) => r.tags),
    [["tag"]],
  );
  assert.deepEqual(await store.rederiveStale(), []);
  store.close();
});

test("an attachment is saved before its reference is inserted", async () => {
  const { store, session } = await openTab(newDbName());
  const note = session.newNote(() => metadata);
  const bytes = new TextEncoder().encode("a photo").buffer as ArrayBuffer;
  const reference = await note.addAttachment({ name: "Garden.PNG", type: "image/png", bytes });
  assert.match(reference, /^!\[Garden\]\(attachments\/[0-9a-f]{64}\.png\)$/);
  const hash = /([0-9a-f]{64})/.exec(reference)![1];
  const kept = (await store.attachment(hash))!;
  assert.deepEqual(new Uint8Array(kept.bytes), new Uint8Array(bytes));
  assert.equal(kept.type, "image/png");
  assert.equal(kept.uploaded, 0);
  assert.deepEqual((await store.pendingAttachments(10)).map((a) => a.hash), [hash]);
  assert.deepEqual(await store.rows(), [], "saving the file creates no note");

  // Another file is a link named after it.
  assert.match(await note.addAttachment({ name: "Report [final].pdf", type: "application/pdf", bytes }), /^\[Report final\.pdf\]\(attachments\/[0-9a-f]{64}\.pdf\)$/);
  await assert.rejects(note.addAttachment({ name: "huge.mov", type: "video/quicktime", bytes: new ArrayBuffer(16 * 1024 * 1024 + 1) }), /larger than 16 MB/);
  store.close();
});

test("a database of the first version keeps its notes when it gets the attachments store", async () => {
  const dbName = newDbName();
  await new Promise<void>((resolve, reject) => {
    const r = indexedDB.open(dbName, 1);
    r.onupgradeneeded = () => {
      const db = r.result;
      db.createObjectStore("notes", { keyPath: "noteId" });
      db.createObjectStore("crdt");
      db.createObjectStore("registry");
      db.createObjectStore("outbox", { autoIncrement: true }).createIndex("key", ["actor", "clock", "scope", "resourceId"], { unique: true });
      db.createObjectStore("meta");
    };
    r.onsuccess = () => {
      r.result.close();
      resolve();
    };
    r.onerror = () => reject(r.error);
  });
  await putRaw(dbName, "meta", "ann", "account");
  const store = await NoteStore.open(dbName);
  assert.equal(await store.meta("account"), "ann");
  assert.deepEqual(await store.attachmentHashes(), []);
  store.close();
});
