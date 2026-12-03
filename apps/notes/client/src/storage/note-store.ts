/**
 * The device's IndexedDB database, shared by every tab (notes-spec §5.3).
 *
 * Saving follows one rule: a change is saved in one transaction that reads
 * the stored state, applies the new operations to it, and writes the merged
 * state, the re-derived `notes` row and the operations' outbox entries. A tab
 * never writes a state from its memory as is, so it cannot overwrite what
 * another tab saved.
 */

import { RgaDocument, type Operation, type RgaState } from "../crdt/rga.js";
import { Registry, type LocalRegistryOperation, type Metadata, type RegistryOperation, type RegistryState } from "../crdt/registry.js";
import { derive, DERIVATION_VERSION } from "../domain/derive.js";

const DB_NAME = "a4-notes";
const DB_VERSION = 1;

const NOTES = "notes";
const CRDT = "crdt";
const REGISTRY = "registry";
const OUTBOX = "outbox";
const META = "meta";
const DRAFTS = "drafts";

const REGISTRY_KEY = "registry";
const OUTBOX_KEY_INDEX = "key";

/** The materialized view of one note that lists, search and the tag tree read. */
export type NoteRow = {
  noteId: string;
  text: string;
  title: string;
  tags: string[];
  wordCount: number;
  /** null until the note's createNote has been saved. */
  metadata: Metadata | null;
  /** The corrected note date, or null for metadata.createdAt. */
  noteDate: string | null;
  filed: boolean;
  trashed: boolean;
  /** The latest wall time among the note's text operations, or its creation time. */
  modifiedAt: string;
  /** Grows with every saved change to the row. */
  revision: number;
  derivationVersion: number;
};

/** An operation waiting to be pushed, in the sync envelope (notes-spec §5.1). */
export type OutboxEntry =
  | { scope: "note"; resourceId: string; actor: string; clock: number; wallTime: string; payload: Operation }
  | { scope: "registry"; resourceId: "registry"; actor: string; clock: number; wallTime: string; payload: RegistryOperation };

/** A capture that has not been saved as a note yet (notes-spec §8). */
export type Draft = { id: string; text: string; context: string; updatedAt: string };

export type LocalChange = {
  /** The session's actor id. */
  actorId: string;
  /** Text operations per note, in the order they were made. */
  notes?: { noteId: string; ops: Operation[] }[];
  /**
   * Registry operations to make. They get the session's actor and the next
   * Lamport value of the stored registry inside the transaction, so a session
   * never needs a registry in memory and never reuses a clock.
   */
  registry?: LocalRegistryOperation[];
  wallTime: string;
  /**
   * A draft to delete in the same transaction, when a capture is saved as a
   * note: the capture is then neither lost nor saved twice.
   */
  removeDraft?: string;
};

function request<T>(r: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

function done(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error ?? new Error("transaction aborted"));
    tx.onerror = () => reject(tx.error);
  });
}

/**
 * Adds an entry to the outbox. One that is there already, as when a save is
 * retried, is left as it is instead of failing the transaction.
 */
function addToOutbox(store: IDBObjectStore, entry: OutboxEntry): void {
  const r = store.add(entry);
  r.onerror = (event) => {
    if (r.error?.name !== "ConstraintError") return;
    event.preventDefault();
    event.stopPropagation();
  };
}

function emptyRow(noteId: string, wallTime: string): NoteRow {
  return {
    noteId,
    text: "",
    title: "",
    tags: [],
    wordCount: 0,
    metadata: null,
    noteDate: null,
    filed: false,
    trashed: false,
    modifiedAt: wallTime,
    revision: 0,
    derivationVersion: DERIVATION_VERSION,
  };
}

function laterTime(a: string, b: string): string {
  return Date.parse(b) > Date.parse(a) ? b : a;
}

export class NoteStore {
  private constructor(private readonly db: IDBDatabase) {}

  static open(name: string = DB_NAME): Promise<NoteStore> {
    const open = indexedDB.open(name, DB_VERSION);
    open.onupgradeneeded = () => {
      const db = open.result;
      db.createObjectStore(NOTES, { keyPath: "noteId" });
      db.createObjectStore(CRDT);
      db.createObjectStore(REGISTRY);
      const outbox = db.createObjectStore(OUTBOX, { autoIncrement: true });
      outbox.createIndex(OUTBOX_KEY_INDEX, ["actor", "clock", "scope", "resourceId"], { unique: true });
      db.createObjectStore(META);
      db.createObjectStore(DRAFTS, { keyPath: "id" });
    };
    return request(open).then((db) => {
      // Another tab may upgrade the database later; let it.
      db.onversionchange = () => db.close();
      return new NoteStore(db);
    });
  }

  close(): void {
    this.db.close();
  }

  /** All note rows, for lists, search and the tag tree. */
  async rows(): Promise<NoteRow[]> {
    return request(this.db.transaction(NOTES).objectStore(NOTES).getAll() as IDBRequest<NoteRow[]>);
  }

  async row(noteId: string): Promise<NoteRow | undefined> {
    return request(this.db.transaction(NOTES).objectStore(NOTES).get(noteId) as IDBRequest<NoteRow | undefined>);
  }

  async crdtState(noteId: string): Promise<RgaState | undefined> {
    return request(this.db.transaction(CRDT).objectStore(CRDT).get(noteId) as IDBRequest<RgaState | undefined>);
  }

  async registryState(): Promise<RegistryState | undefined> {
    return request(this.db.transaction(REGISTRY).objectStore(REGISTRY).get(REGISTRY_KEY) as IDBRequest<RegistryState | undefined>);
  }

