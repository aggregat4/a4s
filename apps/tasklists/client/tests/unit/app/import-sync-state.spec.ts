import test from "node:test";
import assert from "node:assert/strict";
import { ListRepository } from "../../../src/app/list-repository.js";
import type { ListStorage } from "../../../src/types/storage.js";
import type { SyncOp, SyncState } from "../../../src/types/sync.js";

const createMemoryStorage = (
  seedState: SyncState = {
    clientId: "client-1",
    lastServerSeq: 4,
    datasetGenerationKey: "dataset-old",
  }
): ListStorage => {
  let syncState: SyncState = { ...seedState };
  let outbox: SyncOp[] = [];
  return {
    ready: async () => {},
    clear: async () => {
      syncState = { clientId: "", lastServerSeq: 0, datasetGenerationKey: "" };
      outbox = [];
    },
    loadAllLists: async () => [],
    loadList: async (listId) => ({
      listId,
      state: null,
      updatedAt: null,
    }),
    loadRegistry: async () => ({
      state: null,
      updatedAt: null,
    }),
    loadSyncState: async () => ({ ...syncState }),
    persistSyncState: async (state) => {
      syncState = { ...state };
    },
    loadOutbox: async () => outbox.map((op) => ({ ...op })),
    persistOutbox: async (ops) => {
      outbox = Array.isArray(ops) ? ops.map((op) => ({ ...op })) : [];
    },
    persistList: async () => {},
    persistRegistry: async () => {},
  };
};

test("replaceWithSnapshot preserves dataset generation key in sync state", async () => {
  const storage = createMemoryStorage();
  const repository = new ListRepository({
    storageFactory: async () => storage,
  });

  await repository.replaceWithSnapshot({
    registryState: { clock: 0, entries: [] },
    lists: [],
    publishSnapshot: false,
  });

  const state = await storage.loadSyncState();
  assert.equal(state.clientId, "client-1");
  assert.equal(state.lastServerSeq, 0);
  assert.equal(state.datasetGenerationKey, "dataset-old");
});

test("snapshot import reports when sync is unavailable", async () => {
  const repository = new ListRepository({
    storageFactory: async () => createMemoryStorage(),
  });
  const result = await repository.replaceWithSnapshot({
    registryState: { clock: 0, entries: [] },
    lists: [],
    snapshotText: "snapshot",
    publishSnapshot: true,
  });
  assert.equal(result?.published, false);
  assert.match(result?.error ?? "", /Sync is unavailable/);
});
