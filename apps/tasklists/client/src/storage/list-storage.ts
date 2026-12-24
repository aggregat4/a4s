import {
  SERIALIZATION_VERSION,
  REGISTRY_STATE_ID,
  serializeListState,
  deserializeListState,
  serializeRegistryState,
  deserializeRegistryState,
} from "./serde.js";
import { mergeListStates, mergeRegistryStates } from "../domain/crdt/state-merge.js";
import type { ListId, ListState, RegistryState } from "../types/domain.js";
import type { SyncOp, SyncState } from "../types/sync.js";
import type {
  ListStorage,
  PersistedListRecord,
  PersistedRegistryRecord,
} from "../types/storage.js";

const DB_NAME = "protoLists";
const DB_VERSION = 4;

const STORE_LIST_STATES = "listStates";
const STORE_REGISTRY_STATE = "registryState";
const STORE_SYNC_STATE = "syncState";
/**
 * The operations not yet confirmed by the server, one record each, in the
 * order they were saved. Tabs add and remove their own records, so no tab
 * overwrites what another one saved.
 */
const STORE_OUTBOX = "outbox";
/** An operation's identity, which the server dedupes on. */
const OUTBOX_KEY_INDEX = "key";
const OUTBOX_KEY_PATH = ["actor", "clock", "scope", "resourceId"];

/**
 * Up to version 3 of the database the outbox was one record that every tab
 * saved whole, so tabs erased each other's operations. Version 4 of the database
 * moves its operations to `outbox`.
 */
const LEGACY_STORE_OUTBOX = "syncOutbox";
const LEGACY_OUTBOX_ID = "outbox";

/**
 * Stores of operations that versions before 1.8.0 saved next to a state that
 * already held them. Version 3 of the database drops them.
 */
const REMOVED_STORES = ["listOperations", "registryOperations"];

const SYNC_STATE_ID = "sync";
/** The record, next to the sync state, that names the account a database is for. */
const OWNER_ID = "owner";

type OutboxRecord = SyncOp & { seq?: number };

const outboxKey = (op: SyncOp) => [op.actor, op.clock, op.scope, op.resourceId];

function fromOutboxRecord({ seq: _seq, ...op }: OutboxRecord): SyncOp {
  return op;
}

/**
 * Adds operations to the outbox in `transaction`. One that is there already,
 * as when it was saved before, is left as it is.
 */
function addToOutbox(transaction: IDBTransaction, ops: SyncOp[]) {
  const store = transaction.objectStore(STORE_OUTBOX);
  for (const op of ops) {
    const request = store.add({ ...op });
    request.onerror = (event) => {
      if (request.error?.name !== "ConstraintError") return;
      event.preventDefault();
      event.stopPropagation();
    };
  }
}

/** Moves the operations of the outbox saved as one record to `outbox`. */
function migrateLegacyOutbox(db: IDBDatabase, transaction: IDBTransaction) {
  if (!db.objectStoreNames.contains(LEGACY_STORE_OUTBOX)) return;
  const read = transaction.objectStore(LEGACY_STORE_OUTBOX).get(LEGACY_OUTBOX_ID);
  read.onsuccess = () => {
    const ops = Array.isArray(read.result?.ops) ? (read.result.ops as SyncOp[]) : [];
    addToOutbox(transaction, ops.filter(isSyncOp));
    db.deleteObjectStore(LEGACY_STORE_OUTBOX);
  };
}

function isSyncOp(op: unknown): op is SyncOp {
  const candidate = op as Partial<SyncOp> | null;
  return (
    typeof candidate?.actor === "string" &&
    candidate.actor.length > 0 &&
    Number.isFinite(candidate.clock) &&
    (candidate.scope === "registry" || candidate.scope === "list") &&
    typeof candidate.resourceId === "string"
  );
}

export type StorageOptions = {
  dbName?: string;
  /** The account whose lists to open; each account has a database of its own. */
  account?: string;
  requestPersistence?: boolean;
};

async function requestPersistentStorage() {
  const storageManager = globalThis.navigator?.storage;
  if (!storageManager || typeof storageManager.persist !== "function") {
    throw new Error(
      "navigator.storage.persist is required; provide a navigator.storage shim when running outside the browser."
    );
  }
  try {
    return Boolean(await storageManager.persist());
  } catch (err) {
    return false;
  }
}

function databaseName(options: StorageOptions) {
  return typeof options.dbName === "string" && options.dbName.length
    ? options.dbName
    : DB_NAME;
}