  /**
   * Saves local operations in one transaction. The change counts as saved
   * once the returned promise resolves; it returns the changed rows and the
   * registry operations it made.
   */
  async saveLocal(change: LocalChange): Promise<{ rows: NoteRow[]; registryOps: RegistryOperation[] }> {
    const stores = [NOTES, CRDT, REGISTRY, OUTBOX];
    if (change.removeDraft !== undefined) stores.push(DRAFTS);
    const tx = this.db.transaction(stores, "readwrite");
    const committed = done(tx);
    if (change.removeDraft !== undefined) tx.objectStore(DRAFTS).delete(change.removeDraft);
    const rows = new Map<string, NoteRow>();
    const row = async (noteId: string): Promise<NoteRow> => {
      let r = rows.get(noteId);
      if (!r) {
        r = (await request(tx.objectStore(NOTES).get(noteId) as IDBRequest<NoteRow | undefined>)) ?? emptyRow(noteId, change.wallTime);
        rows.set(noteId, r);
      }
      return r;
    };
    const outbox = tx.objectStore(OUTBOX);
    const registryOps: RegistryOperation[] = [];
    try {
      for (const { noteId, ops } of change.notes ?? []) {
        if (ops.length === 0) continue;
        const stored = (await request(tx.objectStore(CRDT).get(noteId) as IDBRequest<RgaState | undefined>)) ?? undefined;
        const doc = stored ? RgaDocument.loadState("", stored) : new RgaDocument("");
        for (const op of ops) {
          doc.applyRemote(op);
          addToOutbox(outbox, { scope: "note", resourceId: noteId, actor: op.actorId, clock: op.lamport, wallTime: change.wallTime, payload: op });
        }
        tx.objectStore(CRDT).put(doc.exportState(), noteId);
        const r = await row(noteId);
        r.text = doc.visibleText();
        Object.assign(r, derive(r.text), { derivationVersion: DERIVATION_VERSION });
        r.modifiedAt = laterTime(r.modifiedAt, change.wallTime);
      }
      if ((change.registry ?? []).length > 0) {
        const stored = await request(tx.objectStore(REGISTRY).get(REGISTRY_KEY) as IDBRequest<RegistryState | undefined>);
        const registry = stored ? Registry.loadState(change.actorId, stored) : new Registry(change.actorId);
        for (const intent of change.registry ?? []) {
          const op = registry.local(intent);
          registryOps.push(op);
          addToOutbox(outbox, { scope: "registry", resourceId: "registry", actor: op.actorId, clock: op.lamport, wallTime: change.wallTime, payload: op });
        }
        tx.objectStore(REGISTRY).put(registry.exportState(), REGISTRY_KEY);
        for (const noteId of new Set(registryOps.map((op) => op.noteId))) {
          const r = await row(noteId);
          const entry = registry.note(noteId);
          const created = r.metadata === null && entry !== undefined;
          r.metadata = entry?.metadata ?? null;
          r.noteDate = entry?.noteDate.value ?? null;
          r.filed = entry?.filed.value ?? false;
          r.trashed = entry?.trashed.value ?? false;
          if (created && r.revision === 0) r.modifiedAt = entry.metadata!.createdAt;
        }
      }
      for (const r of rows.values()) {
        r.revision++;
        tx.objectStore(NOTES).put(r);
      }
    } catch (err) {
      tx.abort();
      await committed.catch(() => undefined);
      throw err;
    }
    await committed;
    return { rows: [...rows.values()], registryOps };
  }

  /** Operations waiting to be pushed, in the order they were saved. */
  async outbox(): Promise<OutboxEntry[]> {
    return request(this.db.transaction(OUTBOX).objectStore(OUTBOX).getAll() as IDBRequest<OutboxEntry[]>);
  }

  /** Re-derives, once, every row saved with an older derivation version. */
  async rederiveStale(): Promise<NoteRow[]> {
    const tx = this.db.transaction(NOTES, "readwrite");
    const committed = done(tx);
    const store = tx.objectStore(NOTES);
    const changed: NoteRow[] = [];
    for (const r of await request(store.getAll() as IDBRequest<NoteRow[]>)) {
      if (r.derivationVersion === DERIVATION_VERSION) continue;
      Object.assign(r, derive(r.text), { derivationVersion: DERIVATION_VERSION, revision: r.revision + 1 });
      store.put(r);
      changed.push(r);
    }
    await committed;
    return changed;
  }

  async meta<T>(key: string): Promise<T | undefined> {
    return request(this.db.transaction(META).objectStore(META).get(key) as IDBRequest<T | undefined>);
  }

  /** The meta entries whose keys start with `prefix`, keyed without it. */
  async metaEntries<T>(prefix: string): Promise<Map<string, T>> {
    const store = this.db.transaction(META).objectStore(META);
    const range = IDBKeyRange.bound(prefix, prefix + "\uffff");
    const [keys, values] = await Promise.all([request(store.getAllKeys(range)), request(store.getAll(range) as IDBRequest<T[]>)]);
    return new Map(keys.map((k, i) => [String(k).slice(prefix.length), values[i]]));
  }

  async setMeta(key: string, value: unknown): Promise<void> {
    const tx = this.db.transaction(META, "readwrite");
    tx.objectStore(META).put(value, key);
    await done(tx);
  }

  async draft(id: string): Promise<Draft | undefined> {
    return request(this.db.transaction(DRAFTS).objectStore(DRAFTS).get(id) as IDBRequest<Draft | undefined>);
  }

  async saveDraft(draft: Draft): Promise<void> {
    const tx = this.db.transaction(DRAFTS, "readwrite");
    tx.objectStore(DRAFTS).put(draft);
    await done(tx);
  }
}
