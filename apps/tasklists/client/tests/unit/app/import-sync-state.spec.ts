import test from "node:test";
import assert from "node:assert/strict";
import { ListRepository } from "../../../src/app/list-repository.js";
import type { ListStorage } from "../../../src/types/storage.js";
import type { SyncState } from "../../../src/types/sync.js";
import { createMemoryStorage as createStorage } from "../helpers/memory-storage.js";

const createMemoryStorage = (
  seedState: SyncState = {
    clientId: "client-1",
    lastServerSeq: 4,
    datasetGenerationKey: "dataset-old",
  }
): ListStorage => createStorage(seedState).storage;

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
