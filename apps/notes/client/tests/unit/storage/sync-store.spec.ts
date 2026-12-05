import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { NoteStore, type RemoteEntry } from "../../../src/storage/note-store.js";
import { Session } from "../../../src/app/session.js";
import { RgaDocument, ROOT_ID, type Operation } from "../../../src/crdt/rga.js";
import { Registry, type Metadata } from "../../../src/crdt/registry.js";

let databases = 0;
const newStore = () => NoteStore.open(`sync-test-${databases++}`);

const metadata: Metadata = {
  createdAt: "2026-11-25T09:14:03+01:00",
  timeZone: "Europe/Brussels",
  device: "phone",
  source: "typed",
  context: "all",
};
const noteId = "01JDE2Q7K0000000000000000A";

/** Another device's operations, as a pull returns them. */
function remote(op: Operation, serverSeq: number, wallTime: string, receivedAt: string): RemoteEntry {
  return { scope: "note", resourceId: noteId, actor: op.actorId, clock: op.lamport, wallTime, payload: op, serverSeq, receivedAt };
}

function created(serverSeq: number): RemoteEntry {
  const op = new Registry("other").local({ type: "createNote", noteId, metadata });
  return { scope: "registry", resourceId: "registry", actor: op.actorId, clock: op.lamport, wallTime: metadata.createdAt, payload: op, serverSeq, receivedAt: "2026-11-25T08:14:05Z" };
}

test("a pulled page is saved with its cursor, and pulling it again changes nothing", async () => {
  const store = await newStore();
  const doc = new RgaDocument("other");
  const page = [created(1), remote(doc.insert(ROOT_ID, "Hello"), 2, "2026-11-25T09:20:00+01:00", "2026-11-25T08:20:01Z")];
  const rows = await store.applyRemote(page, { generation: "g1", serverSeq: 2 });
  assert.equal(rows.length, 1);
  assert.equal(rows[0].text, "Hello");
  assert.deepEqual(rows[0].metadata, metadata);
  assert.equal(rows[0].modifiedAt, "2026-11-25T09:20:00+01:00");
  assert.deepEqual(await store.syncCursor(), { generation: "g1", serverSeq: 2 });

  const again = await store.applyRemote(page, { generation: "g1", serverSeq: 2 });
  assert.equal(again[0].text, "Hello");
  // A page an older pull returned late never moves the cursor back.
  await store.applyRemote(page.slice(0, 1), { generation: "g1", serverSeq: 1 });
  assert.deepEqual(await store.syncCursor(), { generation: "g1", serverSeq: 2 });
});

test("a pulled edit counts as made no later than the server received it", async () => {
  const store = await newStore();
  const doc = new RgaDocument("other");
  // The other device's clock runs a day ahead.
  const [row] = await store.applyRemote([created(1), remote(doc.insert(ROOT_ID, "Ahead"), 2, "2026-11-26T09:20:00+01:00", "2026-11-25T08:20:01Z")], {
    generation: "g1",
    serverSeq: 2,
  });
  assert.equal(row.modifiedAt, "2026-11-25T08:20:01Z");
});

test("this device's own edits are clamped once they come back from the server", async () => {
  const store = await newStore();
  const ahead = new Date("2026-11-26T08:00:00Z");
  const session = new Session(store, { saveDelayMs: 0, now: () => ahead });
  const note = session.newNote(() => metadata);
  note.replace(0, 0, "Mine");
  await note.flush();
  const [saved] = await store.rows();
  assert.equal(Date.parse(saved.modifiedAt), ahead.getTime());

  const { entries } = await store.outboxPage(10);
  const received = "2026-11-25T08:30:00Z";
  const [row] = await store.applyRemote(
    entries.map((e, i) => ({ ...e, serverSeq: i + 1, receivedAt: received })),
    { generation: "g1", serverSeq: entries.length },
  );
  assert.equal(row.modifiedAt, received);
});

test("the outbox is read oldest first in pages and emptied by key", async () => {
  const store = await newStore();
  const session = new Session(store, { saveDelayMs: 0 });
  await session.createNote(metadata, "one");
  await session.createNote(metadata, "two");
  const first = await store.outboxPage(3);
  assert.equal(first.entries.length, 3);
  assert.equal(first.entries[0].scope, "note");
  await store.removeFromOutbox(first.keys);
  assert.equal(await store.outboxCount(), 1);
  const rest = await store.outboxPage(3);
  assert.equal(rest.entries[0].scope, "registry");
});

test("a snapshot is merged into the notes the device has, without replacing them", async () => {
  const store = await newStore();
  const session = new Session(store, { saveDelayMs: 0 });
  const local = await session.createNote({ ...metadata, device: "desktop" }, "Made here before syncing");

  // The server's copy of another note, and of the registry.
  const server = new Registry("other");
  server.local({ type: "createNote", noteId, metadata });
  server.local({ type: "setFiled", noteId, filed: true });
  const doc = new RgaDocument("other");
  doc.insert(ROOT_ID, "From the server");
  const rows = await store.applySnapshot({
    registry: server.exportState(),
    notes: [{ noteId, state: doc.exportState(), modifiedAt: "2026-11-25T08:30:00Z" }],
  });
  assert.deepEqual(
    rows.map((r) => [r.noteId, r.text, r.filed, r.modifiedAt]),
    [[noteId, "From the server", true, "2026-11-25T08:30:00Z"]],
  );
  const all = await store.rows();
  assert.deepEqual(all.map((r) => r.noteId).sort(), [noteId, local.noteId].sort());
  assert.equal((await store.row(local.noteId))!.text, "Made here before syncing");
  const registry = Registry.loadState("reader", (await store.registryState())!);
  assert.deepEqual(registry.noteIds().sort(), [noteId, local.noteId].sort());
  // Taking in the same snapshot again changes nothing.
  const again = await store.applySnapshot({ notes: [{ noteId, state: doc.exportState(), modifiedAt: "2026-11-25T08:30:00Z" }] });
  assert.equal(again[0].text, "From the server");
});

test("a note's modified time does not depend on whether its text or its creation arrives first", async () => {
  const doc = new RgaDocument("other");
  const text = remote(doc.insert(ROOT_ID, "Text"), 2, "2026-11-25T09:40:00+01:00", "2026-11-25T08:40:01Z");
  const textFirst = await newStore();
  await textFirst.applyRemote([text], { generation: "g1", serverSeq: 2 });
  const [a] = await textFirst.applyRemote([created(1)], { generation: "g1", serverSeq: 2 });
  const createdFirst = await newStore();
  await createdFirst.applyRemote([created(1)], { generation: "g1", serverSeq: 1 });
  const [b] = await createdFirst.applyRemote([text], { generation: "g1", serverSeq: 2 });
  assert.equal(a.modifiedAt, "2026-11-25T09:40:00+01:00");
  assert.equal(b.modifiedAt, a.modifiedAt);
});