function openDatabase(options: StorageOptions = {}) {
  const name = databaseName(options);
  return new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open(name, DB_VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      const transaction = request.transaction!;
      if (!db.objectStoreNames.contains(STORE_LIST_STATES)) {
        db.createObjectStore(STORE_LIST_STATES, { keyPath: "listId" });
      }
      if (!db.objectStoreNames.contains(STORE_REGISTRY_STATE)) {
        db.createObjectStore(STORE_REGISTRY_STATE, { keyPath: "id" });
      }
      if (!db.objectStoreNames.contains(STORE_SYNC_STATE)) {
        db.createObjectStore(STORE_SYNC_STATE, { keyPath: "id" });
      }
      if (!db.objectStoreNames.contains(STORE_OUTBOX)) {
        db
          .createObjectStore(STORE_OUTBOX, { keyPath: "seq", autoIncrement: true })
          .createIndex(OUTBOX_KEY_INDEX, OUTBOX_KEY_PATH, { unique: true });
      }
      migrateLegacyOutbox(db, transaction);
      REMOVED_STORES.forEach((name) => {
        if (db.objectStoreNames.contains(name)) {
          db.deleteObjectStore(name);
        }
      });
    };
    request.onerror = () => {
      reject(request.error || new Error("Failed to open IndexedDB"));
    };
    request.onsuccess = () => {
      const db = request.result;
      db.onversionchange = () => {
        db.close();
      };
      resolve(db);
    };
  });
}

