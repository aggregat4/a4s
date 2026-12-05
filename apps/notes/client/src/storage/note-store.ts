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
const DB_VERSION = 2;

const NOTES = "notes";
const CRDT = "crdt";
const REGISTRY = "registry";
const OUTBOX = "outbox";
const META = "meta";
const ATTACHMENTS = "attachments";

const REGISTRY_KEY = "registry";
const SYNC_CURSOR = "syncCursor";
const OUTBOX_KEY_INDEX = "key";
const UPLOADED_INDEX = "uploaded";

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
  /**
   * When the text last changed: the latest wall time among the note's text
   * operations, each no later than the server received it, or the note's
   * creation time while it has no text operations (notes-spec §4.6).
   */
  modifiedAt: string;
  /** Grows with every saved change to the row. */
  revision: number;
  derivationVersion: number;
};

/** An operation waiting to be pushed, in the sync envelope (notes-spec §5.1). */
export type OutboxEntry =
  | { scope: "note"; resourceId: string; actor: string; clock: number; wallTime: string; payload: Operation }
  | { scope: "registry"; resourceId: "registry"; actor: string; clock: number; wallTime: string; payload: RegistryOperation };

/**
 * An attachment kept on this device (notes-spec §11). Its bytes are an
 * ArrayBuffer rather than a Blob, which every supported browser stores
 * reliably in IndexedDB.
 */
export type AttachmentRecord = {
  hash: string;
  /** The media type, as the file had it. */
  type: string;
  bytes: ArrayBuffer;
  /** 1 once the server has it; a number, so it can be indexed. */
  uploaded: 0 | 1;
};

/** An operation pulled from the server, with what the server added to it. */
export type RemoteEntry = OutboxEntry & { serverSeq: number; receivedAt: string };

/** How far this database has pulled, in which server generation (notes-spec §5.1). */
export type SyncCursor = { generation: string; serverSeq: number };

/** A note's state in a server snapshot (notes-spec §5.2). */
export type SnapshotNote = { noteId: string; state: RgaState; modifiedAt: string };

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
  /**
   * Attachments the change embeds, saved with it so a note never refers to
   * an attachment this device does not have (notes-spec §11).
   */
  attachments?: { hash: string; type: string; bytes: ArrayBuffer }[];
  wallTime: string;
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
 * Adds a record unless one with its key is there already, as when a save is
 * retried, instead of failing the transaction.
 */
function addOnce(store: IDBObjectStore, value: OutboxEntry | AttachmentRecord): void {
  const r = store.add(value);
  r.onerror = (event) => {
    if (r.error?.name !== "ConstraintError") return;
    event.preventDefault();
    event.stopPropagation();
  };
}

function emptyRow(noteId: string): NoteRow {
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
    modifiedAt: "",
    revision: 0,
    derivationVersion: DERIVATION_VERSION,
  };
}

/** The later of two times; "" counts as earlier than any time. */
function laterTime(a: string, b: string): string {
  if (a === "") return b;
  if (b === "") return a;
  return Date.parse(b) > Date.parse(a) ? b : a;
}

/**
 * When a pulled operation counts as made: its wall time, but no later than
 * when the server received it (notes-spec §4.6).
 */
function clampedTime(e: RemoteEntry): string {
  return Date.parse(e.receivedAt) < Date.parse(e.wallTime) ? e.receivedAt : e.wallTime;
}

/**
 * Runs one readwrite transaction that changes note states, the registry
 * and the rows derived from them. Rows are written, each with a new
 * revision, by finish().
 */
class Changes {
  private readonly rows = new Map<string, NoteRow>();
  private readonly hadText = new Map<string, boolean>();

  constructor(readonly tx: IDBTransaction) {}

  async row(noteId: string): Promise<NoteRow> {
    let r = this.rows.get(noteId);
    if (!r) {
      r = (await request(this.tx.objectStore(NOTES).get(noteId) as IDBRequest<NoteRow | undefined>)) ?? emptyRow(noteId);
      this.rows.set(noteId, r);
    }
    return r;
  }

  /** The stored text of a note, or an empty document. */
  async document(noteId: string): Promise<RgaDocument> {
    const stored = await request(this.tx.objectStore(CRDT).get(noteId) as IDBRequest<RgaState | undefined>);
    if (!this.hadText.has(noteId)) this.hadText.set(noteId, stored !== undefined);
    return stored ? RgaDocument.loadState("", stored) : new RgaDocument("");
  }

