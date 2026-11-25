import { mergeListStates, mergeRegistryStates } from "../../../src/domain/crdt/state-merge.js";
import type { ListId, ListState, RegistryState } from "../../../src/types/domain.js";
import type { ListStorage } from "../../../src/types/storage.js";
import type { SyncOp, SyncScope, SyncState } from "../../../src/types/sync.js";
import type { ListsOperation, TaskListOperation } from "../../../src/types/crdt.js";
import { toSyncOps, type SyncEngine } from "../../../src/app/sync-engine.js";

const emptySyncState = (): SyncState => ({
  clientId: "",
  lastServerSeq: 0,
  datasetGenerationKey: "",
});

const keyOf = (op: SyncOp) => `${op.actor}|${op.clock}|${op.scope}|${op.resourceId}`;

/**
 * A ListStorage in memory that saves as the IndexedDB one does: states merge
 * into what is stored, and the outbox holds each operation once.
 */
export function createMemoryStorage(initialSyncState: SyncState = emptySyncState()) {
  let syncState: SyncState = { ...initialSyncState };
  let outbox: SyncOp[] = [];
  let registry: RegistryState | null = null;
  const lists = new Map<ListId, ListState>();

  /** Adds operations to the outbox, as a save of local changes does. */
  const addToOutbox = (ops: SyncOp[]) => {
    const known = new Set(outbox.map(keyOf));
    for (const op of ops) {
      if (known.has(keyOf(op))) continue;
      known.add(keyOf(op));
      outbox.push({ ...op });
    }
  };

  const storage: ListStorage = {
    ready: async () => {},
    clear: async () => {
      syncState = emptySyncState();
      outbox = [];
      registry = null;
      lists.clear();
    },
    loadAllLists: async () =>
      Array.from(lists, ([listId, state]) => ({ listId, state, updatedAt: null })),
    loadList: async (listId) => ({ listId, state: lists.get(listId) ?? null, updatedAt: null }),
    loadRegistry: async () => ({ state: registry, updatedAt: null }),
    loadSyncState: async () => ({ ...syncState }),
    persistSyncState: async (state) => {
      syncState = { ...state };
    },
    loadOutbox: async () => outbox.map((op) => ({ ...op })),
    removeFromOutbox: async (ops) => {
      const removed = new Set(ops.map(keyOf));
      outbox = outbox.filter((op) => !removed.has(keyOf(op)));
    },
    clearOutbox: async () => {
      outbox = [];
    },
    persistList: async (listId, state, ops = []) => {
      lists.set(listId, mergeListStates(lists.get(listId) ?? null, state));
      addToOutbox(ops);
    },
    persistRegistry: async (state, ops = []) => {
      registry = mergeRegistryStates(registry, state);
      addToOutbox(ops);
    },
  };
  return {
    storage,
    addToOutbox,
    getState: () => syncState,
    getOutbox: () => outbox,
  };
}

/**
 * Saves local operations with an empty state, which merges into nothing, and
 * asks the engine to send them, as a repository's save does.
 */
export function saveLocalOps(
  engine: SyncEngine,
  storage: ListStorage,
  scope: SyncScope,
  resourceId: string,
  ops: (ListsOperation | TaskListOperation)[]
) {
  const syncOps = toSyncOps(scope, resourceId, ops);
  const saved =
    scope === "registry"
      ? storage.persistRegistry({ clock: 0, entries: [] }, syncOps)
      : storage.persistList(resourceId, { clock: 0, entries: [], title: "" }, syncOps);
  engine.requestFlush();
  return saved;
}
