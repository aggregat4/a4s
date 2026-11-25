import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { ListRepository } from "../../../src/app/list-repository.js";
import { createListStorage } from "../../../src/storage/list-storage.js";
import type { SyncOp } from "../../../src/types/sync.js";

// Each page load of the app is one session: a repository on the browser's
// stored lists. Two tabs are two sessions on the same storage at once.

let databases = 0;

function browserStorage() {
  const dbName = `sessions-${databases++}`;
  const open = async () => {
    const storage = await createListStorage({ dbName, requestPersistence: false });
    const repository = new ListRepository({ storageFactory: async () => storage });
    await repository.initialize();
    return { repository, storage };
  };
  return { open };
}

const keyOf = (op: SyncOp) => `${op.actor}|${op.clock}|${op.scope}|${op.resourceId}`;

test("two tabs are clients with actor ids of their own", async () => {
  const browser = browserStorage();
  const tabA = await browser.open();
  await tabA.repository.createList({ listId: "list-1", title: "Inbox" });
  const tabB = await browser.open();
  assert.equal(tabB.repository.getListState("list-1").title, "Inbox");

  // Both tabs change the list before they see each other's change.
  await tabA.repository.renameList("list-1", "From A");
  await tabB.repository.renameList("list-1", "From B");

  assert.notEqual(tabA.repository.actorId, tabB.repository.actorId);
  // The sync server keeps one operation per key and drops any other.
  const byKey = new Map<string, string>();
  for (const tab of [tabA, tabB]) {
    for (const op of await tab.storage.loadOutbox()) {
      const payload = JSON.stringify(op.payload);
      assert.equal(byKey.get(keyOf(op)) ?? payload, payload, `two operations share ${keyOf(op)}`);
      byKey.set(keyOf(op), payload);
    }
  }
  const renames = [...byKey.values()].filter((payload) => payload.includes("From "));
  assert.equal(renames.length, 2);
});

test("a reload is a new client that still pushes the last session's operations", async () => {
  const browser = browserStorage();
  const first = await browser.open();
  await first.repository.createList({ listId: "list-1", title: "Inbox" });
  const unsent = await first.storage.loadOutbox();
  assert.ok(unsent.length > 0);
  assert.ok(unsent.every((op) => op.actor === first.repository.actorId));
  first.repository.dispose();

  const second = await browser.open();
  assert.notEqual(second.repository.actorId, first.repository.actorId);
  await second.repository.renameList("list-1", "Renamed");

  const outbox = await second.storage.loadOutbox();
  // The earlier session's operations come first, as they were made.
  assert.deepEqual(outbox.slice(0, unsent.length), unsent);
  const added = outbox.slice(unsent.length);
  assert.ok(added.length > 0);
  assert.ok(added.every((op) => op.actor === second.repository.actorId));
  assert.equal(new Set(outbox.map(keyOf)).size, outbox.length);
});