  /**
   * Saves a note's text and re-derives its row. `editedAt` is when the
   * operations that changed it were made; the row's modified time is the
   * latest such time, and its creation time only while it has no text.
   */
  async saveText(noteId: string, doc: RgaDocument, editedAt: string): Promise<NoteRow> {
    this.tx.objectStore(CRDT).put(doc.exportState(), noteId);
    const r = await this.row(noteId);
    r.text = doc.visibleText();
    Object.assign(r, derive(r.text), { derivationVersion: DERIVATION_VERSION });
    // "" is an unknown time, as for a snapshot from an older server.
    r.modifiedAt = this.hadText.get(noteId) || editedAt === "" ? laterTime(r.modifiedAt, editedAt) : editedAt;
    this.hadText.set(noteId, true);
    return r;
  }

  async registry(actorId: string): Promise<Registry> {
    const stored = await request(this.tx.objectStore(REGISTRY).get(REGISTRY_KEY) as IDBRequest<RegistryState | undefined>);
    return stored ? Registry.loadState(actorId, stored) : new Registry(actorId);
  }

  /** Saves the registry and copies its values to the rows of the given notes. */
  async saveRegistry(registry: Registry, noteIds: Iterable<string>): Promise<void> {
    this.tx.objectStore(REGISTRY).put(registry.exportState(), REGISTRY_KEY);
    for (const noteId of new Set(noteIds)) {
      const r = await this.row(noteId);
      const entry = registry.note(noteId);
      r.metadata = entry?.metadata ?? null;
      r.noteDate = entry?.noteDate.value ?? null;
      r.filed = entry?.filed.value ?? false;
      r.trashed = entry?.trashed.value ?? false;
      if (r.metadata && r.modifiedAt === "") r.modifiedAt = r.metadata.createdAt;
    }
  }

  /** Writes every changed row with a new revision and returns them. */
  finish(): NoteRow[] {
    for (const r of this.rows.values()) {
      r.revision++;
      this.tx.objectStore(NOTES).put(r);
    }
    return [...this.rows.values()];
  }
}

/** Runs `work` in a readwrite transaction and resolves once it has committed. */
async function inTransaction<T>(db: IDBDatabase, stores: string[], work: (tx: IDBTransaction) => Promise<T>): Promise<T> {
  const tx = db.transaction(stores, "readwrite");
  const committed = done(tx);
  let result: T;
  try {
    result = await work(tx);
  } catch (err) {
    tx.abort();
    await committed.catch(() => undefined);
    throw err;
  }
  await committed;
  return result;
}

export class NoteStore {
  private constructor(private readonly db: IDBDatabase) {}

