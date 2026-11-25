import test from "node:test";
import assert from "node:assert/strict";
import { ListRepository } from "../../../src/app/list-repository.js";
import type { ListStorage } from "../../../src/types/storage.js";
import { createMemoryStorage as createStorage } from "../helpers/memory-storage.js";

const createMemoryStorage = (): ListStorage =>
  createStorage({ clientId: "client-1", lastServerSeq: 0, datasetGenerationKey: "" }).storage;

test("queues registry ops into outbox when sync is disabled", async () => {
  const storage = createMemoryStorage();
  const repository = new ListRepository({
    storageFactory: async () => storage,
  });

  await repository.createList({ listId: "list-1", title: "Inbox" });

  const outbox = await storage.loadOutbox();
  assert.equal(outbox.some((op) => op.scope === "registry"), true);
});

test("queues list ops into outbox when sync is disabled", async () => {
  const storage = createMemoryStorage();
  const repository = new ListRepository({
    storageFactory: async () => storage,
  });

  await repository.createList({ listId: "list-1", title: "Inbox" });
  await storage.clearOutbox();

  await repository.insertTask("list-1", {
    itemId: "task-1",
    text: "Hello",
    done: false,
  });

  const outbox = await storage.loadOutbox();
  assert.equal(outbox.some((op) => op.scope === "list"), true);
});

test("a completed edit has a durable outbox entry before a client restart", async () => {
  const storage = createMemoryStorage();
  const repository = new ListRepository({
    storageFactory: async () => storage,
  });
  await repository.createList({ listId: "list-1", title: "Inbox" });
  await repository.insertTask("list-1", { itemId: "task-1", text: "Offline" });
  repository.dispose();

  const queued = await storage.loadOutbox();
  assert.deepEqual(queued.map(({ scope, payload }) => [scope, payload.type]), [
    ["registry", "createList"],
    ["list", "renameList"],
    ["list", "insert"],
  ]);
});
