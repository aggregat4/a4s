import "fake-indexeddb/auto";
import test from "node:test";
import assert from "node:assert/strict";
import { createListStorage } from "../../../src/storage/list-storage.js";
import {
  REGISTRY_STATE_ID,
  serializeListState,
  serializeRegistryState,
} from "../../../src/storage/serde.js";
import { TaskListCRDT } from "../../../src/domain/crdt/task-list-crdt.js";
import { ListsCRDT } from "../../../src/domain/crdt/lists-crdt.js";
import { hydrateFromStorage } from "../../../src/storage/hydrator.js";
import type { SyncOp } from "../../../src/types/sync.js";

let databases = 0;

async function open() {
  const dbName = `list-storage-${databases++}`;
  const storage = await createListStorage({ dbName, requestPersistence: false });
  return { dbName, storage };
}

function storeNames(dbName: string) {
  return new Promise<string[]>((resolve, reject) => {
    const request = indexedDB.open(dbName);
    request.onerror = () => reject(request.error);
    request.onsuccess = () => {
      const db = request.result;
      const names = Array.from(db.objectStoreNames).sort();
      db.close();
      resolve(names);
    };
  });
}

/**
 * Creates a database as version 2 of the schema (tasklists up to 1.9.2)
 * left it: states, the operations they already held, and sync data.
 */
function createVersion2Database(
  dbName: string,
  records: Record<string, Record<string, unknown>[]>
) {
  return new Promise<void>((resolve, reject) => {
    const request = indexedDB.open(dbName, 2);
    request.onerror = () => reject(request.error);
    request.onupgradeneeded = () => {
      const db = request.result;
      db.createObjectStore("listStates", { keyPath: "listId" });
      db.createObjectStore("listOperations", {
        keyPath: ["listId", "clock", "actor"],
      }).createIndex("byList", "listId", { unique: false });
      db.createObjectStore("registryState", { keyPath: "id" });
      db.createObjectStore("registryOperations", { keyPath: ["clock", "actor"] });
      db.createObjectStore("syncState", { keyPath: "id" });
      db.createObjectStore("syncOutbox", { keyPath: "id" });
    };
    request.onsuccess = () => {
      const db = request.result;
      const transaction = db.transaction(Object.keys(records), "readwrite");
      Object.entries(records).forEach(([store, values]) => {
        values.forEach((value) => transaction.objectStore(store).put(value));
      });
      transaction.oncomplete = () => {
        db.close();
        resolve();
      };
      transaction.onerror = () => reject(transaction.error);
    };
  });
}

test("a saved list loads with its state", async () => {
  const { storage } = await open();
  const list = new TaskListCRDT({ actorId: "actor-1", title: "Inbox" });
  list.generateInsert({ itemId: "task-1", text: "Milk" });
  await storage.persistList("list-1", list.exportState());

  const loaded = await storage.loadList("list-1");
  assert.deepEqual(
    loaded.state?.entries.map((entry) => entry.id),
    ["task-1"]
  );
});

test("a new database has only the state and sync stores", async () => {
  const { dbName } = await open();
  assert.deepEqual(await storeNames(dbName), [
    "listStates",
    "outbox",
    "registryState",
    "syncState",
  ]);
});

test("upgrading a version 2 database drops its operations and keeps its data", async () => {
  const dbName = `list-storage-${databases++}`;
  const registry = new ListsCRDT({ actorId: "actor-1" });
  const create = registry.generateCreate({ listId: "list-1", title: "Inbox" });
  const list = new TaskListCRDT({ actorId: "actor-1", title: "Inbox" });
  list.generateInsert({ itemId: "task-1", text: "Milk" });
  const remove = list.generateRemove("task-1");
  list.generateInsert({ itemId: "task-2", text: "Eggs" });
  const unsent = {
    scope: "list",
    resourceId: "list-1",
    actor: remove.op.actor,
    clock: remove.op.clock,
    payload: { ...remove.op },
  };
  await createVersion2Database(dbName, {
    listStates: [
      {
        listId: "list-1",
        state: serializeListState(list.exportState()),
        updatedAt: 1,
        version: 1,
      },
    ],
    listOperations: [
      {
        listId: "list-1",
        clock: remove.op.clock,
        actor: remove.op.actor,
        operation: { ...remove.op },
        createdAt: 1,
      },
    ],
    registryState: [
      {
        id: REGISTRY_STATE_ID,
        state: serializeRegistryState(registry.exportState()),
        updatedAt: 1,
        version: 1,
      },
    ],
    registryOperations: [
      {
        clock: create.op.clock,
        actor: create.op.actor,
        operation: { ...create.op },
        createdAt: 1,
      },
    ],
    syncState: [
      { id: "sync", clientId: "client-1", lastServerSeq: 7, datasetGenerationKey: "gen-1" },
    ],
    syncOutbox: [{ id: "outbox", ops: [unsent] }],
  });

  const storage = await createListStorage({ dbName, requestPersistence: false });

  assert.deepEqual(await storeNames(dbName), [
    "listStates",
    "outbox",
    "registryState",
    "syncState",
  ]);
  const listsCrdt = new ListsCRDT({ actorId: "actor-2" });
  const hydrated = await hydrateFromStorage({
    storage,
    listsCrdt,
    createListCrdt: () => new TaskListCRDT({ actorId: "actor-2" }),
  });
  assert.deepEqual(
    listsCrdt.getVisibleLists().map((entry) => entry.id),
    ["list-1"]
  );
  assert.deepEqual(
    (hydrated.lists.get("list-1")?.crdt as TaskListCRDT)
      .getSnapshot()
      .map((entry) => entry.text),
    ["Eggs"]
  );
  assert.deepEqual(await storage.loadSyncState(), {
    clientId: "client-1",
    lastServerSeq: 7,
    datasetGenerationKey: "gen-1",
  });
  assert.deepEqual(await storage.loadOutbox(), [unsent]);
});

