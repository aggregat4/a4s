import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { NotesModel } from "../../../src/app/notes-model.js";
import { Session } from "../../../src/app/session.js";
import type { Metadata } from "../../../src/crdt/registry.js";
import { NoteStore } from "../../../src/storage/note-store.js";

const metadata: Metadata = {
  createdAt: "2026-11-25T09:14:03+01:00",
  timeZone: "Europe/Brussels",
  device: "desktop",
  source: "typed",
  context: "all",
};

let databases = 0;

async function setup() {
  const store = await NoteStore.open(`notes-model-${databases++}`);
  const model = new NotesModel(store);
  const session = new Session(store, { saveDelayMs: 0, onSaved: (rows) => model.apply(rows) });
  return { store, model, session };
}

test("the model takes in saved rows before telling its listeners", async () => {
  const { model, session } = await setup();
  await model.load();
  const heard: string[][] = [];
  model.subscribe((ids) => {
    // The row is already there, and searchable, when listeners hear of it.
    for (const id of ids) assert.ok(model.row(id));
    assert.equal(model.index.score(["kettle"]).size, 1);
    heard.push(ids);
  });
  const row = await session.createNote(metadata, "Descale the kettle");
  assert.deepEqual(heard, [[row.noteId]]);
});

test("an older row never replaces a newer one", async () => {
  const { store, model, session } = await setup();
  const row = await session.createNote(metadata, "First words");
  await model.load();
  const before = model.row(row.noteId)!;
  const open = await session.openNote(row.noteId);
  open.replace(0, 0, "New ");
  await open.flush();
  assert.equal(model.row(row.noteId)!.title, "New First words");

  // A read that started before the save and lands after it.
  let heard = 0;
  model.subscribe(() => heard++);
  model.apply([before]);
  assert.equal(model.row(row.noteId)!.title, "New First words");
  assert.equal(heard, 0);

  await model.reload();
  assert.equal(model.row(row.noteId)!.revision, (await store.row(row.noteId))!.revision);
});

test("opened times are kept on the device", async () => {
  const { store, model } = await setup();
  await model.markOpened("n1", 1_000);
  const again = new NotesModel(store);
  await again.load();
  assert.equal(again.opened().get("n1"), 1_000);
});