  static open(name: string = DB_NAME): Promise<NoteStore> {
    const open = indexedDB.open(name, DB_VERSION);
    open.onupgradeneeded = (event) => {
      const db = open.result;
      if (event.oldVersion < 1) {
        db.createObjectStore(NOTES, { keyPath: "noteId" });
        db.createObjectStore(CRDT);
        db.createObjectStore(REGISTRY);
        const outbox = db.createObjectStore(OUTBOX, { autoIncrement: true });
        outbox.createIndex(OUTBOX_KEY_INDEX, ["actor", "clock", "scope", "resourceId"], { unique: true });
        db.createObjectStore(META);
      }
      if (event.oldVersion < 2) {
        const attachments = db.createObjectStore(ATTACHMENTS, { keyPath: "hash" });
        attachments.createIndex(UPLOADED_INDEX, "uploaded");
      }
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
    return inTransaction(this.db, [NOTES, CRDT, REGISTRY, OUTBOX, ATTACHMENTS], async (tx) => {
      const changes = new Changes(tx);
      const outbox = tx.objectStore(OUTBOX);
      for (const a of change.attachments ?? []) addOnce(tx.objectStore(ATTACHMENTS), { ...a, uploaded: 0 });
      for (const { noteId, ops } of change.notes ?? []) {
        if (ops.length === 0) continue;
        const doc = await changes.document(noteId);
        for (const op of ops) {
          doc.applyRemote(op);
          addOnce(outbox, { scope: "note", resourceId: noteId, actor: op.actorId, clock: op.lamport, wallTime: change.wallTime, payload: op });
        }
        await changes.saveText(noteId, doc, change.wallTime);
      }
      const registryOps: RegistryOperation[] = [];
      if ((change.registry ?? []).length > 0) {
        const registry = await changes.registry(change.actorId);
        for (const intent of change.registry ?? []) {
          const op = registry.local(intent);
          registryOps.push(op);
          addOnce(outbox, { scope: "registry", resourceId: "registry", actor: op.actorId, clock: op.lamport, wallTime: change.wallTime, payload: op });
        }
        await changes.saveRegistry(registry, registryOps.map((op) => op.noteId));
      }
      return { rows: changes.finish(), registryOps };
    });
  }

  /**
   * Saves a page of pulled operations and the cursor after it in one
   * transaction (notes-spec §5.3), and returns the changed rows. Operations
   * applied before change nothing; the cursor never moves back.
   */
  async applyRemote(entries: readonly RemoteEntry[], cursor: SyncCursor): Promise<NoteRow[]> {
    return inTransaction(this.db, [NOTES, CRDT, REGISTRY, META], async (tx) => {
      const changes = new Changes(tx);
      const byNote = new Map<string, RemoteEntry[]>();
      const registryEntries: RemoteEntry[] = [];
      for (const e of entries) {
        if (e.scope === "registry") registryEntries.push(e);
        else byNote.set(e.resourceId, [...(byNote.get(e.resourceId) ?? []), e]);
      }
      for (const [noteId, noteEntries] of byNote) {
        const doc = await changes.document(noteId);
        let editedAt = "";
        for (const e of noteEntries) {
          doc.applyRemote(e.payload as Operation);
          editedAt = laterTime(editedAt, clampedTime(e));
        }
        const r = await changes.saveText(noteId, doc, editedAt);
        // This device's own operations come back clamped: a clock that ran
        // ahead no longer keeps the note on top of the list.
        for (const e of noteEntries) {
          if (Date.parse(r.modifiedAt) === Date.parse(e.wallTime) && clampedTime(e) !== e.wallTime) r.modifiedAt = editedAt;
        }
      }
      if (registryEntries.length > 0) {
        const registry = await changes.registry("");
        for (const e of registryEntries) registry.apply(e.payload as RegistryOperation);
        await changes.saveRegistry(registry, registryEntries.map((e) => (e.payload as RegistryOperation).noteId));
      }
      const meta = tx.objectStore(META);
      const stored = await request(meta.get(SYNC_CURSOR) as IDBRequest<SyncCursor | undefined>);
      if (!stored || stored.generation !== cursor.generation || stored.serverSeq < cursor.serverSeq) meta.put(cursor, SYNC_CURSOR);
      return changes.finish();
    });
  }

  /**
   * Merges a page of a server snapshot into this database (notes-spec §5.2):
   * local notes and edits stay, and what the server has is added to them.
   */
  async applySnapshot(page: { registry?: RegistryState; notes: readonly SnapshotNote[] }): Promise<NoteRow[]> {
    return inTransaction(this.db, [NOTES, CRDT, REGISTRY], async (tx) => {
      const changes = new Changes(tx);
      for (const n of page.notes) {
        const doc = await changes.document(n.noteId);
        doc.mergeState(n.state);
        await changes.saveText(n.noteId, doc, n.modifiedAt);
      }
      if (page.registry) {
        const registry = await changes.registry("");
        registry.mergeState(page.registry);
        await changes.saveRegistry(registry, Object.keys(page.registry.notes));
      }
      return changes.finish();
    });
  }

  /** The database's sync cursor, or undefined before its first bootstrap. */
  syncCursor(): Promise<SyncCursor | undefined> {
    return this.meta<SyncCursor>(SYNC_CURSOR);
  }

  setSyncCursor(cursor: SyncCursor): Promise<void> {
    return this.setMeta(SYNC_CURSOR, cursor);
  }

  /** Forgets the cursor, so the next sync takes in the server's snapshot. */
  async forgetSyncCursor(): Promise<void> {
    const tx = this.db.transaction(META, "readwrite");
    tx.objectStore(META).delete(SYNC_CURSOR);
    await done(tx);
  }

  /**
   * The text states of up to `limit` notes after the note `after`, in note
   * id order, with their modified times, for recovering a restored server.
   */
  async noteStates(after: string, limit: number): Promise<SnapshotNote[]> {
    const tx = this.db.transaction([CRDT, NOTES]);
    const range = after === "" ? undefined : IDBKeyRange.lowerBound(after, true);
    const [keys, states] = await Promise.all([
      request(tx.objectStore(CRDT).getAllKeys(range, limit)),
      request(tx.objectStore(CRDT).getAll(range, limit) as IDBRequest<RgaState[]>),
    ]);
    const rows = await Promise.all(keys.map((k) => request(tx.objectStore(NOTES).get(k) as IDBRequest<NoteRow | undefined>)));
    return keys.map((k, i) => ({ noteId: String(k), state: states[i], modifiedAt: rows[i]?.modifiedAt ?? "" }));
  }

  /** The oldest outbox entries, at most `limit`, with their keys. */
  async outboxPage(limit: number): Promise<{ keys: IDBValidKey[]; entries: OutboxEntry[] }> {
    const store = this.db.transaction(OUTBOX).objectStore(OUTBOX);
    const [keys, entries] = await Promise.all([request(store.getAllKeys(null, limit)), request(store.getAll(null, limit) as IDBRequest<OutboxEntry[]>)]);
    return { keys, entries };
  }

  /** Removes pushed entries, once the server has stored them. */
  async removeFromOutbox(keys: readonly IDBValidKey[]): Promise<void> {
    const tx = this.db.transaction(OUTBOX, "readwrite");
    for (const k of keys) tx.objectStore(OUTBOX).delete(k);
    await done(tx);
  }

  async outboxCount(): Promise<number> {
    return request(this.db.transaction(OUTBOX).objectStore(OUTBOX).count());
  }

  /** Operations waiting to be pushed, in the order they were saved. */
  async outbox(): Promise<OutboxEntry[]> {
    return request(this.db.transaction(OUTBOX).objectStore(OUTBOX).getAll() as IDBRequest<OutboxEntry[]>);
  }

  /** An attachment this device has, or undefined. */
  async attachment(hash: string): Promise<AttachmentRecord | undefined> {
    return request(this.db.transaction(ATTACHMENTS).objectStore(ATTACHMENTS).get(hash) as IDBRequest<AttachmentRecord | undefined>);
  }

  /** Which of the hashes this device has an attachment for. */
  async hasAttachments(hashes: readonly string[]): Promise<Set<string>> {
    const store = this.db.transaction(ATTACHMENTS).objectStore(ATTACHMENTS);
    const found = await Promise.all(hashes.map((h) => request(store.getKey(h))));
    return new Set(hashes.filter((_, i) => found[i] !== undefined));
  }

  /** The hashes of every attachment on this device. */
  async attachmentHashes(): Promise<string[]> {
    return (await request(this.db.transaction(ATTACHMENTS).objectStore(ATTACHMENTS).getAllKeys())).map(String);
  }

  /** Keeps an attachment fetched from the server, which therefore has it. */
  async keepFetchedAttachment(a: { hash: string; type: string; bytes: ArrayBuffer }): Promise<void> {
    const tx = this.db.transaction(ATTACHMENTS, "readwrite");
    tx.objectStore(ATTACHMENTS).put({ ...a, uploaded: 1 } satisfies AttachmentRecord);
    await done(tx);
  }

  /** Up to `limit` attachments the server has not acknowledged yet. */
  async pendingAttachments(limit: number): Promise<AttachmentRecord[]> {
    const index = this.db.transaction(ATTACHMENTS).objectStore(ATTACHMENTS).index(UPLOADED_INDEX);
    return request(index.getAll(0, limit) as IDBRequest<AttachmentRecord[]>);
  }

  /** Records that the server has an attachment. */
  async markUploaded(hash: string): Promise<void> {
    const tx = this.db.transaction(ATTACHMENTS, "readwrite");
    const store = tx.objectStore(ATTACHMENTS);
    const a = await request(store.get(hash) as IDBRequest<AttachmentRecord | undefined>);
    if (a && a.uploaded === 0) store.put({ ...a, uploaded: 1 });
    await done(tx);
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
}