/** Creates a database as version 3 of the schema (tasklists up to 1.10) left it. */
function createVersion3Database(dbName: string, outbox: unknown[]) {
  return new Promise<void>((resolve, reject) => {
    const request = indexedDB.open(dbName, 3);
    request.onerror = () => reject(request.error);
    request.onupgradeneeded = () => {
      const db = request.result;
      db.createObjectStore("listStates", { keyPath: "listId" });
      db.createObjectStore("registryState", { keyPath: "id" });
      db.createObjectStore("syncState", { keyPath: "id" });
      db.createObjectStore("syncOutbox", { keyPath: "id" });
    };
    request.onsuccess = () => {
      const db = request.result;
      const transaction = db.transaction("syncOutbox", "readwrite");
      transaction.objectStore("syncOutbox").put({ id: "outbox", ops: outbox });
      transaction.oncomplete = () => {
        db.close();
        resolve();
      };
      transaction.onerror = () => reject(transaction.error);
    };
  });
}

const syncOp = (clock: number, actor = "actor-1"): SyncOp => ({
  scope: "list",
  resourceId: "list-1",
  actor,
  clock,
  payload: { type: "remove", actor, clock, itemId: `task-${clock}` } as never,
});

test("upgrading a version 3 database keeps its outbox, one record per operation", async () => {
  const dbName = `list-storage-${databases++}`;
  await createVersion3Database(dbName, [syncOp(1), syncOp(2), syncOp(1), { clock: 3 }]);

  const storage = await createListStorage({ dbName, requestPersistence: false });

  assert.deepEqual(await storeNames(dbName), [
    "listStates",
    "outbox",
    "registryState",
    "syncState",
  ]);
  assert.deepEqual(await storage.loadOutbox(), [syncOp(1), syncOp(2)]);
});

test("the outbox holds each operation once and drops only the confirmed ones", async () => {
  const { storage } = await open();
  const empty = { clock: 0, entries: [], title: "" };
  await storage.persistList("list-1", empty, [syncOp(1), syncOp(2)]);
  await storage.persistList("list-1", empty, [syncOp(2), syncOp(3)]);
  assert.deepEqual(await storage.loadOutbox(), [syncOp(1), syncOp(2), syncOp(3)]);

  await storage.removeFromOutbox([syncOp(1), syncOp(3)]);
  assert.deepEqual(await storage.loadOutbox(), [syncOp(2)]);
  await storage.clearOutbox();
  assert.deepEqual(await storage.loadOutbox(), []);
});

test("two tabs saving a list keep each other's changes and operations", async () => {
  const { dbName, storage: tabA } = await open();
  const tabB = await createListStorage({ dbName, requestPersistence: false });
  const inA = new TaskListCRDT({ actorId: "actor-a", title: "Inbox" });
  const inB = new TaskListCRDT({ actorId: "actor-b", title: "Inbox" });
  const fromA = inA.generateInsert({ itemId: "task-a", text: "From A" }).op;
  const fromB = inB.generateInsert({ itemId: "task-b", text: "From B" }).op;

  await tabA.persistList("list-1", inA.exportState(), [syncOp(fromA.clock, "actor-a")]);
  await tabB.persistList("list-1", inB.exportState(), [syncOp(fromB.clock, "actor-b")]);

  const saved = await tabA.loadList("list-1");
  assert.deepEqual(saved.state?.entries.map((entry) => entry.id).sort(), ["task-a", "task-b"]);
  assert.deepEqual(
    (await tabB.loadOutbox()).map((op) => op.actor),
    ["actor-a", "actor-b"]
  );
});

test("the other tabs hear of the operations a tab saves", async () => {
  const { dbName, storage: tabA } = await open();
  const tabB = await createListStorage({ dbName, requestPersistence: false });
  const heardByA: SyncOp[][] = [];
  const heardByB = new Promise<SyncOp[]>((resolve) => {
    const stop = tabB.onOtherTabsOps!((ops) => {
      stop();
      resolve(ops);
    });
  });
  const stopA = tabA.onOtherTabsOps!((ops) => heardByA.push(ops));

  await tabA.persistRegistry({ clock: 0, entries: [] }, [syncOp(1)]);

  assert.deepEqual(await heardByB, [syncOp(1)]);
  stopA();
  assert.deepEqual(heardByA, []);
});

test("each account has lists of its own, and the first keeps the ones saved before", async () => {
  const { dbName, storage: before } = await open();
  const crdt = new ListsCRDT({ actorId: "actor" });
  crdt.resetFromState({ clock: 3, entries: [] });
  await before.persistRegistry(crdt.exportState());

  const openAs = (account: string) =>
    createListStorage({ dbName, account, requestPersistence: false });
  const clockFor = async (account: string) =>
    (await (await openAs(account)).loadRegistry()).state?.clock;

  assert.equal(await clockFor("alice"), 3);
  assert.equal(await clockFor("bob"), undefined);

  // An import clears the lists, which must not give the database away.
  await (await openAs("alice")).clear();
  crdt.resetFromState({ clock: 5, entries: [] });
  await (await openAs("bob")).persistRegistry(crdt.exportState());
  assert.equal(await clockFor("alice"), undefined);
  assert.equal(await clockFor("bob"), 5);
});
