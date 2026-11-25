import type { ListId, ListState, RegistryState } from "./domain.js";
import type { SyncOp, SyncState } from "./sync.js";

export type PersistedListRecord = {
  listId: ListId;
  state: ListState | null;
  updatedAt: number | null;
};

export type PersistedRegistryRecord = {
  state: RegistryState | null;
  updatedAt: number | null;
};

export type HydratedListRecord = {
  crdt: unknown;
  state: ListState | null;
  updatedAt: number | null;
};

export type HydrationResult = {
  lists: Map<ListId, HydratedListRecord>;
  registryState: RegistryState | null;
  registryUpdatedAt: number | null;
};

export type ListStorage = {
  ready: () => Promise<unknown> | void;
  clear: () => Promise<void>;
  loadAllLists: () => Promise<PersistedListRecord[]>;
  loadList: (listId: ListId) => Promise<PersistedListRecord>;
  loadRegistry: () => Promise<PersistedRegistryRecord>;
  loadSyncState: () => Promise<SyncState>;
  persistSyncState: (state: SyncState) => Promise<void>;
  /** The operations saved and not yet confirmed by the server, oldest first. */
  loadOutbox: () => Promise<SyncOp[]>;
  /** Drops these operations from the outbox; others, added since, stay. */
  removeFromOutbox: (ops: SyncOp[]) => Promise<void>;
  clearOutbox: () => Promise<void>;
  /**
   * Merges `state` into the list's saved state, which other tabs may have
   * saved to meanwhile, and adds `ops`, the local operations that made it, to
   * the outbox, all at once.
   */
  persistList: (listId: ListId, state: ListState, ops?: SyncOp[]) => Promise<void>;
  /** As `persistList`, for the registry of lists. */
  persistRegistry: (state: RegistryState, ops?: SyncOp[]) => Promise<void>;
  /**
   * Calls `listener` with the local operations other tabs of this browser
   * save, once saved. Returns a function that stops the calls.
   */
  onOtherTabsOps?: (listener: (ops: SyncOp[]) => void) => () => void;
};