function promisifyRequest<T = unknown>(request: IDBRequest<T>) {
  return new Promise<T>((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

function transactionCompleted(transaction: IDBTransaction) {
  return new Promise<void>((resolve, reject) => {
    transaction.oncomplete = () => resolve();
    transaction.onabort = () =>
      reject(transaction.error || new Error("IndexedDB transaction aborted"));
    transaction.onerror = () => reject(transaction.error);
  });
}

/** Lets Node exit while a channel is open, as tests run there. */
function unref(channel: BroadcastChannel) {
  (channel as BroadcastChannel & { unref?: () => void }).unref?.();
}

/**
 * The database with the lists of `options.account`. The first account that uses
 * the default database keeps it, so lists saved before accounts were told apart
 * stay where they are. Any other account gets a database named after it.
 */
export async function accountDatabaseName(options: StorageOptions = {}) {
  const name = databaseName(options);
  const { account } = options;
  if (!account) return name;
  const db = await openDatabase(options);
  try {
    const transaction = db.transaction(STORE_SYNC_STATE, "readwrite");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_SYNC_STATE);
    let owner = account;
    const read = store.get(OWNER_ID);
    read.onsuccess = () => {
      if (read.result) {
        owner = read.result.account;
      } else {
        store.put({ id: OWNER_ID, account });
      }
    };
    await completion;
    return owner === account ? name : `${name}:${account}`;
  } finally {
    db.close();
  }
}

class IndexedDbListStorage implements ListStorage {
  private dbPromise: Promise<IDBDatabase>;
  /** Carries local operations to the other tabs on the same database. */
  private readonly channelName: string;
  private channel: BroadcastChannel | null;
  /** Tells this storage's own messages apart, as its listeners hear them too. */
  private readonly tabId: string;

  constructor(options: StorageOptions = {}) {
    this.dbPromise = openDatabase(options);
    this.channelName = `tasklists-ops:${databaseName(options)}`;
    this.channel = null;
    this.tabId = crypto.randomUUID();
  }

  async ready() {
    return this.dbPromise;
  }

  async loadAllLists(): Promise<PersistedListRecord[]> {
    const db = await this.ready();
    const transaction = db.transaction(STORE_LIST_STATES, "readonly");
    const completion = transactionCompleted(transaction);
    const records = await promisifyRequest(
      transaction.objectStore(STORE_LIST_STATES).getAll()
    );
    await completion;
    return (records || []).map((record) => ({
      listId: record.listId,
      state: deserializeListState(record.state),
      updatedAt: record.updatedAt ?? null,
    }));
  }

  async loadList(listId: ListId): Promise<PersistedListRecord> {
    if (typeof listId !== "string" || !listId.length) {
      return { listId, state: null, updatedAt: null };
    }
    const db = await this.ready();
    const transaction = db.transaction(STORE_LIST_STATES, "readonly");
    const completion = transactionCompleted(transaction);
    const record = await promisifyRequest(
      transaction.objectStore(STORE_LIST_STATES).get(listId)
    );
    await completion;
    return {
      listId,
      state: record ? deserializeListState(record.state) : null,
      updatedAt: record?.updatedAt ?? null,
    };
  }

  async persistList(listId: ListId, state: ListState, ops: SyncOp[] = []) {
    if (typeof listId !== "string" || !listId.length) {
      throw new Error("persistList requires a listId");
    }
    const db = await this.ready();
    const transaction = db.transaction([STORE_LIST_STATES, STORE_OUTBOX], "readwrite");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_LIST_STATES);
    const read = store.get(listId);
    read.onsuccess = () => {
      const saved = read.result ? deserializeListState(read.result.state) : null;
      store.put({
        listId,
        state: serializeListState(mergeListStates(saved, state)),
        updatedAt: Date.now(),
        version: SERIALIZATION_VERSION,
      });
      addToOutbox(transaction, ops);
    };
    await completion;
    this.tellOtherTabs(ops);
  }

  async loadRegistry(): Promise<PersistedRegistryRecord> {
    const db = await this.ready();
    const transaction = db.transaction(STORE_REGISTRY_STATE, "readonly");
    const completion = transactionCompleted(transaction);
    const record = await promisifyRequest(
      transaction.objectStore(STORE_REGISTRY_STATE).get(REGISTRY_STATE_ID)
    );
    await completion;
    return {
      state: record ? deserializeRegistryState(record.state) : null,
      updatedAt: record?.updatedAt ?? null,
    };
  }

  async loadSyncState(): Promise<SyncState> {
    const db = await this.ready();
    const transaction = db.transaction([STORE_SYNC_STATE], "readonly");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_SYNC_STATE);
    const record = await promisifyRequest(store.get(SYNC_STATE_ID));
    await completion;
    return {
      clientId: record?.clientId ?? "",
      lastServerSeq: Number.isFinite(record?.lastServerSeq)
        ? Math.max(0, Math.floor(record.lastServerSeq))
        : 0,
      datasetGenerationKey: typeof record?.datasetGenerationKey === "string" ? record.datasetGenerationKey : "",
    };
  }

  async persistSyncState(state: SyncState) {
    const db = await this.ready();
    const transaction = db.transaction([STORE_SYNC_STATE], "readwrite");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_SYNC_STATE);
    store.put({
      id: SYNC_STATE_ID,
      clientId: state.clientId ?? "",
      lastServerSeq: Number.isFinite(state.lastServerSeq)
        ? Math.max(0, Math.floor(state.lastServerSeq))
        : 0,
      datasetGenerationKey: typeof state.datasetGenerationKey === "string" ? state.datasetGenerationKey : "",
    });
    await completion;
  }

  async loadOutbox(): Promise<SyncOp[]> {
    const db = await this.ready();
    const transaction = db.transaction(STORE_OUTBOX, "readonly");
    const completion = transactionCompleted(transaction);
    const records = await promisifyRequest<OutboxRecord[]>(
      transaction.objectStore(STORE_OUTBOX).getAll()
    );
    await completion;
    return (records ?? []).map(fromOutboxRecord);
  }

  async removeFromOutbox(ops: SyncOp[]) {
    if (!ops.length) return;
    const db = await this.ready();
    const transaction = db.transaction(STORE_OUTBOX, "readwrite");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_OUTBOX);
    const index = store.index(OUTBOX_KEY_INDEX);
    for (const op of ops) {
      const found = index.getKey(outboxKey(op));
      found.onsuccess = () => {
        if (found.result !== undefined) store.delete(found.result);
      };
    }
    await completion;
  }

  async clearOutbox() {
    const db = await this.ready();
    const transaction = db.transaction(STORE_OUTBOX, "readwrite");
    const completion = transactionCompleted(transaction);
    transaction.objectStore(STORE_OUTBOX).clear();
    await completion;
  }

  async persistRegistry(state: RegistryState, ops: SyncOp[] = []) {
    const db = await this.ready();
    const transaction = db.transaction([STORE_REGISTRY_STATE, STORE_OUTBOX], "readwrite");
    const completion = transactionCompleted(transaction);
    const store = transaction.objectStore(STORE_REGISTRY_STATE);
    const read = store.get(REGISTRY_STATE_ID);
    read.onsuccess = () => {
      const saved = read.result ? deserializeRegistryState(read.result.state) : null;
      store.put({
        id: REGISTRY_STATE_ID,
        state: serializeRegistryState(mergeRegistryStates(saved, state)),
        updatedAt: Date.now(),
        version: SERIALIZATION_VERSION,
      });
      addToOutbox(transaction, ops);
    };
    await completion;
    this.tellOtherTabs(ops);
  }

  onOtherTabsOps(listener: (ops: SyncOp[]) => void) {
    const channel = new BroadcastChannel(this.channelName);
    unref(channel);
    channel.onmessage = (event: MessageEvent<{ tabId?: unknown; ops?: unknown }>) => {
      if (event.data?.tabId === this.tabId) return;
      const ops = Array.isArray(event.data?.ops) ? event.data.ops.filter(isSyncOp) : [];
      if (ops.length) listener(ops);
    };
    return () => channel.close();
  }

  /** Lets the other tabs of this browser apply local operations just saved. */
  private tellOtherTabs(ops: SyncOp[]) {
    if (!ops.length) return;
    if (!this.channel) {
      this.channel = new BroadcastChannel(this.channelName);
      unref(this.channel);
    }
    this.channel.postMessage({ tabId: this.tabId, ops });
  }

  /** Removes the lists; the database stays with its account. */
  async clear() {
    const db = await this.ready();
    const stores = [STORE_LIST_STATES, STORE_REGISTRY_STATE, STORE_OUTBOX];
    const transaction = db.transaction([...stores, STORE_SYNC_STATE], "readwrite");
    const completion = transactionCompleted(transaction);
    stores.forEach((name) => transaction.objectStore(name).clear());
    transaction.objectStore(STORE_SYNC_STATE).delete(SYNC_STATE_ID);
    await completion;
  }
}

export async function createListStorage(
  options: StorageOptions = {}
): Promise<ListStorage> {
  const storage = new IndexedDbListStorage({
    ...options,
    dbName: await accountDatabaseName(options),
  });
  await storage.ready();
  if (options.requestPersistence !== false) {
    requestPersistentStorage().catch(() => {});
  }
  return storage;
}
